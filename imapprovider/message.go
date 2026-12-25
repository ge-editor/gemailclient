package imapprovider

import (
	"bufio"
	"bytes"
	"io"
	"math"
	"mime"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	"github.com/ge-editor/gemailclient/maildir"
)

// message はメールボックスの 1 通（Provider のキャッシュ）。mailbox.mu で守る。
type message struct {
	uid   imap.UID
	name  maildir.Filename
	path  string
	flags []imap.Flag // 正規化して並べたもの
}

// imapFlags は Maildir のファイル名のフラグとキーワードを IMAP のフラグにする。
func imapFlags(name maildir.Filename, kw maildir.Keywords) []imap.Flag {
	var out []imap.Flag
	fl := name.Flags()
	for i := 0; i < len(fl); i++ {
		if n, ok := maildir.SystemFlagName(fl[i]); ok {
			out = append(out, imap.Flag(n))
		}
	}
	for _, k := range kw.Names(name.KeywordLetters()) {
		out = append(out, imap.Flag(k))
	}
	sortFlags(out)
	return out
}

func sortFlags(f []imap.Flag) {
	sort.Slice(f, func(i, j int) bool { return f[i] < f[j] })
}

// canonicalFlag はシステムフラグを "\Seen" の形にそろえる（キーワードはそのまま）。
func canonicalFlag(f imap.Flag) imap.Flag {
	if strings.HasPrefix(string(f), `\`) {
		if c, ok := maildir.SystemFlagLetter(string(f)); ok {
			n, _ := maildir.SystemFlagName(c)
			return imap.Flag(n)
		}
	}
	return f
}

func flagKey(f imap.Flag) string {
	if strings.HasPrefix(string(f), `\`) {
		return strings.ToLower(string(canonicalFlag(f)))
	}
	// キーワードも大文字小文字を区別しない（Dovecot と同じ）
	return strings.ToLower(string(f))
}

func hasFlag(flags []imap.Flag, f imap.Flag) bool {
	k := flagKey(f)
	for _, x := range flags {
		if flagKey(x) == k {
			return true
		}
	}
	return false
}

func equalFlags(a, b []imap.Flag) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// applyStore は STORE の結果のフラグを返す。
func applyStore(cur []imap.Flag, st *imap.StoreFlags) []imap.Flag {
	var out []imap.Flag
	add := func(f imap.Flag) {
		f = canonicalFlag(f)
		if f == flagRecent || hasFlag(out, f) {
			return
		}
		out = append(out, f)
	}
	switch st.Op {
	case imap.StoreFlagsSet:
		for _, f := range st.Flags {
			add(f)
		}
	case imap.StoreFlagsAdd:
		for _, f := range cur {
			add(f)
		}
		for _, f := range st.Flags {
			add(f)
		}
	case imap.StoreFlagsDel:
		for _, f := range cur {
			if !hasFlag(st.Flags, f) {
				add(f)
			}
		}
	}
	sortFlags(out)
	return out
}

// splitFlags は IMAP のフラグを Maildir のシステムフラグの文字とキーワードに分ける。
// Maildir で表せないフラグ（\Recent など）は捨てる。元の文字のうち IMAP に対応しないもの
// （P など）は keep に渡せば残す。
func splitFlags(flags []imap.Flag, keep string) (letters string, keywords []string) {
	var b []byte
	for i := 0; i < len(keep); i++ {
		if _, ok := maildir.SystemFlagName(keep[i]); !ok {
			b = append(b, keep[i])
		}
	}
	for _, f := range flags {
		if strings.HasPrefix(string(f), `\`) {
			if c, ok := maildir.SystemFlagLetter(string(f)); ok {
				b = append(b, c)
			}
			continue
		}
		keywords = append(keywords, string(f))
	}
	return string(b), keywords
}

// readCRLF はファイルを読み、IMAP 用に改行を CRLF にそろえる。
func readCRLF(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(b, []byte("\n")) {
		return b, nil
	}
	out := make([]byte, 0, len(b)+bytes.Count(b, []byte("\n")))
	for i, c := range b {
		if c == '\n' && (i == 0 || b[i-1] != '\r') {
			out = append(out, '\r')
		}
		out = append(out, c)
	}
	return out, nil
}

// prefixOnly は、求められたのがメール全体（BODY[]）の範囲指定だけなら、要る先頭のバイト数を返す。
func prefixOnly(o *imap.FetchOptions) (int64, bool) {
	if o.Envelope || o.BodyStructure != nil || len(o.BinarySection) > 0 || len(o.BinarySectionSize) > 0 || len(o.BodySection) == 0 {
		return 0, false
	}
	var n int64
	for _, bs := range o.BodySection {
		p := bs.Partial
		if bs.Specifier != imap.PartSpecifierNone || len(bs.Part) > 0 || p == nil || p.Size < 0 || p.Offset < 0 ||
			p.Offset > math.MaxInt64-p.Size-1 {
			return 0, false
		}
		n = max(n, p.Offset+p.Size)
	}
	return n, true
}

// readCRLFPrefix は readCRLF の先頭 n バイトまで（ファイルは要る分だけ読む）。
func readCRLFPrefix(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := make([]byte, 0, min(n, 1<<20))
	chunk := make([]byte, 64<<10)
	var prev byte
	for int64(len(out)) < n {
		k, err := f.Read(chunk)
		for _, c := range chunk[:k] {
			if c == '\n' && prev != '\r' {
				out = append(out, '\r')
			}
			out = append(out, c)
			prev = c
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if int64(len(out)) > n {
		out = out[:n]
	}
	return out, nil
}

// internalDate はファイルの mtime（Dovecot の Maildir と同じく受信日時として使う）。
func (m *message) internalDate() time.Time {
	if fi, err := os.Stat(m.path); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// infoLocked は m の一覧の情報（キャッシュに無ければファイルを読んで作り、キャッシュに入れる）。
func (mb *mailbox) infoLocked(m *message) (*msgInfo, error) {
	if info := mb.cache.get(m.name.Base); info != nil {
		return info, nil
	}
	info, err := infoFromFile(m.path)
	if err != nil {
		return nil, err
	}
	mb.cache.put(m.name.Base, info)
	return info, nil
}

// cachedLocked は m の一覧の情報がキャッシュにあればそれ（無ければ nil。ファイルは読まない）。
func (mb *mailbox) cachedLocked(m *message) *msgInfo { return mb.cache.get(m.name.Base) }

// sizeLocked は RFC822.SIZE（CRLF での大きさ）。W= があればそれ、無ければキャッシュ（無ければ読んで作る）。
func (mb *mailbox) sizeLocked(m *message) int64 {
	if w, ok := m.name.VirtualSize(); ok {
		return w
	}
	if info, err := mb.infoLocked(m); err == nil {
		return info.Size
	}
	return 0
}

// dateLocked は受信日時（キャッシュにあればそれ、無ければファイルの mtime）。
func (mb *mailbox) dateLocked(m *message) time.Time {
	if info := mb.cachedLocked(m); info != nil {
		return info.date()
	}
	return m.internalDate()
}

// fetchLocked は 1 通の FETCH に答える。エンベロープ・BODYSTRUCTURE・大きさ・HEADER.FIELDS は
// キャッシュから作り、本文などほかの部分が要るときだけファイルを読む。
func (mb *mailbox) fetchLocked(m *message, w *imapserver.FetchResponseWriter, options *imap.FetchOptions) error {
	w.WriteUID(m.uid)
	if options.Flags {
		w.WriteFlags(m.flags)
	}
	n, prefix := prefixOnly(options)
	needFile := len(options.BinarySection) > 0 || len(options.BinarySectionSize) > 0
	for _, bs := range options.BodySection {
		if !fromCache(bs) {
			needFile = true
		}
	}
	_, hasW := m.name.VirtualSize()
	var info *msgInfo
	if !prefix && (options.Envelope || options.BodyStructure != nil || (options.RFC822Size && !hasW) ||
		len(options.BodySection) > 0 && !needFile) {
		var err error
		if info, err = mb.infoLocked(m); err != nil {
			w.Close()
			return err
		}
	} else {
		info = mb.cachedLocked(m)
	}
	if options.InternalDate {
		if info != nil {
			w.WriteInternalDate(info.date())
		} else {
			w.WriteInternalDate(m.internalDate())
		}
	}
	if options.RFC822Size {
		w.WriteRFC822Size(mb.sizeLocked(m))
	}
	if !needFile && len(options.BodySection) > 0 && (info == nil || info.Hdr == nil) {
		needFile = true
	}
	var buf []byte
	if needFile || prefix {
		var err error
		if prefix {
			buf, err = readCRLFPrefix(m.path, n) // 巨大なメールの先頭だけ：ファイルも先頭だけ読む
		} else {
			buf, err = readCRLF(m.path)
		}
		if err != nil {
			w.Close()
			return err
		}
	}
	if options.Envelope {
		w.WriteEnvelope(info.Env)
	}
	if options.BodyStructure != nil {
		w.WriteBodyStructure(info.bodyStructure())
	}
	for _, bs := range options.BodySection {
		src := buf
		if buf == nil {
			src = info.Hdr
		}
		sec := imapserver.ExtractBodySection(bytes.NewReader(src), bs)
		wc := w.WriteBodySection(bs, int64(len(sec)))
		_, werr := wc.Write(sec)
		cerr := wc.Close()
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
	}
	for _, bs := range options.BinarySection {
		sec := imapserver.ExtractBinarySection(bytes.NewReader(buf), bs)
		wc := w.WriteBinarySection(bs, int64(len(sec)))
		_, werr := wc.Write(sec)
		cerr := wc.Close()
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
	}
	for _, bss := range options.BinarySectionSize {
		w.WriteBinarySectionSize(bss, imapserver.ExtractBinarySectionSize(bytes.NewReader(buf), bss))
	}
	return w.Close()
}

// envelope は ENVELOPE を作る。go-imap の ExtractEnvelope は件名や名前の encoded-word を
// 解いて UTF-8 のまま返すが、IMAP4rev1 の ENVELOPE はヘッダの生の値（7 ビット）を返す
// 決まりなので（Dovecot も同じ）、件名は生の値にし、名前は UTF-8 の encoded-word に戻す。
func envelope(buf []byte) *imap.Envelope {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(buf)))
	if err != nil {
		return nil
	}
	env := imapserver.ExtractEnvelope(h)
	env.Subject = unfold(h.Get("Subject"))
	for _, l := range [][]imap.Address{env.From, env.Sender, env.ReplyTo, env.To, env.Cc, env.Bcc} {
		for i := range l {
			if !isASCII(l[i].Name) {
				l[i].Name = mime.BEncoding.Encode("UTF-8", l[i].Name)
			}
		}
	}
	return env
}

func unfold(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "")
	return strings.ReplaceAll(s, "\n", "")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ---- SEARCH（go-imap の imapmemserver を元にした。MIT License） ----

// searchCtx は 1 通の検索中に本文を 1 回だけ読むためのもの。
type searchCtx struct {
	mb  *mailbox
	m   *message
	buf []byte
	err error
	hdr *gomessage.Entity // キャッシュのヘッダ
}

// header は、キャッシュのヘッダで fields を全部調べられるならそれ、だめなら本文ごと読んだもの。
func (sc *searchCtx) header(fields []string) gomessage.Header {
	ok := true
	for _, k := range fields {
		if droppedField(k) {
			ok = false
		}
	}
	if ok && sc.buf == nil {
		if sc.hdr == nil {
			if info, err := sc.mb.infoLocked(sc.m); err == nil && info.Hdr != nil {
				sc.hdr, _ = gomessage.Read(bytes.NewReader(info.Hdr))
			}
		}
		if sc.hdr != nil {
			return sc.hdr.Header
		}
	}
	return sc.entity().Header
}

func (sc *searchCtx) body() []byte {
	if sc.buf == nil && sc.err == nil {
		sc.buf, sc.err = readCRLF(sc.m.path)
	}
	return sc.buf
}

func (sc *searchCtx) entity() *gomessage.Entity {
	e, _ := gomessage.Read(bytes.NewReader(sc.body()))
	if e == nil {
		e, _ = gomessage.New(gomessage.Header{}, bytes.NewReader(nil))
	}
	return e
}

func (sc *searchCtx) match(seqNum uint32, c *imap.SearchCriteria) bool {
	m := sc.m
	for _, seqSet := range c.SeqNum {
		if seqNum == 0 || !seqSet.Contains(seqNum) {
			return false
		}
	}
	for _, uidSet := range c.UID {
		if !uidSet.Contains(m.uid) {
			return false
		}
	}
	if !c.Since.IsZero() || !c.Before.IsZero() {
		if !matchDate(sc.mb.dateLocked(m), c.Since, c.Before) {
			return false
		}
	}
	for _, f := range c.Flag {
		if !hasFlag(m.flags, f) {
			return false
		}
	}
	for _, f := range c.NotFlag {
		if hasFlag(m.flags, f) {
			return false
		}
	}
	if c.Larger != 0 && sc.mb.sizeLocked(m) <= c.Larger {
		return false
	}
	if c.Smaller != 0 && sc.mb.sizeLocked(m) >= c.Smaller {
		return false
	}
	if len(c.Header) > 0 || !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
		var keys []string
		for _, hc := range c.Header {
			keys = append(keys, hc.Key)
		}
		if !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
			keys = append(keys, "Date")
		}
		h := mail.Header{Header: sc.header(keys)}
		for _, hc := range c.Header {
			if !matchHeaderFields(h.FieldsByKey(hc.Key), hc.Value) {
				return false
			}
		}
		if !c.SentSince.IsZero() || !c.SentBefore.IsZero() {
			t, err := h.Date()
			if err != nil || !matchDate(t, c.SentSince, c.SentBefore) {
				return false
			}
		}
	}
	for _, text := range c.Text {
		if !matchEntity(sc.entity(), text, true) {
			return false
		}
	}
	for _, body := range c.Body {
		if !matchEntity(sc.entity(), body, false) {
			return false
		}
	}
	for i := range c.Not {
		if sc.match(seqNum, &c.Not[i]) {
			return false
		}
	}
	for i := range c.Or {
		if !sc.match(seqNum, &c.Or[i][0]) && !sc.match(seqNum, &c.Or[i][1]) {
			return false
		}
	}
	return true
}

func matchDate(t, since, before time.Time) bool {
	// RFC 3501 の日付比較はタイムゾーンを見ない
	t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if !since.IsZero() && t.Before(since) {
		return false
	}
	if !before.IsZero() && !t.Before(before) {
		return false
	}
	return true
}

func matchHeaderFields(fields gomessage.HeaderFields, pattern string) bool {
	if pattern == "" {
		return fields.Len() > 0
	}
	pattern = strings.ToLower(pattern)
	for fields.Next() {
		v, _ := fields.Text() // MIME encoded-word を解いた値（日本語の件名でも一致する）
		if strings.Contains(strings.ToLower(v), pattern) {
			return true
		}
	}
	return false
}

func matchEntity(e *gomessage.Entity, pattern string, includeHeader bool) bool {
	if pattern == "" {
		return true
	}
	if includeHeader && matchHeaderFields(e.Header.Fields(), pattern) {
		return true
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				return false
			} else if err != nil {
				return false
			}
			if matchEntity(part, pattern, includeHeader) {
				return true
			}
		}
	}
	t, _, err := e.Header.ContentType()
	if err != nil {
		t = "text/plain"
	}
	if !strings.HasPrefix(t, "text/") && !strings.HasPrefix(t, "message/") {
		return false
	}
	buf, err := io.ReadAll(e.Body) // go-message が charset を UTF-8 に変換する
	if err != nil && len(buf) == 0 {
		return false
	}
	return bytes.Contains(bytes.ToLower(buf), bytes.ToLower([]byte(pattern)))
}

// flagRecent は IMAP4rev1 の \Recent。go-imap v2 は定義していない。Maildir には保存しない。
const flagRecent imap.Flag = `\Recent`
