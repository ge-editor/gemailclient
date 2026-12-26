package smtp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	gomessage "github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/idn"
)

// ErrHeaderInjection はヘッダに入る値に CR・LF・NUL が含まれていたときのエラー。
var ErrHeaderInjection = errors.New("smtp: CR, LF or NUL in a header value")

// BuildOptions は下書きに無い、メッセージを作るときの値。
type BuildOptions struct {
	MessageID  string    // "<" と ">" を除いた Message-ID（必須）
	Date       time.Time // 空なら今
	InReplyTo  string    // "<" と ">" を除いた Message-ID（返信のとき）
	References []string
	// Draft は下書きの保存用に作る。Bcc もヘッダに書き、宛先が無くてもよい
	// （送信するものには使わない）。
	Draft bool
	// Extra は追加のヘッダ（下書きの保存用。名前は "X-" で始まること）。
	Extra []mailcore.Header
	// Charset は件名・名前・本文の文字コード（空は UTF-8）。ISO-2022-JP で表せない文字があれば
	// UTF-8 で組み立て、Built.Fallback にその文字を入れる。
	Charset Charset
}

// Built は組み立てたメッセージ。
type Built struct {
	Raw       []byte   // RFC 5322 のメッセージ（CRLF）。BuildOptions.Draft でなければ Bcc ヘッダは含まない
	From      string   // エンベロープの送信者
	Rcpt      []string // エンベロープの宛先（To・Cc・Bcc、重複なし）
	Date      time.Time
	Subject   string
	MessageID string
	// Bcc は送信済みに保存する写しにだけ足す Bcc ヘッダ（折り返し済み、末尾の CRLF を含む。Bcc の
	// 宛先が無いときと BuildOptions.Draft のときは空）。相手に送る Raw とは別に持つ。SentCopy で足す。
	Bcc string
	// Charset は実際に使った文字コード。Fallback は ISO-2022-JP を求められたが表せない文字があって
	// UTF-8 にしたとき、その最初の文字（そうでなければ 0）。
	Charset  Charset
	Fallback rune
}

// SentCopy は送信済みに保存する写し（送ったメッセージ raw の頭に Built.Bcc を足したもの）を返す。
// raw は変えない。返したものは送信に使わない（Bcc の宛先がほかの受信者に見えてしまう）。
func SentCopy(raw []byte, bcc string) []byte {
	return append([]byte(bcc), raw...)
}

// checkHeader はヘッダに入る値に改行などが無いか調べる（ヘッダインジェクション対策）。
func checkHeader(field, v string) error {
	if strings.ContainsAny(v, "\r\n\x00") {
		return fmt.Errorf("%w: %s", ErrHeaderInjection, field)
	}
	return nil
}

// checkAddress はアドレスを検証して、メールアドレス部分を返す。
func checkAddress(field string, a mailcore.Address) (*gomail.Address, error) {
	if err := checkHeader(field, a.Name); err != nil {
		return nil, err
	}
	if err := checkHeader(field, a.Address); err != nil {
		return nil, err
	}
	addr, err := idn.ASCII(a.Address) // 国際化ドメインは punycode にして送る
	if err != nil {
		return nil, fmt.Errorf("smtp: %s: %q: %w", field, a.Address, err)
	}
	p, err := mail.ParseAddress(addr)
	if err != nil || p.Address != addr || p.Name != "" {
		return nil, fmt.Errorf("smtp: %s: invalid address %q", field, a.Address)
	}
	return &gomail.Address{Name: a.Name, Address: addr}, nil
}

func addressList(field string, l []mailcore.Address) ([]*gomail.Address, error) {
	var out []*gomail.Address
	for _, a := range l {
		g, err := checkAddress(field, a)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// encodeWord は非 ASCII の文字列を RFC 2047 の B エンコード（UTF-8）にする。
//
// ヘッダを 76 桁で折り返せるよう、1 つの encoded-word を短く（UTF-8 で 30 バイトまで、
// 文字の途中では切らない）して空白でつなぐ（デコードでは間の空白は無視される）。
func encodeWord(s string) string {
	if isASCII(s) {
		return s
	}
	var words []string
	for len(s) > 0 {
		n := 0
		for _, r := range s {
			l := utf8.RuneLen(r)
			if n > 0 && n+l > 30 {
				break
			}
			n += l
		}
		words = append(words, "=?UTF-8?B?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
		s = s[n:]
	}
	return strings.Join(words, " ")
}

// importanceHeaders は重要度のヘッダの値。Importance（RFC 2156 5.3.4）を読むのが基本だが、ほかの
// ヘッダしか見ないメーラーもあるので、同じ意味の Priority（RFC 2156 5.3.6）と、標準ではないが広く
// 読まれる X-Priority（1 が最高、5 が最低）も書く。対応は [MS-OXCMAIL] 2.2.3.2.5 と同じ。
var importanceHeaders = map[mailcore.Importance]struct{ importance, priority, xPriority string }{
	mailcore.ImportanceHigh:   {"high", "urgent", "1"},
	mailcore.ImportanceNormal: {"normal", "normal", "3"},
	mailcore.ImportanceLow:    {"low", "non-urgent", "5"},
}

// jisPlaceholder は ISO-2022-JP の本文の Content-Type の目印（BuildMessage が組み立てた後で
// text/plain; charset=ISO-2022-JP に差し替える）。
var jisPlaceholder = map[string]string{"charset": "utf-8", "x-gemail-charset": "iso-2022-jp"}

// BuildMessage は下書きからメッセージを組み立てる。
//
//   - 件名・名前は RFC 2047（UTF-8、B エンコード）。本文は text/plain; charset=UTF-8
//     （ASCII だけなら quoted-printable、それ以外は base64）。
//   - 添付は multipart/mixed。ファイル名は Content-Disposition の filename* に RFC 2231 で、
//     古いメーラーのために Content-Type の name にも RFC 2047 で入れる。
//   - 重要度は Importance・Priority・X-Priority、開封通知の要求は Disposition-Notification-To
//     （RFC 8098）。どちらも下書きに無ければ書かない。
//   - Bcc はヘッダに書かず、エンベロープの宛先にだけ入れる。送信済みに残すためのヘッダは
//     Built.Bcc に別に返す。
//   - ヘッダに入る値に CR・LF・NUL があれば ErrHeaderInjection。
func BuildMessage(d mailcore.Draft, o BuildOptions) (*Built, error) {
	if o.MessageID == "" {
		return nil, errors.New("smtp: MessageID is required")
	}
	for _, v := range append([]string{o.MessageID, o.InReplyTo}, o.References...) {
		if err := checkHeader("Message-ID", v); err != nil {
			return nil, err
		}
		if strings.ContainsAny(v, "<> ") {
			return nil, fmt.Errorf("smtp: invalid message id %q", v)
		}
	}
	if err := checkHeader("Subject", d.Subject); err != nil {
		return nil, err
	}
	from, err := checkAddress("From", d.From)
	if err != nil {
		return nil, err
	}
	to, err := addressList("To", d.To)
	if err != nil {
		return nil, err
	}
	cc, err := addressList("Cc", d.Cc)
	if err != nil {
		return nil, err
	}
	bcc, err := addressList("Bcc", d.Bcc)
	if err != nil {
		return nil, err
	}
	replyTo, err := addressList("Reply-To", d.ReplyTo)
	if err != nil {
		return nil, err
	}
	var receipt *gomail.Address
	if d.ReceiptTo.Address != "" {
		if receipt, err = checkAddress("Disposition-Notification-To", d.ReceiptTo); err != nil {
			return nil, err
		}
	}
	var rcpt []string
	seen := map[string]bool{}
	for _, l := range [][]*gomail.Address{to, cc, bcc} {
		for _, a := range l {
			k := strings.ToLower(a.Address)
			if !seen[k] {
				seen[k] = true
				rcpt = append(rcpt, a.Address)
			}
		}
	}
	if len(rcpt) == 0 && !o.Draft {
		return nil, errors.New("smtp: no recipients")
	}
	date := o.Date
	if date.IsZero() {
		date = time.Now()
	}

	cs, fallback := CharsetUTF8, rune(0)
	if o.Charset == CharsetISO2022JP {
		texts := []string{d.Subject, d.Body}
		if receipt != nil {
			texts = append(texts, receipt.Name)
		}
		for _, l := range [][]*gomail.Address{{from}, to, cc, bcc, replyTo} {
			for _, a := range l {
				texts = append(texts, a.Name)
			}
		}
		if r := unsupportedJIS(texts...); r != 0 {
			fallback = r
		} else {
			cs = CharsetISO2022JP
		}
	}
	jis := cs == CharsetISO2022JP
	encode := encodeWord
	if jis {
		encode = encodeWordJIS
	}
	var h gomail.Header
	h.SetDate(date)
	setAddrsIn := func(h *gomail.Header, k string, l []*gomail.Address) {
		if jis {
			h.Set(k, addressListJIS(l))
		} else {
			h.SetAddressList(k, l)
		}
	}
	setAddrs := func(k string, l []*gomail.Address) { setAddrsIn(&h, k, l) }
	setAddrs("From", []*gomail.Address{from})
	if len(to) > 0 {
		setAddrs("To", to)
	}
	if len(cc) > 0 {
		setAddrs("Cc", cc)
	}
	if len(replyTo) > 0 {
		setAddrs("Reply-To", replyTo)
	}
	var bccHeader string
	if o.Draft && len(bcc) > 0 {
		setAddrs("Bcc", bcc)
	} else if len(bcc) > 0 {
		// 送るもの（h）には書かず、送信済みの写しのために別に作る
		var bh gomail.Header
		setAddrsIn(&bh, "Bcc", bcc)
		var b bytes.Buffer
		if err := textproto.WriteHeader(&b, bh.Header.Header); err != nil {
			return nil, err
		}
		bccHeader = strings.TrimSuffix(b.String(), "\r\n") // ヘッダの終わりの空行を除く
	}
	for _, x := range o.Extra {
		if !strings.HasPrefix(strings.ToLower(x.Name), "x-") || strings.ContainsAny(x.Name, ": \t") {
			return nil, fmt.Errorf("smtp: invalid extra header %q", x.Name)
		}
		if err := checkHeader(x.Name, x.Value); err != nil {
			return nil, err
		}
		h.Set(x.Name, encode(x.Value))
	}
	if v, ok := importanceHeaders[d.Importance]; ok {
		h.Set("Importance", v.importance)
		h.Set("Priority", v.priority)
		h.Set("X-Priority", v.xPriority)
	} else if d.Importance != mailcore.ImportanceNone {
		return nil, fmt.Errorf("smtp: unknown importance %q", d.Importance)
	}
	if receipt != nil {
		setAddrs("Disposition-Notification-To", []*gomail.Address{receipt})
	}
	h.Set("Subject", encode(d.Subject))
	h.SetMessageID(o.MessageID)
	if o.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{o.InReplyTo})
	}
	if len(o.References) > 0 {
		h.SetMsgIDList("References", o.References)
	}
	h.Set("MIME-Version", "1.0")

	var textH gomail.InlineHeader
	body := strings.ReplaceAll(d.Body, "\r\n", "\n")
	switch {
	case jis && !isASCII(body):
		// ISO-2022-JP は 7bit のまま送る（RFC 1468）。go-message の 7bit の書き手は何もしない
		textH.SetContentType("text/plain", jisPlaceholder)
		textH.Set("Content-Transfer-Encoding", "7bit")
		var lines []string
		for _, l := range strings.Split(body, "\n") {
			j, _, _ := toJIS(l) // 行ごとに切り替えを閉じる
			lines = append(lines, j)
		}
		body = strings.Join(lines, "\n")
	case jis:
		textH.SetContentType("text/plain", jisPlaceholder)
		textH.Set("Content-Transfer-Encoding", "7bit")
	case isASCII(body):
		textH.SetContentType("text/plain", map[string]string{"charset": "UTF-8"})
		textH.Set("Content-Transfer-Encoding", "quoted-printable")
	default:
		textH.SetContentType("text/plain", map[string]string{"charset": "UTF-8"})
		textH.Set("Content-Transfer-Encoding", "base64")
	}
	body = strings.ReplaceAll(body, "\n", "\r\n")

	var buf bytes.Buffer
	if len(d.Attachments) == 0 {
		for _, k := range []string{"Content-Type", "Content-Transfer-Encoding"} {
			h.Set(k, textH.Get(k))
		}
		w, err := gomail.CreateSingleInlineWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		io.WriteString(w, body)
		if err := w.Close(); err != nil {
			return nil, err
		}
	} else {
		mw, err := gomail.CreateWriter(&buf, h)
		if err != nil {
			return nil, err
		}
		w, err := mw.CreateSingleInline(textH)
		if err != nil {
			return nil, err
		}
		io.WriteString(w, body)
		if err := w.Close(); err != nil {
			return nil, err
		}
		for _, a := range d.Attachments {
			if err := writeAttachment(mw, a); err != nil {
				return nil, err
			}
		}
		if err := mw.Close(); err != nil {
			return nil, err
		}
	}
	if jis {
		// go-message は UTF-8 以外の charset の部分を書かないので、目印の Content-Type で書いて差し替える
		// （本文は ISO-2022-JP にした 7bit の ASCII で、go-message はそのまま書く）
		ph := []byte(mime.FormatMediaType("text/plain", jisPlaceholder))
		if bytes.Count(buf.Bytes(), ph) != 1 {
			return nil, errors.New("smtp: iso-2022-jp content type not found")
		}
		b := bytes.Replace(buf.Bytes(), ph, []byte("text/plain; charset=ISO-2022-JP"), 1)
		buf.Reset()
		buf.Write(b)
	}
	if !bytes.HasSuffix(buf.Bytes(), []byte("\r\n")) {
		buf.WriteString("\r\n") // SMTP でも末尾は CRLF になるので、保存するものとそろえる
	}
	return &Built{Raw: buf.Bytes(), From: from.Address, Rcpt: rcpt, Date: date, Subject: d.Subject, MessageID: o.MessageID,
		Bcc: bccHeader, Charset: cs, Fallback: fallback}, nil
}

func writeAttachment(mw *gomail.Writer, a mailcore.DraftAttachment) error {
	if a.Path == "" {
		return fmt.Errorf("smtp: attaching a part of another message is not supported yet: %w", mailcore.ErrUnsupported)
	}
	name := a.Name
	if name == "" {
		name = filepath.Base(a.Path)
	}
	if err := checkHeader("attachment name", name); err != nil {
		return err
	}
	ct := a.ContentType
	if ct == "" {
		ct = mime.TypeByExtension(filepath.Ext(name))
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	if err := checkHeader("attachment type", ct); err != nil {
		return err
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return fmt.Errorf("smtp: attachment %s: content type %q: %w", name, ct, err)
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return err
	}
	defer f.Close()

	var ah gomail.AttachmentHeader
	params["name"] = name
	ah.Header = gomessage.Header{}
	ah.SetContentType(mediaType, params)
	if !isASCII(name) {
		// FormatMediaType は name を RFC 2231 にする。古いメーラー向けに RFC 2047 の name にする
		ah.Set("Content-Type", mime.FormatMediaType(mediaType, without(params, "name"))+
			"; name=\""+encodeWord(name)+"\"")
	}
	// Content-Disposition: attachment; filename*=utf-8''...（RFC 2231。go-message の
	// SetFilename は RFC 2047 にするので標準ライブラリの FormatMediaType を使う）
	ah.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	ah.Set("Content-Transfer-Encoding", "base64")
	w, err := mw.CreateAttachment(ah)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, f); err != nil {
		return err
	}
	return w.Close()
}

func without(m map[string]string, k string) map[string]string {
	out := map[string]string{}
	for kk, v := range m {
		if kk != k {
			out[kk] = v
		}
	}
	return out
}
