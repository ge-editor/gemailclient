package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime/quotedprintable"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/textenc"
)

func fixAddrs(l []mailcore.Address) []mailcore.Address {
	for i := range l {
		l[i].Name = textenc.Header(l[i].Name)
	}
	return l
}

// fixEnvelope は Backend がデコードできなかった部分（生の Shift_JIS など）を直す。
func fixEnvelope(e mailcore.Envelope) mailcore.Envelope {
	e.Subject = textenc.Header(e.Subject)
	e.From, e.Sender, e.ReplyTo = fixAddrs(e.From), fixAddrs(e.Sender), fixAddrs(e.ReplyTo)
	e.To, e.Cc, e.Bcc = fixAddrs(e.To), fixAddrs(e.Cc), fixAddrs(e.Bcc)
	return e
}

// ---- MIME ----

func isAttachment(p mailcore.Part) bool {
	return p.Disposition == "attachment" || p.Filename != ""
}

// isBodyText は本文側の text/plain・text/html なら true。body は本文が来る位置（メール全体・
// multipart/alternative の中・multipart/related の根）で、そこでは名前が付いていても本文とみなす。
// Content-Disposition: attachment ならどこにあっても添付。
func isBodyText(p mailcore.Part, body bool) bool {
	return (p.ContentType == "text/plain" || p.ContentType == "text/html") &&
		p.Disposition != "attachment" && (body || p.Filename == "")
}

// relatedRoot は multipart/related の根（start パラメーターの Content-ID、無ければ最初）の番号。
func relatedRoot(p mailcore.Part) int {
	if start := strings.Trim(strings.TrimSpace(p.Params["start"]), "<>"); start != "" {
		for i, ch := range p.Children {
			if ch.ContentID == start {
				return i
			}
		}
	}
	return 0
}

// bodyPosition は p の i 番目の子が、本文が来る位置（isBodyText）なら true。
func bodyPosition(p mailcore.Part, i int) bool {
	return p.ContentType == "multipart/alternative" || p.ContentType == "multipart/related" && i == relatedRoot(p)
}

// pickBody は本文として表示する text/plain と text/html を選ぶ。
//   - multipart/alternative：同じ本文の別の形なので両方
//   - multipart/related：根のパート（無ければ残りから）
//   - multipart/mixed など：最初に本文があった子。それが text/plain だけなら、後の text/html も選ぶ。
//     HTML が先なら、後の text/plain（フッターなど）を本文の代わりにしない
func pickBody(p mailcore.Part) (text, html mailcore.PartID) { return pickBodyAt(p, true) }

func pickBodyAt(p mailcore.Part, body bool) (text, html mailcore.PartID) {
	if !strings.HasPrefix(p.ContentType, "multipart/") {
		switch {
		case !isBodyText(p, body):
		case p.ContentType == "text/plain":
			text = p.ID
		default:
			html = p.ID
		}
		return text, html
	}
	if p.ContentType == "multipart/related" && len(p.Children) > 0 {
		if text, html = pickBodyAt(p.Children[relatedRoot(p)], true); text != "" || html != "" {
			return text, html
		}
	}
	for i, ch := range p.Children {
		t, h := pickBodyAt(ch, bodyPosition(p, i))
		if text == "" && (html == "" || p.ContentType == "multipart/alternative") {
			text = t
		}
		if html == "" {
			html = h
		}
	}
	return text, html
}

// splitParts は末端のパートを、添付（名前付きか text 以外）と本文側の text/plain・text/html に分ける。
func splitParts(p mailcore.Part) (atts, body []mailcore.Part) {
	var walk func(p mailcore.Part, pos bool)
	walk = func(p mailcore.Part, pos bool) {
		switch {
		case strings.HasPrefix(p.ContentType, "multipart/"):
			for i, ch := range p.Children {
				walk(ch, bodyPosition(p, i))
			}
		case p.ContentType == "":
		case isBodyText(p, pos):
			body = append(body, p)
		case isAttachment(p) || !strings.HasPrefix(p.ContentType, "text/"):
			atts = append(atts, p)
		}
	}
	walk(p, true)
	return atts, body
}

// hasAttachments は一覧の添付の印。html（本文の HTML のパート、無ければ空）と同じ multipart/related に
// ある Content-ID 付きの画像は、本文に埋め込まれたロゴなどとみなして数えない。本文は読まないので、
// cid: で実際に参照されているかまでは見ない。Content-Disposition: attachment なら添付として数える。
func hasAttachments(p mailcore.Part, html mailcore.PartID) bool {
	embedded := map[mailcore.PartID]bool{}
	if html != "" {
		for _, r := range (mailcore.Message{Structure: p}).Related(html) {
			if strings.HasPrefix(r.ContentType, "image/") && r.Disposition != "attachment" {
				embedded[r.ID] = true
			}
		}
	}
	atts, _ := splitParts(p)
	for _, a := range atts {
		if !embedded[a.ID] {
			return true
		}
	}
	return false
}

func findPart(p mailcore.Part, id mailcore.PartID) (mailcore.Part, bool) {
	if p.ID == id && !strings.HasPrefix(p.ContentType, "multipart/") {
		return p, true
	}
	for _, ch := range p.Children {
		if q, ok := findPart(ch, id); ok {
			return q, true
		}
	}
	return mailcore.Part{}, false
}

// parseHeaders はヘッダを行に分け、値をデコードする。
func parseHeaders(b []byte) []mailcore.Header {
	var out []mailcore.Header
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	var cur *mailcore.Header
	var raw strings.Builder
	flush := func() {
		if cur != nil {
			cur.Value = textenc.Header(strings.TrimSpace(raw.String()))
			out = append(out, *cur)
		}
		cur = nil
		raw.Reset()
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && cur != nil {
			raw.WriteString(" " + strings.TrimSpace(line))
			continue
		}
		flush()
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		cur = &mailcore.Header{Name: strings.TrimSpace(k)}
		raw.WriteString(strings.TrimSpace(v))
	}
	flush()
	return out
}

// decodeCTE は転送符号化を外す。
func decodeCTE(r io.Reader, enc string) io.Reader {
	switch strings.ToLower(enc) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &stripSpace{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	}
	return r
}

// stripSpace は base64 の中の空白（行末の空白など）を除く。
type stripSpace struct{ r io.Reader }

func (s *stripSpace) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	j := 0
	for _, c := range p[:n] {
		if c != ' ' && c != '\t' {
			p[j] = c
			j++
		}
	}
	return j, err
}

// ---- Core の本文 API ----

func (c *Core) summaryOf(ctx context.Context, r msgRef) (mailcore.BackendSummary, error) {
	l, err := r.a.b.FetchSummaries(ctx, r.name, r.uv, []mailcore.UID{r.uid})
	r.a.noteErr(err)
	if err != nil {
		r.a.staleFromBackend(ctx, r.mbox, r.name, err)
		return mailcore.BackendSummary{}, err
	}
	if len(l) == 0 {
		return mailcore.BackendSummary{}, &mailcore.Error{Kind: mailcore.KindNotFound, Err: fmt.Errorf("message %s not found", r.id)}
	}
	return l[0], nil
}

func (c *Core) section(ctx context.Context, r msgRef, section string) ([]byte, error) {
	rc, err := r.a.b.FetchSection(ctx, r.name, r.uv, r.uid, section)
	r.a.noteErr(err)
	if err != nil {
		r.a.staleFromBackend(ctx, r.mbox, r.name, err)
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// sectionPrefix はセクションの先頭 max バイトまで。Backend が PartialFetcher なら先頭だけを読む。
func (c *Core) sectionPrefix(ctx context.Context, r msgRef, section string, max int64) ([]byte, error) {
	pf, ok := r.a.b.(mailcore.PartialFetcher)
	if !ok {
		b, err := c.section(ctx, r, section)
		if err == nil && int64(len(b)) > max {
			b = b[:max]
		}
		return b, err
	}
	rc, err := pf.FetchSectionPartial(ctx, r.name, r.uv, r.uid, section, 0, max)
	r.a.noteErr(err)
	if err != nil {
		r.a.staleFromBackend(ctx, r.mbox, r.name, err)
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, max))
}

// Message はヘッダと MIME 構造（本文は含まない）。
func (c *Core) Message(ctx context.Context, id mailcore.MessageID) (mailcore.Message, error) {
	r, err := c.resolveMessage(ctx, id)
	if err != nil {
		return mailcore.Message{}, opErr("Message", accountOf(mailcore.MailboxID(id)), "", err)
	}
	s, err := c.summaryOf(ctx, r)
	if err != nil {
		return mailcore.Message{}, opErr("Message", r.a.cfg.ID, r.mbox, err)
	}
	hdr, err := c.section(ctx, r, "HEADER")
	if err != nil {
		return mailcore.Message{}, opErr("Message", r.a.cfg.ID, r.mbox, err)
	}
	m := mailcore.Message{Summary: r.a.toSummary(r.mbox, r.uv, s), Headers: parseHeaders(hdr), Structure: s.Structure}
	m.TextPart, m.HTMLPart = pickBody(s.Structure)
	var body []mailcore.Part
	m.Attachments, body = splitParts(s.Structure)
	for _, p := range body {
		if p.ID != m.TextPart {
			m.BodyParts = append(m.BodyParts, p)
		}
	}
	return m, nil
}

// Text は text/* のパートを UTF-8 にして返す。part が空なら本文（text/plain、無ければ text/html）。
// 原文は OpenPart / OpenRaw でそのまま取れる。
func (c *Core) Text(ctx context.Context, id mailcore.MessageID, part mailcore.PartID) (mailcore.TextBody, error) {
	return c.text(ctx, "Text", id, part, 0)
}

// TextPrefix は Text の先頭（およそ max バイト）だけ。サーバーからも先頭だけ読む。
func (c *Core) TextPrefix(ctx context.Context, id mailcore.MessageID, part mailcore.PartID, max int64) (mailcore.TextBody, error) {
	if max <= 0 {
		return c.Text(ctx, id, part)
	}
	return c.text(ctx, "TextPrefix", id, part, max)
}

// encodedLimit は、外したあとでおよそ max バイトになる転送符号化のままの大きさ。
func encodedLimit(enc string, max int64) int64 {
	switch strings.ToLower(enc) {
	case "base64":
		return max/3*4 + max/57*2 + 4 // 4/3 倍と、76 文字ごとの CRLF
	case "quoted-printable":
		return max + max/5 // =XX と柔らかい改行の分を少し
	}
	return max
}

func (c *Core) text(ctx context.Context, op string, id mailcore.MessageID, part mailcore.PartID, max int64) (mailcore.TextBody, error) {
	r, err := c.resolveMessage(ctx, id)
	if err != nil {
		return mailcore.TextBody{}, opErr(op, accountOf(mailcore.MailboxID(id)), "", err)
	}
	s, err := c.summaryOf(ctx, r)
	if err != nil {
		return mailcore.TextBody{}, opErr(op, r.a.cfg.ID, r.mbox, err)
	}
	if part == "" {
		text, html := pickBody(s.Structure)
		if part = text; part == "" {
			part = html
		}
		if part == "" {
			return mailcore.TextBody{}, nil
		}
	}
	p, ok := findPart(s.Structure, part)
	if !ok {
		return mailcore.TextBody{}, &mailcore.Error{Kind: mailcore.KindNotFound, Op: "Text", Account: r.a.cfg.ID, Mailbox: r.mbox, Err: fmt.Errorf("no part %q", part)}
	}
	var raw []byte
	truncated := false
	var remaining int64
	if lim := encodedLimit(p.Encoding, max); max > 0 && (p.Size <= 0 || p.Size > lim) {
		raw, err = c.sectionPrefix(ctx, r, string(part), lim+1)
		if err == nil && int64(len(raw)) > lim {
			truncated = true
			raw = raw[:lim]
			// 行の途中（base64 の 4 文字の組・QP の =XX・文字の途中）で切らない
			if i := bytes.LastIndexByte(raw, '\n'); i > 0 {
				raw = raw[:i+1]
			}
			if p.Size > int64(len(raw)) {
				remaining = p.Size - int64(len(raw))
				if strings.EqualFold(p.Encoding, "base64") {
					remaining = remaining / 4 * 3
				}
			}
		}
	} else {
		raw, err = c.section(ctx, r, string(part))
	}
	if err != nil {
		return mailcore.TextBody{}, opErr(op, r.a.cfg.ID, r.mbox, err)
	}
	b, err := io.ReadAll(decodeCTE(bytes.NewReader(raw), p.Encoding))
	lossy := false
	if err != nil {
		lossy = true // 壊れた base64 / QP は読めたところまで
	}
	if truncated {
		if i := bytes.LastIndexByte(b, '\n'); i > 0 {
			b = b[:i+1] // 外した後も行の終わりで切る（多バイト文字の途中を避ける）
		}
	}
	declared := p.Charset
	if declared == "" && p.ContentType == "text/html" {
		declared = textenc.Meta(b)
	}
	text, cs, l := textenc.Decode(b, declared)
	if p.Charset != "" && textenc.Normalize(p.Charset) == cs {
		cs = p.Charset // 宣言どおりなら元の表記で返す（違えば推測した charset）
	}
	return mailcore.TextBody{Part: part, Text: text, Charset: cs, Lossy: lossy || l, Truncated: truncated, Remaining: remaining}, nil
}

// OpenPart はパートの中身（転送符号化を外したもの）。
func (c *Core) OpenPart(ctx context.Context, id mailcore.MessageID, part mailcore.PartID) (io.ReadCloser, error) {
	r, err := c.resolveMessage(ctx, id)
	if err != nil {
		return nil, opErr("OpenPart", accountOf(mailcore.MailboxID(id)), "", err)
	}
	s, err := c.summaryOf(ctx, r)
	if err != nil {
		return nil, opErr("OpenPart", r.a.cfg.ID, r.mbox, err)
	}
	p, ok := findPart(s.Structure, part)
	if !ok {
		return nil, &mailcore.Error{Kind: mailcore.KindNotFound, Op: "OpenPart", Account: r.a.cfg.ID, Mailbox: r.mbox, Err: fmt.Errorf("no part %q", part)}
	}
	raw, err := c.section(ctx, r, string(part))
	if err != nil {
		return nil, opErr("OpenPart", r.a.cfg.ID, r.mbox, err)
	}
	return io.NopCloser(decodeCTE(bytes.NewReader(raw), p.Encoding)), nil
}

// OpenRaw はメール全体の原文。
func (c *Core) OpenRaw(ctx context.Context, id mailcore.MessageID) (io.ReadCloser, error) {
	r, err := c.resolveMessage(ctx, id)
	if err != nil {
		return nil, opErr("OpenRaw", accountOf(mailcore.MailboxID(id)), "", err)
	}
	raw, err := c.section(ctx, r, "")
	if err != nil {
		return nil, opErr("OpenRaw", r.a.cfg.ID, r.mbox, err)
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

// OpenRawPrefix は原文の先頭 max バイトまで（サーバーからも先頭だけ読む）。
func (c *Core) OpenRawPrefix(ctx context.Context, id mailcore.MessageID, max int64) (io.ReadCloser, error) {
	if max <= 0 {
		return c.OpenRaw(ctx, id)
	}
	r, err := c.resolveMessage(ctx, id)
	if err != nil {
		return nil, opErr("OpenRawPrefix", accountOf(mailcore.MailboxID(id)), "", err)
	}
	raw, err := c.sectionPrefix(ctx, r, "", max)
	if err != nil {
		return nil, opErr("OpenRawPrefix", r.a.cfg.ID, r.mbox, err)
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}
