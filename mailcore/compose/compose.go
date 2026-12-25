// Package compose は mailcore.Composer（返信・転送の下書き作り）と
// mailcore.DraftStore（下書きの保存）を mailcore.Core の上に実装する。
//
// 方式 A / B を区別しない。下書きは Drafts メールボックスへの APPEND で保存する
// （SPECIAL-USE の \Drafts、無ければ Drafts などの名前、それも無ければ作る）。
// 全メソッドは ctx 付きでブロックする。Leaf は自分のゴルーチンから呼ぶ。
package compose

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/htmltext"
	"github.com/ge-editor/gemailclient/mailcore/idn"
	"github.com/ge-editor/gemailclient/mailcore/subject"
	"github.com/ge-editor/gemailclient/smtp"
)

// 下書きに入れる独自ヘッダ（Load で返信元・種類を戻すため）。
const (
	headerKind   = "X-Gemail-Draft-Kind"
	headerSource = "X-Gemail-Draft-Source"
)

// Options は Composer の設定。
type Options struct {
	Core mailcore.Core
	// TempDir は転送・下書きの添付を書き出すディレクトリ（ge の状態ディレクトリの下）。
	TempDir string
	// DraftsName は Drafts が見つからないときに作る名前（既定 "Drafts"）。
	DraftsName string
	Now        func() time.Time
}

// Composer は mailcore.Composer と mailcore.DraftStore を実装する。
type Composer struct {
	o Options
}

var (
	_ mailcore.Composer   = (*Composer)(nil)
	_ mailcore.DraftStore = (*Composer)(nil)
)

// New は Composer を作る。
func New(o Options) *Composer {
	if o.DraftsName == "" {
		o.DraftsName = "Drafts"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.TempDir == "" {
		o.TempDir = filepath.Join(os.TempDir(), "gemail-compose")
	}
	return &Composer{o: o}
}

func (c *Composer) account(ctx context.Context, id mailcore.AccountID) (mailcore.Account, error) {
	accts, err := c.o.Core.Accounts(ctx)
	if err != nil {
		return mailcore.Account{}, err
	}
	for _, a := range accts {
		if a.ID == id {
			return a, nil
		}
	}
	return mailcore.Account{}, &mailcore.Error{Kind: mailcore.KindNotFound, Op: "compose", Err: fmt.Errorf("account %q", id)}
}

// accountOf はメールのアカウントを返す。
func (c *Composer) accountOf(ctx context.Context, m mailcore.Message) (mailcore.Account, error) {
	mb, err := c.o.Core.Mailbox(ctx, m.Summary.Mailbox)
	if err != nil {
		return mailcore.Account{}, err
	}
	return c.account(ctx, mb.Account)
}

// NewDraft は新規の下書き（差出人だけ入れたもの）を返す。
func (c *Composer) NewDraft(ctx context.Context, account mailcore.AccountID) (mailcore.Draft, error) {
	a, err := c.account(ctx, account)
	if err != nil {
		return mailcore.Draft{}, err
	}
	return mailcore.Draft{Account: a.ID, From: a.Address, Kind: mailcore.DraftNew}, nil
}

// ReplyDraft は返信の下書きを作る。all なら元の To・Cc（自分を除く）を Cc に入れる。
// 差出人は replyAccount が決める。
func (c *Composer) ReplyDraft(ctx context.Context, to mailcore.MessageID, all bool) (mailcore.Draft, error) {
	m, err := c.o.Core.Message(ctx, to)
	if err != nil {
		return mailcore.Draft{}, err
	}
	a, err := c.replyAccount(ctx, m)
	if err != nil {
		return mailcore.Draft{}, err
	}
	env := m.Summary.Envelope
	d := mailcore.Draft{Account: a.ID, From: a.Address, InReplyTo: to, Kind: mailcore.DraftReply}
	if all {
		d.Kind = mailcore.DraftReplyAll
	}
	rcpt := env.ReplyTo
	if len(rcpt) == 0 {
		rcpt = env.From
	}
	self := addrKey(a.Address.Address)
	seen := map[string]bool{}
	add := func(list *[]mailcore.Address, from []mailcore.Address, skipSelf bool) {
		for _, x := range from {
			k := addrKey(x.Address)
			if k == "" || seen[k] || (skipSelf && k == self) {
				continue
			}
			seen[k] = true
			*list = append(*list, x)
		}
	}
	// 自分が出したメールへの返信では、元の宛先に送る
	if len(rcpt) == 1 && addrKey(rcpt[0].Address) == self && len(env.To) > 0 {
		add(&d.To, env.To, true)
	} else {
		add(&d.To, rcpt, false)
	}
	if all {
		add(&d.Cc, env.To, true)
		add(&d.Cc, env.Cc, true)
	}
	d.Subject = subject.ReplySubject(env.Subject)
	d.InReplyToHeader = env.MessageIDHeader
	d.References = append([]string(nil), env.References...)
	if len(d.References) == 0 && len(env.InReplyTo) > 0 {
		d.References = append(d.References, env.InReplyTo[0])
	}
	if env.MessageIDHeader != "" {
		d.References = append(d.References, env.MessageIDHeader)
	}
	text, err := c.bodyText(ctx, m)
	if err != nil {
		return mailcore.Draft{}, err
	}
	d.Body = "\n\n" + attribution(env) + "\n" + Quote(text)
	return d, nil
}

// ForwardDraft は転送の下書きを作る。元の添付は TempDir に書き出して付ける。
// 差出人は replyAccount が決める。
func (c *Composer) ForwardDraft(ctx context.Context, msg mailcore.MessageID) (mailcore.Draft, error) {
	m, err := c.o.Core.Message(ctx, msg)
	if err != nil {
		return mailcore.Draft{}, err
	}
	a, err := c.replyAccount(ctx, m)
	if err != nil {
		return mailcore.Draft{}, err
	}
	env := m.Summary.Envelope
	d := mailcore.Draft{Account: a.ID, From: a.Address, InReplyTo: msg, Kind: mailcore.DraftForward}
	d.Subject = subject.ForwardSubject(env.Subject)
	text, err := c.bodyText(ctx, m)
	if err != nil {
		return mailcore.Draft{}, err
	}
	var b strings.Builder
	b.WriteString("\n\n" + i18n.T("forward.header") + "\n")
	fmt.Fprintf(&b, "From: %s\n", FormatAddresses(env.From))
	if !env.Date.IsZero() {
		fmt.Fprintf(&b, "Date: %s\n", i18n.MediumDate(env.Date))
	}
	fmt.Fprintf(&b, "Subject: %s\n", env.Subject)
	if len(env.To) > 0 {
		fmt.Fprintf(&b, "To: %s\n", FormatAddresses(env.To))
	}
	if len(env.Cc) > 0 {
		fmt.Fprintf(&b, "Cc: %s\n", FormatAddresses(env.Cc))
	}
	b.WriteString("\n")
	b.WriteString(text)
	d.Body = b.String()
	d.Attachments, err = c.extract(ctx, msg, m.Attachments)
	if err != nil {
		return mailcore.Draft{}, err
	}
	return d, nil
}

// bodyText は本文のテキスト（text/plain、無ければ text/html をテキストにしたもの）。
func (c *Composer) bodyText(ctx context.Context, m mailcore.Message) (string, error) {
	part := m.TextPart
	html := false
	if part == "" {
		part, html = m.HTMLPart, true
	}
	if part == "" {
		return "", nil
	}
	t, err := c.o.Core.Text(ctx, m.Summary.ID, part)
	if err != nil {
		return "", err
	}
	s := strings.ReplaceAll(t.Text, "\r\n", "\n")
	if html {
		s = htmltext.Convert(s)
	}
	return strings.TrimRight(s, "\n"), nil
}

// extract は添付を TempDir の下の新しいディレクトリに書き出す。
func (c *Composer) extract(ctx context.Context, msg mailcore.MessageID, parts []mailcore.Part) ([]mailcore.DraftAttachment, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	dir := filepath.Join(c.o.TempDir, randomHex(8))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	var out []mailcore.DraftAttachment
	used := map[string]bool{}
	for i, p := range parts {
		name := SafeFilename(p.Filename)
		if name == "" {
			name = "attachment-" + strconv.Itoa(i+1)
		}
		for n := 2; used[name]; n++ {
			ext := filepath.Ext(name)
			name = strings.TrimSuffix(name, ext) + "-" + strconv.Itoa(n) + ext
		}
		used[name] = true
		path := filepath.Join(dir, name)
		if err := c.save(ctx, msg, p.ID, path); err != nil {
			return nil, err
		}
		out = append(out, mailcore.DraftAttachment{Path: path, Name: p.Filename, ContentType: p.ContentType})
		if out[len(out)-1].Name == "" {
			out[len(out)-1].Name = name
		}
	}
	return out, nil
}

func (c *Composer) save(ctx context.Context, msg mailcore.MessageID, part mailcore.PartID, path string) error {
	r, err := c.o.Core.OpenPart(ctx, msg, part)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ---- DraftStore ----

// drafts は下書きを置くメールボックスを返す（無ければ作る）。
func (c *Composer) drafts(ctx context.Context, account mailcore.AccountID) (mailcore.MailboxID, error) {
	id, err := c.o.Core.SpecialMailbox(ctx, account, mailcore.UseDrafts)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, mailcore.ErrNotFound) {
		return "", err
	}
	mbs, err := c.o.Core.Mailboxes(ctx, account, mailcore.MailboxListOptions{})
	if err != nil {
		return "", err
	}
	for _, mb := range mbs {
		if len(mb.Path) == 1 && strings.EqualFold(mb.Path[0], c.o.DraftsName) {
			return mb.ID, nil
		}
	}
	return c.o.Core.CreateMailbox(ctx, account, "", c.o.DraftsName)
}

// Save は下書きを Drafts に保存する。replace に前の版を渡すと、保存した後で前の版を消す。
// 前の版を消せなかったときは、保存した ID とエラーの両方を返す。
func (c *Composer) Save(ctx context.Context, d mailcore.Draft, replace mailcore.MessageID) (mailcore.MessageID, error) {
	if d.Account == "" {
		return "", &mailcore.Error{Kind: mailcore.KindInvalid, Op: "save draft", Err: errors.New("no account")}
	}
	box, err := c.drafts(ctx, d.Account)
	if err != nil {
		return "", err
	}
	if d.From.Address == "" {
		a, err := c.account(ctx, d.Account)
		if err != nil {
			return "", err
		}
		d.From = a.Address
	}
	extra := []mailcore.Header{{Name: headerKind, Value: kindName(d.Kind)}}
	if d.InReplyTo != "" {
		extra = append(extra, mailcore.Header{Name: headerSource, Value: string(d.InReplyTo)})
	}
	built, err := smtp.BuildMessage(d, smtp.BuildOptions{
		MessageID:  randomHex(16) + ".draft@gemail.invalid",
		Date:       c.o.Now(),
		InReplyTo:  d.InReplyToHeader,
		References: d.References,
		Draft:      true,
		Extra:      extra,
	})
	if err != nil {
		return "", &mailcore.Error{Kind: mailcore.KindInvalid, Op: "save draft", Err: err}
	}
	id, err := c.o.Core.Append(ctx, box, strings.NewReader(string(built.Raw)),
		mailcore.AppendOptions{Flags: []mailcore.Flag{mailcore.FlagDraft, mailcore.FlagSeen}})
	if err != nil {
		return "", err
	}
	if replace != "" && replace != id {
		if err := c.Discard(ctx, replace); err != nil {
			return id, fmt.Errorf("compose: the draft was saved, but the previous version was not removed: %w", err)
		}
	}
	return id, nil
}

// Discard は下書きをゴミ箱に入れずに消す（そのメールだけ EXPUNGE）。
func (c *Composer) Discard(ctx context.Context, id mailcore.MessageID) error {
	sums, err := c.o.Core.Summaries(ctx, []mailcore.MessageID{id})
	if err != nil {
		return err
	}
	if len(sums) == 0 {
		return nil // もう無い
	}
	if err := c.o.Core.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}}); err != nil {
		return err
	}
	return c.o.Core.Expunge(ctx, sums[0].Mailbox, []mailcore.MessageID{id})
}

// Load は保存した下書きを Draft に戻す。添付は TempDir に書き出す。
func (c *Composer) Load(ctx context.Context, id mailcore.MessageID) (mailcore.Draft, error) {
	m, err := c.o.Core.Message(ctx, id)
	if err != nil {
		return mailcore.Draft{}, err
	}
	a, err := c.accountOf(ctx, m)
	if err != nil {
		return mailcore.Draft{}, err
	}
	env := m.Summary.Envelope
	d := mailcore.Draft{Account: a.ID, To: env.To, Cc: env.Cc, Bcc: env.Bcc, ReplyTo: env.ReplyTo, Subject: env.Subject,
		References: env.References}
	if len(env.From) > 0 {
		d.From = env.From[0]
	} else {
		d.From = a.Address
	}
	if len(env.InReplyTo) > 0 {
		d.InReplyToHeader = env.InReplyTo[0]
	}
	for _, h := range m.Headers {
		switch {
		case strings.EqualFold(h.Name, headerKind):
			d.Kind = kindFromName(strings.TrimSpace(h.Value))
		case strings.EqualFold(h.Name, headerSource):
			d.InReplyTo = mailcore.MessageID(strings.TrimSpace(h.Value))
		case strings.EqualFold(h.Name, "Bcc") && len(d.Bcc) == 0:
			d.Bcc = ParseAddresses(h.Value)
		case strings.EqualFold(h.Name, "Importance"):
			d.Importance, _ = mailcore.ParseImportance(h.Value)
		case strings.EqualFold(h.Name, "Disposition-Notification-To") && d.ReceiptTo.Address == "":
			if as := ParseAddresses(h.Value); len(as) > 0 {
				d.ReceiptTo = as[len(as)-1]
				if addrKey(d.ReceiptTo.Address) == addrKey(d.From.Address) {
					d.ReceiptTo.Name = d.From.Name // デコードした名前の「,」で切れないように
				}
			}
		}
	}
	if m.TextPart != "" {
		t, err := c.o.Core.Text(ctx, id, m.TextPart)
		if err != nil {
			return mailcore.Draft{}, err
		}
		d.Body = strings.ReplaceAll(t.Text, "\r\n", "\n")
	}
	d.Attachments, err = c.extract(ctx, id, m.Attachments)
	if err != nil {
		return mailcore.Draft{}, err
	}
	return d, nil
}

// ---- 補助 ----

func attribution(env mailcore.Envelope) string {
	who := FormatAddresses(env.From)
	if who == "" {
		who = i18n.T("quote.unknown")
	}
	if env.Date.IsZero() {
		return i18n.T("quote.header.nodate", "who", who)
	}
	return i18n.T("quote.header", "date", i18n.MediumDate(env.Date), "who", who)
}

// Quote は各行の頭に "> " を付ける。
func Quote(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, ">") {
			lines[i] = ">" + l
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// FormatAddress は「名前 <アドレス>」の形にする。国際化ドメインの punycode（xn--）は Unicode で見せる
// （送るときに smtp が punycode に戻す）。
func FormatAddress(a mailcore.Address) string {
	a.Address = idn.Unicode(a.Address)
	if a.Name == "" {
		return a.Address
	}
	if a.Address == "" {
		return a.Name
	}
	name := a.Name
	if strings.ContainsAny(name, `,;<>"@`) {
		name = strconv.Quote(name)
	}
	return name + " <" + a.Address + ">"
}

// FormatAddresses はアドレスを ", " でつなぐ。
func FormatAddresses(l []mailcore.Address) string {
	s := make([]string, len(l))
	for i, a := range l {
		s[i] = FormatAddress(a)
	}
	return strings.Join(s, ", ")
}

// ParseAddresses は「名前 <アドレス>, アドレス」の形の入力を分ける。名前に非 ASCII を含めてよい。
// 形の崩れた要素は、アドレスだけとして扱う。
func ParseAddresses(s string) []mailcore.Address {
	var out []mailcore.Address
	for _, f := range splitAddresses(s) {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if i := strings.LastIndexByte(f, '<'); i >= 0 && strings.HasSuffix(f, ">") {
			name := strings.TrimSpace(f[:i])
			if uq, err := strconv.Unquote(name); err == nil && strings.HasPrefix(name, `"`) {
				name = uq
			} else {
				name = strings.Trim(name, `"`)
			}
			out = append(out, mailcore.Address{Name: name, Address: strings.TrimSpace(f[i+1 : len(f)-1])})
			continue
		}
		out = append(out, mailcore.Address{Address: f})
	}
	return out
}

// splitAddresses は引用符と <> の外のカンマ・セミコロンで分ける。
func splitAddresses(s string) []string {
	var out []string
	var cur strings.Builder
	quoted, angle := false, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\\' && quoted && i+1 < len(s):
			cur.WriteByte(ch)
			i++
			cur.WriteByte(s[i])
			continue
		case ch == '"':
			quoted = !quoted
		case ch == '<' && !quoted:
			angle = true
		case ch == '>' && !quoted:
			angle = false
		case (ch == ',' || ch == ';') && !quoted && !angle:
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	return append(out, cur.String())
}

// SafeFilename はパスの区切りや制御文字を除いたファイル名を返す。
func SafeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	return strings.TrimLeft(name, ".")
}

func kindName(k mailcore.DraftKind) string {
	switch k {
	case mailcore.DraftReply:
		return "reply"
	case mailcore.DraftReplyAll:
		return "reply-all"
	case mailcore.DraftForward:
		return "forward"
	}
	return "new"
}

func kindFromName(s string) mailcore.DraftKind {
	switch s {
	case "reply":
		return mailcore.DraftReply
	case "reply-all":
		return mailcore.DraftReplyAll
	case "forward":
		return mailcore.DraftForward
	}
	return mailcore.DraftNew
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
