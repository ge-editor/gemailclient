// Package dedupe は同じメールの写し（重複）を見つけて、1 通を残して削除する。
//
// 同じメールとみなすのは、1 つのメールボックスの中で、Message-ID が同じで、原文も同じもの。原文は
// 必ず取って比べ、Message-ID だけでは決めない。受信の経路で付くヘッダ（transit）だけは違ってよい
// （2 つのアドレスに届いた写しなど）。次の場合は、経路のヘッダも含めて全部が同じものだけにする：
//
//   - Message-ID の無いメール
//   - ゴミ箱の中（削除すると完全に消えて、元に戻せない）
//
// 残すのは一番先に届いた 1 通で、ほかの写しの既読・フラグ・キーワードを引き継ぐ。下書きと、削除の印
// （\Deleted）の付いたメールは対象にしない。
//
// Find で調べ、利用者に確かめてから Apply する。ge には依存しない。
package dedupe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Group は同じメールの組。
type Group struct {
	Keep   mailcore.Summary
	Remove []mailcore.Summary // 1 通以上
	// Variants は Remove のうち、経路のヘッダが Keep と違うものの数。
	Variants int
}

// Plan は Find の結果。
type Plan struct {
	Checked int // 調べたメールの数
	Groups  []Group
}

// Count は削除するメールの数。
func (p Plan) Count() int {
	n := 0
	for _, g := range p.Groups {
		n += len(g.Remove)
	}
	return n
}

// Variants は削除するメールのうち、経路のヘッダが残すものと違うものの数。
func (p Plan) Variants() int {
	n := 0
	for _, g := range p.Groups {
		n += g.Variants
	}
	return n
}

// Add は q を p に足す（メールボックスごとに調べたものをまとめる）。
func (p *Plan) Add(q Plan) {
	p.Checked += q.Checked
	p.Groups = append(p.Groups, q.Groups...)
}

// Find は box のメール items から重複を探す。原文を取るのは、Message-ID など一覧の情報が同じものだけ。
func Find(ctx context.Context, c mailcore.Core, box mailcore.Mailbox, items []mailcore.Summary) (Plan, error) {
	var p Plan
	strict := box.Use == mailcore.UseTrash
	seen := map[mailcore.MessageID]bool{}
	byKey := map[string][]mailcore.Summary{}
	var keys []string
	for _, s := range items {
		if s.Mailbox != box.ID || seen[s.ID] { // 同じ 1 通を自分の写しとみなさない
			continue
		}
		seen[s.ID] = true
		p.Checked++
		if s.Has(mailcore.FlagDeleted) || s.Has(mailcore.FlagDraft) {
			continue
		}
		k := candidateKey(s)
		if byKey[k] == nil {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], s)
	}
	for _, k := range keys {
		l := byKey[k]
		if len(l) < 2 {
			continue
		}
		// 先に届いた順（同じ時刻なら items の順）
		slices.SortStableFunc(l, func(a, b mailcore.Summary) int { return a.InternalDate.Compare(b.InternalDate) })
		gs, err := compare(ctx, c, l, strict || messageID(l[0]) == "")
		if err != nil {
			return p, err
		}
		p.Groups = append(p.Groups, gs...)
	}
	return p, nil
}

func messageID(s mailcore.Summary) string {
	return strings.Trim(strings.TrimSpace(s.Envelope.MessageIDHeader), "<>")
}

// candidateKey が同じものだけ原文を比べる。
func candidateKey(s mailcore.Summary) string {
	if id := messageID(s); id != "" {
		return "id\x00" + id
	}
	return "no\x00" + s.Envelope.Date.UTC().String() + "\x00" + s.Envelope.Subject
}

// compare は l（先に届いた順）の原文を比べ、同じもの同士の組を返す。
func compare(ctx context.Context, c mailcore.Core, l []mailcore.Summary, strict bool) ([]Group, error) {
	type found struct {
		g     Group
		exact [sha256.Size]byte
	}
	by := map[[sha256.Size]byte]*found{}
	var order []*found
	for _, s := range l {
		raw, err := readRaw(ctx, c, s.ID)
		if err != nil {
			if k := mailcore.KindOf(err); k == mailcore.KindNotFound || k == mailcore.KindStale {
				continue // 調べている間に消えた・動いた
			}
			return nil, err
		}
		if len(raw) == 0 {
			continue // 中身が分からないものは比べない
		}
		exact, same := digests(raw)
		if strict {
			same = exact
		}
		f := by[same]
		if f == nil {
			f = &found{g: Group{Keep: s}, exact: exact}
			by[same] = f
			order = append(order, f)
			continue
		}
		f.g.Remove = append(f.g.Remove, s)
		if exact != f.exact {
			f.g.Variants++
		}
	}
	var out []Group
	for _, f := range order {
		if len(f.g.Remove) > 0 {
			out = append(out, f.g)
		}
	}
	return out, nil
}

func readRaw(ctx context.Context, c mailcore.Core, id mailcore.MessageID) ([]byte, error) {
	rc, err := c.OpenRaw(ctx, id)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// transit は受信の経路のサーバーが付けるヘッダ（小文字）。これだけが違うメールは同じメールの写し。
// 送信者やメーリングリストの付けるもの（List-Id、DKIM-Signature など）は入れない。
var transit = map[string]bool{
	"received": true, "x-received": true, "received-spf": true, "return-path": true,
	"delivered-to": true, "x-delivered-to": true, "x-original-to": true, "envelope-to": true, "x-envelope-to": true,
	"authentication-results": true, "arc-seal": true, "arc-message-signature": true, "arc-authentication-results": true,
	"x-anti-virus-server": true, "x-virus-scanned": true, "x-virus-status": true,
	"x-spam-flag": true, "x-spam-status": true, "x-spam-score": true, "x-spam-level": true, "x-spam-checker-version": true,
	"x-uidl": true, "status": true, "x-status": true,
}

// digests は原文全体のハッシュと、transit のヘッダを除いたもののハッシュ（改行の CRLF と LF は区別しない）。
func digests(raw []byte) (exact, same [sha256.Size]byte) {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	exact = sha256.Sum256(raw)
	h := sha256.New()
	skip := false
	for len(raw) > 0 && raw[0] != '\n' {
		line := raw
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			line = raw[:i+1]
		}
		raw = raw[len(line):]
		if line[0] != ' ' && line[0] != '\t' { // 続きの行は前の行と同じ扱い
			name, _, ok := bytes.Cut(line, []byte(":"))
			skip = ok && transit[strings.ToLower(string(bytes.TrimSpace(name)))]
		}
		if !skip {
			h.Write(line)
		}
	}
	h.Write(raw) // 空行と本文
	h.Sum(same[:0])
	return exact, same
}

// ---- 削除 ----

// Result は Apply の結果。
type Result struct {
	Deleted int   // 削除した数
	Gone    int   // そのうち完全に消した数（元に戻せない）
	Skipped int   // 調べた後に消えた・動いた・削除の印が付いたので、そのままにした数
	Failed  int   // できなかった数
	Err     error // できなかった最初の理由
}

// Apply は p のとおりに削除する。始める前に今の状態を取り直し、残すはずのメールがもう無い組には触らない。
// 残すメールにフラグを引き継いでから、ほかを Core.Delete で消す（引き継げなかった組は消さない）。
func Apply(ctx context.Context, c mailcore.Core, p Plan) Result {
	var res Result
	fail := func(n int, err error) {
		res.Failed += n
		if res.Err == nil {
			res.Err = err
		}
	}
	var all []mailcore.MessageID
	for _, g := range p.Groups {
		all = append(all, g.Keep.ID)
		all = append(all, ids(g.Remove)...)
	}
	if len(all) == 0 {
		return res
	}
	sums, err := c.Summaries(ctx, all)
	if err != nil {
		fail(p.Count(), err)
		return res
	}
	now := map[mailcore.MessageID]mailcore.Summary{}
	for _, s := range sums {
		if !s.Has(mailcore.FlagDeleted) {
			now[s.ID] = s
		}
	}

	var groups []Group
	for _, g := range p.Groups {
		n := len(g.Remove)
		keep, ok := now[g.Keep.ID]
		if !ok {
			res.Skipped += n
			continue
		}
		fresh := Group{Keep: keep}
		for _, s := range g.Remove {
			if s, ok := now[s.ID]; ok {
				fresh.Remove = append(fresh.Remove, s)
			}
		}
		res.Skipped += n - len(fresh.Remove)
		if len(fresh.Remove) > 0 {
			groups = append(groups, fresh)
		}
	}

	// 同じ変更をまとめて引き継ぐ
	type change struct {
		ch     mailcore.FlagChange
		groups []Group
	}
	var changes []*change
	byKey := map[string]*change{}
	var remove []mailcore.MessageID
	for _, g := range groups {
		ch := inherit(g)
		if len(ch.Add)+len(ch.Remove) == 0 {
			remove = append(remove, ids(g.Remove)...)
			continue
		}
		k := join(ch.Add) + "|" + join(ch.Remove)
		if byKey[k] == nil {
			byKey[k] = &change{ch: ch}
			changes = append(changes, byKey[k])
		}
		byKey[k].groups = append(byKey[k].groups, g)
	}
	for _, x := range changes {
		var keep []mailcore.MessageID
		for _, g := range x.groups {
			keep = append(keep, g.Keep.ID)
		}
		err := c.SetFlags(ctx, keep, x.ch)
		bad := failed(keep, err)
		for _, g := range x.groups {
			if bad[g.Keep.ID] {
				fail(len(g.Remove), err)
			} else {
				remove = append(remove, ids(g.Remove)...)
			}
		}
	}
	if len(remove) == 0 {
		return res
	}
	placed, err := c.Delete(ctx, remove)
	bad := failed(remove, err)
	if len(bad) > 0 {
		fail(len(bad), err)
	}
	for i, id := range remove {
		if bad[id] {
			continue
		}
		res.Deleted++
		if i < len(placed) && placed[i].Mailbox == "" {
			res.Gone++
		}
	}
	return res
}

// inherit は残すメールに引き継ぐフラグ：どれかの写しに付いている既読・返信済み・フラグ・キーワード。
// 迷惑メールの印は互いに矛盾するので別に扱う：残すメールに利用者の指定（$Junk・$NotJunk）が無く、写しの
// 指定が 1 通りなら、それを付けてフィルタの印を外す。フィルタの印（$AutoJunk・$MaybeJunk）は引き継がない。
func inherit(g Group) mailcore.FlagChange {
	var ch mailcore.FlagChange
	junk, notJunk := false, false
	for _, s := range g.Remove {
		for _, f := range s.Flags {
			switch {
			case strings.EqualFold(string(f), string(mailcore.KeywordJunk)):
				junk = true
			case strings.EqualFold(string(f), string(mailcore.KeywordNotJunk)):
				notJunk = true
			case f == mailcore.FlagSeen, f == mailcore.FlagAnswered, f == mailcore.FlagFlagged,
				f.IsKeyword() && f != mailcore.KeywordAutoJunk && f != mailcore.KeywordMaybeJunk:
				if !g.Keep.Has(f) && !slices.Contains(ch.Add, f) {
					ch.Add = append(ch.Add, f)
				}
			}
		}
	}
	if junk != notJunk && !g.Keep.Has(mailcore.KeywordJunk) && !g.Keep.Has(mailcore.KeywordNotJunk) {
		if junk {
			ch.Add = append(ch.Add, mailcore.KeywordJunk)
		} else {
			ch.Add = append(ch.Add, mailcore.KeywordNotJunk)
		}
		for _, f := range []mailcore.Flag{mailcore.KeywordAutoJunk, mailcore.KeywordMaybeJunk} {
			if g.Keep.Has(f) {
				ch.Remove = append(ch.Remove, f)
			}
		}
	}
	slices.Sort(ch.Add)
	return ch
}

func ids(l []mailcore.Summary) []mailcore.MessageID {
	out := make([]mailcore.MessageID, len(l))
	for i, s := range l {
		out[i] = s.ID
	}
	return out
}

func join(l []mailcore.Flag) string {
	s := make([]string, len(l))
	for i, f := range l {
		s[i] = string(f)
	}
	return strings.Join(s, " ")
}

// failed は err で終わった操作のうち、できなかった ID（分からなければ全部）。
func failed(l []mailcore.MessageID, err error) map[mailcore.MessageID]bool {
	out := map[mailcore.MessageID]bool{}
	if err == nil {
		return out
	}
	var me *mailcore.Error
	if errors.As(err, &me) && me.Partial != nil {
		l = me.Partial.Failed
	}
	for _, id := range l {
		out[id] = true
	}
	return out
}
