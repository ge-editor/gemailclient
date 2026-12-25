package imapclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ge-editor/gemailclient/mailcore"
)

// UIDs は SEARCH / SORT で UID を返す。メールボックスを選択し直すので、返す BackendStatus の
// UIDVALIDITY は最新。
func (b *Backend) UIDs(ctx context.Context, name mailcore.MailboxName, criteria *mailcore.Criteria, srt *mailcore.BackendSort) (mailcore.BackendStatus, []mailcore.UID, error) {
	var st mailcore.BackendStatus
	var out []mailcore.UID
	err := b.do(ctx, "UIDs", true, func(c *imapclient.Client) error {
		if srt != nil && !b.has(imap.CapSort) {
			return &mailcore.Error{Kind: mailcore.KindUnsupported, Err: errors.New("server has no SORT")}
		}
		b.selected = "" // 最新の UIDVALIDITY を得るため選択し直す
		d, err := b.selectBox(c, name, 0)
		if err != nil {
			return err
		}
		st = mailcore.BackendStatus{UIDValidity: d.UIDValidity, UIDNext: mailcore.UID(d.UIDNext), Messages: int(d.NumMessages), HighestMod: d.HighestModSeq}
		sc := toSearch(criteria)
		if srt != nil {
			nums, err := c.UIDSort(&imapclient.SortOptions{SearchCriteria: sc,
				SortCriteria: []imapclient.SortCriterion{{Key: sortKey(srt.Key), Reverse: srt.Descending}}}).Wait()
			if err != nil {
				return err
			}
			out = make([]mailcore.UID, len(nums))
			for i, n := range nums {
				out[i] = mailcore.UID(n)
			}
			return nil
		}
		if d.NumMessages == 0 {
			out = nil
			return nil
		}
		sd, err := c.UIDSearch(sc, nil).Wait()
		if err != nil {
			return err
		}
		out = nil
		for _, u := range sd.AllUIDs() {
			out = append(out, mailcore.UID(u))
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		return nil
	})
	return st, out, err
}

func sortKey(k mailcore.SortKey) imapclient.SortKey {
	switch k {
	case mailcore.SortDate:
		return imapclient.SortKeyDate
	case mailcore.SortFrom:
		return imapclient.SortKeyFrom
	case mailcore.SortTo:
		return imapclient.SortKeyTo
	case mailcore.SortSubject:
		return imapclient.SortKeySubject
	case mailcore.SortSize:
		return imapclient.SortKeySize
	}
	return imapclient.SortKeyArrival
}

// toSearch は検索条件を IMAP の SEARCH にする。HasAttachment は IMAP で表せないので
// 含めない（Core が BODYSTRUCTURE で絞る）。
func toSearch(c *mailcore.Criteria) *imap.SearchCriteria {
	sc := &imap.SearchCriteria{}
	if c == nil {
		return sc
	}
	if c.Text != "" {
		sc.Text = append(sc.Text, c.Text)
	}
	if c.Body != "" {
		sc.Body = append(sc.Body, c.Body)
	}
	for _, h := range []struct{ k, v string }{{"From", c.From}, {"To", c.To}, {"Cc", c.Cc}, {"Subject", c.Subject}} {
		if h.v != "" {
			sc.Header = append(sc.Header, imap.SearchCriteriaHeaderField{Key: h.k, Value: h.v})
		}
	}
	sc.Since, sc.Before = c.Since, c.Before
	tri := func(p *bool, f imap.Flag) {
		if p == nil {
			return
		}
		if *p {
			sc.Flag = append(sc.Flag, f)
		} else {
			sc.NotFlag = append(sc.NotFlag, f)
		}
	}
	tri(c.Seen, imap.FlagSeen)
	tri(c.Flagged, imap.FlagFlagged)
	for _, f := range c.WithFlags {
		sc.Flag = append(sc.Flag, imap.Flag(f))
	}
	for _, f := range c.WithoutFlags {
		sc.NotFlag = append(sc.NotFlag, imap.Flag(f))
	}
	if len(c.Or) == 1 {
		sc.And(toSearch(&c.Or[0]))
	} else if len(c.Or) > 1 {
		// OR a (OR b (OR c d))
		var or func(l []mailcore.Criteria) imap.SearchCriteria
		or = func(l []mailcore.Criteria) imap.SearchCriteria {
			if len(l) == 1 {
				return *toSearch(&l[0])
			}
			return imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{*toSearch(&l[0]), or(l[1:])}}}
		}
		x := or(c.Or)
		sc.And(&x)
	}
	return sc
}

// FetchSummaries は一覧用の情報を取る。UIDVALIDITY ごとのキャッシュにあるメールは
// FLAGS だけを取る（エンベロープ・構造・サイズ・日付は UID が同じなら変わらない）。
// 消えた UID は結果に含めない。
func (b *Backend) FetchSummaries(ctx context.Context, name mailcore.MailboxName, uv uint32, uids []mailcore.UID) ([]mailcore.BackendSummary, error) {
	if len(uids) == 0 {
		return nil, nil
	}
	var out []mailcore.BackendSummary
	err := b.do(ctx, "FetchSummaries", true, func(c *imapclient.Client) error {
		if _, err := b.selectBox(c, name, uv); err != nil {
			return err
		}
		uv = b.selUV
		got := map[mailcore.UID]*mailcore.BackendSummary{}
		var miss, hit imap.UIDSet
		for _, u := range uids {
			if s, ok := b.cache.get(string(name), uv, u); ok {
				s := s
				got[u] = &s
				hit.AddNum(imap.UID(u))
			} else {
				miss.AddNum(imap.UID(u))
			}
		}
		if len(hit) > 0 {
			msgs, err := c.Fetch(hit, &imap.FetchOptions{UID: true, Flags: true}).Collect()
			if err != nil {
				return err
			}
			seen := map[mailcore.UID]bool{}
			for _, m := range msgs {
				u := mailcore.UID(m.UID)
				if s := got[u]; s != nil {
					s.Flags = flagsOf(m.Flags)
					seen[u] = true
				}
			}
			for u := range got {
				if !seen[u] {
					delete(got, u) // 消えた
				}
			}
		}
		if len(miss) > 0 {
			msgs, err := c.Fetch(miss, &imap.FetchOptions{UID: true, Flags: true, Envelope: true,
				InternalDate: true, RFC822Size: true, BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
				BodySection: []*imap.FetchItemBodySection{{Specifier: imap.PartSpecifierHeader, Peek: true,
					HeaderFields: []string{"References"}}}}).Collect()
			if err != nil {
				return err
			}
			for _, m := range msgs {
				s := mailcore.BackendSummary{UID: mailcore.UID(m.UID), Flags: flagsOf(m.Flags),
					InternalDate: m.InternalDate, Size: m.RFC822Size}
				if m.Envelope != nil {
					s.Envelope = toEnvelope(m.Envelope)
				}
				for _, bs := range m.BodySection {
					s.Envelope.References = parseReferences(bs.Bytes)
				}
				if m.BodyStructure != nil {
					s.Structure = toPart(m.BodyStructure, nil)
				}
				b.cache.put(string(name), uv, s)
				got[s.UID] = &s
			}
		}
		out = make([]mailcore.BackendSummary, 0, len(got))
		for _, u := range uids {
			if s := got[u]; s != nil {
				out = append(out, *s)
			}
		}
		return nil
	})
	return out, err
}

func flagsOf(fl []imap.Flag) []mailcore.Flag {
	out := make([]mailcore.Flag, 0, len(fl))
	for _, f := range fl {
		if strings.EqualFold(string(f), `\Recent`) {
			continue
		}
		out = append(out, mailcore.Flag(canonFlag(string(f))))
	}
	return out
}

// canonFlag はシステムフラグの大文字小文字をそろえる。
func canonFlag(f string) string {
	for _, s := range []mailcore.Flag{mailcore.FlagSeen, mailcore.FlagAnswered, mailcore.FlagFlagged, mailcore.FlagDeleted, mailcore.FlagDraft} {
		if strings.EqualFold(f, string(s)) {
			return string(s)
		}
	}
	return f
}

func toAddrs(l []imap.Address) []mailcore.Address {
	var out []mailcore.Address
	for _, a := range l {
		if a.IsGroupStart() || a.IsGroupEnd() {
			continue
		}
		out = append(out, mailcore.Address{Name: a.Name, Address: a.Addr()})
	}
	return out
}

func toEnvelope(e *imap.Envelope) mailcore.Envelope {
	return mailcore.Envelope{
		Date: e.Date, Subject: e.Subject,
		From: toAddrs(e.From), Sender: toAddrs(e.Sender), ReplyTo: toAddrs(e.ReplyTo),
		To: toAddrs(e.To), Cc: toAddrs(e.Cc), Bcc: toAddrs(e.Bcc),
		MessageIDHeader: e.MessageID, InReplyTo: e.InReplyTo,
	}
}

func parseReferences(hdr []byte) []string {
	s := string(hdr)
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return nil
	}
	var out []string
	for _, f := range strings.Fields(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s[i+1:])) {
		f = strings.Trim(f, "<>,")
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

var wordDecoder = func() *mime.WordDecoder {
	return &mime.WordDecoder{CharsetReader: charsetReader}
}()

// decodeParams は RFC 2231（name*=utf-8”...、継続 name*0*=）をデコードする。
func decodeParams(p map[string]string) map[string]string {
	if len(p) == 0 {
		return p
	}
	ext := false
	for k := range p {
		if strings.Contains(k, "*") {
			ext = true
		}
	}
	if !ext {
		return p
	}
	var sb strings.Builder
	sb.WriteString("x/x")
	for k, v := range p {
		sb.WriteString("; " + k + "=")
		if strings.HasSuffix(k, "*") {
			sb.WriteString(v)
		} else {
			sb.WriteString(strconv.Quote(v))
		}
	}
	if _, d, err := mime.ParseMediaType(sb.String()); err == nil {
		out := map[string]string{}
		for k, v := range p {
			if !strings.Contains(k, "*") {
				out[k] = v
			}
		}
		for k, v := range d {
			out[k] = v
		}
		return out
	}
	return p
}

// toPart は BODYSTRUCTURE を mailcore.Part にする。path は IMAP の section 番号。
func toPart(bs imap.BodyStructure, path []int) mailcore.Part {
	id := func(p []int) mailcore.PartID {
		s := make([]string, len(p))
		for i, n := range p {
			s[i] = strconv.Itoa(n)
		}
		return mailcore.PartID(strings.Join(s, "."))
	}
	switch bs := bs.(type) {
	case *imap.BodyStructureMultiPart:
		p := mailcore.Part{ID: id(path), ContentType: bs.MediaType()}
		if bs.Extended != nil {
			p.Params = decodeParams(bs.Extended.Params)
			if d := bs.Extended.Disposition; d != nil {
				p.Disposition = strings.ToLower(d.Value)
			}
		}
		for i, ch := range bs.Children {
			p.Children = append(p.Children, toPart(ch, append(append([]int(nil), path...), i+1)))
		}
		return p
	case *imap.BodyStructureSinglePart:
		if len(path) == 0 {
			path = []int{1}
		}
		params := decodeParams(bs.Params)
		p := mailcore.Part{ID: id(path), ContentType: bs.MediaType(), Params: params,
			Charset: strings.ToLower(params["charset"]), Encoding: strings.ToLower(bs.Encoding),
			ContentID: strings.Trim(bs.ID, "<>"), Size: int64(bs.Size)}
		var fn string
		if bs.Extended != nil && bs.Extended.Disposition != nil {
			p.Disposition = strings.ToLower(bs.Extended.Disposition.Value)
			fn = decodeParams(bs.Extended.Disposition.Params)["filename"]
		}
		if fn == "" {
			fn = params["name"]
		}
		if strings.Contains(fn, "=?") {
			if d, err := wordDecoder.DecodeHeader(fn); err == nil {
				fn = d
			}
		}
		p.Filename = fn
		return p
	}
	return mailcore.Part{}
}

// parseSection は "1.2"、"HEADER"、"1.2.MIME"、"TEXT" などを FETCH の項目にする。
func parseSection(s string) (*imap.FetchItemBodySection, error) {
	sec := &imap.FetchItemBodySection{Peek: true}
	for _, f := range strings.Split(s, ".") {
		if f == "" {
			continue
		}
		if n, err := strconv.Atoi(f); err == nil && n > 0 && sec.Specifier == "" {
			sec.Part = append(sec.Part, n)
			continue
		}
		switch strings.ToUpper(f) {
		case "HEADER":
			sec.Specifier = imap.PartSpecifierHeader
		case "TEXT":
			sec.Specifier = imap.PartSpecifierText
		case "MIME":
			sec.Specifier = imap.PartSpecifierMIME
		default:
			return nil, &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf("bad section %q", s)}
		}
	}
	return sec, nil
}

// FetchSection は BODY.PEEK[section] を返す（今はメモリに読んでから返す）。
func (b *Backend) FetchSection(ctx context.Context, name mailcore.MailboxName, uv uint32, uid mailcore.UID, section string) (io.ReadCloser, error) {
	return b.fetchSection(ctx, name, uv, uid, section, nil)
}

// FetchSectionPartial は BODY.PEEK[section]<offset.size>（mailcore.PartialFetcher）。
func (b *Backend) FetchSectionPartial(ctx context.Context, name mailcore.MailboxName, uv uint32, uid mailcore.UID, section string, offset, size int64) (io.ReadCloser, error) {
	if offset < 0 || size <= 0 {
		return nil, &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf("bad range %d.%d", offset, size)}
	}
	return b.fetchSection(ctx, name, uv, uid, section, &imap.SectionPartial{Offset: offset, Size: size})
}

func (b *Backend) fetchSection(ctx context.Context, name mailcore.MailboxName, uv uint32, uid mailcore.UID, section string, partial *imap.SectionPartial) (io.ReadCloser, error) {
	sec, err := parseSection(section)
	if err != nil {
		return nil, err
	}
	sec.Partial = partial
	var data []byte
	err = b.do(ctx, "FetchSection", true, func(c *imapclient.Client) error {
		if _, err := b.selectBox(c, name, uv); err != nil {
			return err
		}
		msgs, err := c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true,
			BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if mailcore.UID(m.UID) != uid {
				continue
			}
			if d := m.FindBodySection(sec); d != nil || len(m.BodySection) > 0 {
				data = d
				return nil
			}
		}
		return &mailcore.Error{Kind: mailcore.KindNotFound, Err: fmt.Errorf("UID %d not found in %q", uid, name)}
	})
	if err != nil {
		return nil, err
	}
	if partial != nil && int64(len(data)) > partial.Size {
		data = data[:partial.Size] // 多く返すサーバーにも合わせる
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

var _ mailcore.PartialFetcher = (*Backend)(nil)

func toIMAPFlags(fl []mailcore.Flag) []imap.Flag {
	out := make([]imap.Flag, len(fl))
	for i, f := range fl {
		out[i] = imap.Flag(f)
	}
	return out
}

func uidSet(uids []mailcore.UID) imap.UIDSet {
	var s imap.UIDSet
	for _, u := range uids {
		s.AddNum(imap.UID(u))
	}
	return s
}

// StoreFlags は STORE。Add と Remove の両方にあるフラグは Remove が勝つ。
func (b *Backend) StoreFlags(ctx context.Context, name mailcore.MailboxName, uv uint32, uids []mailcore.UID, ch mailcore.FlagChange) error {
	if len(uids) == 0 {
		return nil
	}
	rm := map[mailcore.Flag]bool{}
	for _, f := range ch.Remove {
		rm[f] = true
	}
	var add []mailcore.Flag
	for _, f := range ch.Add {
		if !rm[f] {
			add = append(add, f)
		}
	}
	return b.do(ctx, "StoreFlags", false, func(c *imapclient.Client) error {
		if _, err := b.selectBox(c, name, uv); err != nil {
			return err
		}
		set := uidSet(uids)
		if len(add) > 0 {
			if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: toIMAPFlags(add)}, nil).Close(); err != nil {
				return err
			}
		}
		if len(ch.Remove) > 0 {
			if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: toIMAPFlags(ch.Remove)}, nil).Close(); err != nil {
				return err
			}
		}
		return nil
	})
}

// mapUIDs は COPYUID / MOVE の (src, dst) の対応を uids の順に並べる。
func mapUIDs(uids []mailcore.UID, src, dst imap.NumSet) []mailcore.UID {
	out := make([]mailcore.UID, len(uids))
	s, ok1 := src.(imap.UIDSet)
	d, ok2 := dst.(imap.UIDSet)
	if !ok1 || !ok2 {
		return out
	}
	sl, ok1 := s.Nums()
	dl, ok2 := d.Nums()
	if !ok1 || !ok2 || len(sl) != len(dl) {
		return out
	}
	m := map[mailcore.UID]mailcore.UID{}
	for i := range sl {
		m[mailcore.UID(sl[i])] = mailcore.UID(dl[i])
	}
	for i, u := range uids {
		out[i] = m[u]
	}
	return out
}

// Copy は UID COPY。UIDPLUS があれば COPYUID から移動先の UID を返す。
func (b *Backend) Copy(ctx context.Context, from mailcore.MailboxName, uv uint32, uids []mailcore.UID, to mailcore.MailboxName) ([]mailcore.UID, error) {
	var out []mailcore.UID
	err := b.do(ctx, "Copy", false, func(c *imapclient.Client) error {
		var err error
		out, err = b.copyLocked(c, from, uv, uids, to)
		return err
	})
	return out, err
}

func (b *Backend) copyLocked(c *imapclient.Client, from mailcore.MailboxName, uv uint32, uids []mailcore.UID, to mailcore.MailboxName) ([]mailcore.UID, error) {
	if _, err := b.selectBox(c, from, uv); err != nil {
		return nil, err
	}
	d, err := c.Copy(uidSet(uids), string(to)).Wait()
	if err != nil {
		return nil, err
	}
	if !b.bcaps.UIDPlus {
		return make([]mailcore.UID, len(uids)), nil
	}
	return mapUIDs(uids, d.SourceUIDs, d.DestUIDs), nil
}

// Move は UID MOVE。MOVE が無ければ COPY → STORE +\Deleted → 該当 UID だけ EXPUNGE
// （expungeOnly を参照）。
func (b *Backend) Move(ctx context.Context, from mailcore.MailboxName, uv uint32, uids []mailcore.UID, to mailcore.MailboxName) ([]mailcore.UID, error) {
	var out []mailcore.UID
	err := b.do(ctx, "Move", false, func(c *imapclient.Client) error {
		if b.bcaps.Move {
			if _, err := b.selectBox(c, from, uv); err != nil {
				return err
			}
			d, err := c.Move(uidSet(uids), string(to)).Wait()
			if err != nil {
				return err
			}
			if b.bcaps.UIDPlus {
				out = mapUIDs(uids, d.SourceUIDs, d.DestUIDs)
			} else {
				out = make([]mailcore.UID, len(uids))
			}
			return nil
		}
		var err error
		if out, err = b.copyLocked(c, from, uv, uids, to); err != nil {
			return err
		}
		if err := c.Store(uidSet(uids), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		return b.expungeOnly(c, uids)
	})
	return out, err
}

// expungeOnly は選択中のメールボックスで uids だけを消す。
//
// UIDPLUS があれば UID EXPUNGE。無ければ EXPUNGE しかないので、他に \Deleted の付いた
// メールがあれば一時的に \Deleted を外し、EXPUNGE の後で付け直す（その間に他の端末が
// EXPUNGE すると、それらは消えずに残るだけで、失われはしない）。
func (b *Backend) expungeOnly(c *imapclient.Client, uids []mailcore.UID) error {
	if b.bcaps.UIDPlus {
		return c.UIDExpunge(uidSet(uids)).Close()
	}
	mine := uidSet(uids)
	sd, err := c.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}, Not: []imap.SearchCriteria{{UID: []imap.UIDSet{mine}}}}, nil).Wait()
	if err != nil {
		return err
	}
	others := sd.AllUIDs()
	var oset imap.UIDSet
	oset.AddNum(others...)
	if len(others) > 0 {
		if err := c.Store(oset, &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
	}
	err = c.Expunge().Close()
	if len(others) > 0 {
		if rerr := c.Store(oset, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err == nil {
			err = rerr
		}
	}
	return err
}

// Expunge は uids が空なら EXPUNGE、あれば uids だけ（expungeOnly）。
func (b *Backend) Expunge(ctx context.Context, name mailcore.MailboxName, uv uint32, uids []mailcore.UID) error {
	return b.do(ctx, "Expunge", false, func(c *imapclient.Client) error {
		if _, err := b.selectBox(c, name, uv); err != nil {
			return err
		}
		if len(uids) == 0 {
			return c.Expunge().Close()
		}
		return b.expungeOnly(c, uids)
	})
}

// Append は APPEND。UIDPLUS があれば APPENDUID を返す。
func (b *Backend) Append(ctx context.Context, name mailcore.MailboxName, raw io.Reader, flags []mailcore.Flag, date time.Time) (uint32, mailcore.UID, error) {
	data, err := io.ReadAll(raw)
	if err != nil {
		return 0, 0, err
	}
	data = toCRLF(data)
	var uv uint32
	var uid mailcore.UID
	err = b.do(ctx, "Append", false, func(c *imapclient.Client) error {
		cmd := c.Append(string(name), int64(len(data)), &imap.AppendOptions{Flags: toIMAPFlags(flags), Time: date})
		if _, err := cmd.Write(data); err != nil {
			cmd.Close()
			return err
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		d, err := cmd.Wait()
		if err != nil {
			return err
		}
		if b.bcaps.UIDPlus {
			uv, uid = d.UIDValidity, mailcore.UID(d.UID)
		}
		return nil
	})
	return uv, uid, err
}

// toCRLF は改行を CRLF にそろえる（IMAP のメッセージは CRLF）。
func toCRLF(b []byte) []byte {
	if !bytes.Contains(b, []byte("\n")) || (bytes.Count(b, []byte("\r\n")) == bytes.Count(b, []byte("\n"))) {
		return b
	}
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
}
