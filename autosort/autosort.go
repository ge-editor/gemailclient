// Package autosort は gemail 側の自動振り分け：mailcore.Core のメールに rules.toml の規則を当てて、
// 移動・フラグ・キーワードを行う。
//
//   - Sorter は、決めたアカウント（外部 IMAP のもの）の INBOX に新しく入ったメールに規則を当てる。
//     どこまで当てたかの印を状態ディレクトリに置き、gemail を起動していなかった間に届いた分も、
//     次に起動したとき（と、接続し直したとき）に当てる。初めて動かすときは今あるメールには当てない。
//   - MakePlan と Apply は、今あるメールに当てる（ESC x mail-apply-rules）。MakePlan で何通をどこへ
//     動かすかを見せてから Apply する。
//
// ge には依存しない。
package autosort

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/rawtext"
	"github.com/ge-editor/gemailclient/rules"
)

// Item はメール 1 通と、当てる動作。
type Item struct {
	ID      mailcore.MessageID
	Subject string
	Actions rules.Actions
}

// Plan はメールに規則を当てた結果（動作の無いメールは入れない）。
type Plan struct {
	Account mailcore.AccountID
	Items   []Item
	Checked int // 調べたメールの数
}

// Summary は Plan の要約：行き先ごとの数と、フラグ・既読・キーワードを変える数。
type Summary struct {
	Moves    map[string]int
	Seen     int
	Flagged  int
	Keywords int
}

// Summarize は Plan をまとめる。
func (p Plan) Summarize() Summary {
	s := Summary{Moves: map[string]int{}}
	for _, it := range p.Items {
		a := it.Actions
		if a.Move != "" {
			s.Moves[a.Move]++
		}
		if a.Seen != nil {
			s.Seen++
		}
		if a.Flagged != nil {
			s.Flagged++
		}
		if len(a.Keywords) > 0 {
			s.Keywords++
		}
	}
	return s
}

// MoveList は行き先を数の多い順（同じなら名前順）に「行き先 数」で返す。
func (s Summary) MoveList() []string {
	type kv struct {
		k string
		v int
	}
	var l []kv
	for k, v := range s.Moves {
		l = append(l, kv{k, v})
	}
	sort.Slice(l, func(i, j int) bool {
		if l[i].v != l[j].v {
			return l[i].v > l[j].v
		}
		return l[i].k < l[j].k
	})
	out := make([]string, len(l))
	for i, x := range l {
		out[i] = fmt.Sprintf("%s %d", x.k, x.v)
	}
	return out
}

// MakePlan は summaries（同じアカウントのメール）に規則を当てる。規則がヘッダの条件を使うときは
// Core.Message で全部のヘッダを、本文の条件の結果が要るときは原文の先頭を取る。
func MakePlan(ctx context.Context, c mailcore.Core, r *rules.Rules, account mailcore.AccountID, summaries []mailcore.Summary) (Plan, error) {
	return makePlan(ctx, c, r, account, summaries, nil)
}

// makePlan は MakePlan と同じ。judge があれば、規則が行き先を決めなかったメールに当てる。
func makePlan(ctx context.Context, c mailcore.Core, r *rules.Rules, account mailcore.AccountID, summaries []mailcore.Summary,
	judge func(context.Context, *boxes, mailcore.Summary, *rules.Actions)) (Plan, error) {
	p := Plan{Account: account}
	if r.Len() == 0 && judge == nil {
		p.Checked = len(summaries)
		return p, nil
	}
	headers := r.NeedsHeaders()
	b := &boxes{c: c, account: account, paths: map[mailcore.MailboxID][]string{}}
	for _, s := range summaries {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		p.Checked++
		m := messageOf(account, s.Envelope)
		if headers {
			full, err := c.Message(ctx, s.ID)
			if err != nil {
				if k := mailcore.KindOf(err); k == mailcore.KindNotFound || k == mailcore.KindStale {
					continue // 調べている間に消えた・動いた
				}
				return p, err
			}
			hs := full.Headers
			m.Header = func(name string) []string {
				var out []string
				for _, h := range hs {
					if strings.EqualFold(h.Name, name) {
						out = append(out, h.Value)
					}
				}
				return out
			}
		}
		var bodyErr error
		m.Body = func() []string {
			t, err := bodyTexts(ctx, c, s.ID)
			bodyErr = err
			return t
		}
		a := r.Apply(m)
		if bodyErr != nil {
			if k := mailcore.KindOf(bodyErr); k == mailcore.KindNotFound || k == mailcore.KindStale {
				continue
			}
			return p, bodyErr // 本文が分からないまま動かさない
		}
		if judge != nil && a.Move == "" {
			judge(ctx, b, s, &a)
		}
		a = b.effectiveMove(ctx, effective(a, s), s)
		if a.Empty() {
			continue
		}
		p.Items = append(p.Items, Item{ID: s.ID, Subject: s.Envelope.Subject, Actions: a})
	}
	return p, nil
}

// bodyTexts は規則の body の条件に使う本文（原文の先頭だけ読む）。
func bodyTexts(ctx context.Context, c mailcore.Core, id mailcore.MessageID) ([]string, error) {
	rc, err := c.OpenRawPrefix(ctx, id, rawtext.RawLimit)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return rawtext.Texts(rc)
}

// effective は、もうそうなっているもの（既読・フラグ・キーワード）を動作から外す。
func effective(a rules.Actions, s mailcore.Summary) rules.Actions {
	if a.Seen != nil && *a.Seen == s.Has(mailcore.FlagSeen) {
		a.Seen = nil
	}
	if a.Flagged != nil && *a.Flagged == s.Has(mailcore.FlagFlagged) {
		a.Flagged = nil
	}
	var kws []string
	for _, k := range a.Keywords {
		if !s.Has(mailcore.Flag(k)) {
			kws = append(kws, k)
		}
	}
	a.Keywords = kws
	return a
}

// boxes は MakePlan の間、メールボックスのパスを覚えておく（分からなければ nil）。
type boxes struct {
	c       mailcore.Core
	account mailcore.AccountID
	paths   map[mailcore.MailboxID][]string
	junk    []string
	junkSet bool
}

func (b *boxes) path(ctx context.Context, id mailcore.MailboxID) []string {
	p, ok := b.paths[id]
	if !ok {
		if mb, err := b.c.Mailbox(ctx, id); err == nil {
			p = mb.Path
		}
		b.paths[id] = p
	}
	return p
}

// effectiveMove は、しなくてよい移動を動作から外す：もう行き先にあるもの（受信箱以外のメールボックスで
// 当てたとき）と、迷惑メールの指定を解除したもの（$NotJunk）を迷惑メールのメールボックスに戻す移動。
func (b *boxes) effectiveMove(ctx context.Context, a rules.Actions, s mailcore.Summary) rules.Actions {
	if a.Move == "" {
		return a
	}
	if samePath(a.Move, b.path(ctx, s.Mailbox)) {
		a.Move = ""
		return a
	}
	if s.Has(mailcore.KeywordNotJunk) && samePath(a.Move, b.junkPath(ctx)) {
		a.Move = ""
	}
	return a
}

// junkPath は迷惑メールのメールボックスのパス（まだ無ければ nil）。
func (b *boxes) junkPath(ctx context.Context) []string {
	if !b.junkSet {
		b.junkSet = true
		if id, err := b.c.SpecialMailbox(ctx, b.account, mailcore.UseJunk); err == nil {
			b.junk = b.path(ctx, id)
		}
	}
	return b.junk
}

// samePath は規則の行き先 "仕事/請求" がメールボックスの階層 path と同じか（INBOX は大文字小文字を区別しない）。
func samePath(move string, path []string) bool {
	segs := strings.Split(strings.Trim(move, "/"), "/")
	if len(segs) != len(path) {
		return false
	}
	for i := range segs {
		if segs[i] != path[i] && !(i == 0 && strings.EqualFold(segs[i], "INBOX") && strings.EqualFold(path[i], "INBOX")) {
			return false
		}
	}
	return true
}

func messageOf(account mailcore.AccountID, e mailcore.Envelope) rules.Message {
	conv := func(l []mailcore.Address) []rules.Address {
		out := make([]rules.Address, len(l))
		for i, a := range l {
			out[i] = rules.Address{Name: a.Name, Address: a.Address}
		}
		return out
	}
	return rules.Message{Account: string(account), From: conv(e.From), To: conv(e.To), Cc: conv(e.Cc), Subject: e.Subject}
}

// Result は Apply の結果。
type Result struct {
	Moved   map[string]int // 行き先ごとに動かした数
	Changed int            // フラグ・既読・キーワードを変えた数
	Failed  int            // できなかった数
	Err     error          // 最初のエラー
}

// Apply は Plan のとおりに動かす。フラグ・既読・キーワードを先に変え、それから行き先ごとにまとめて
// 移動する（行き先が無ければ作って購読する）。一部ができなくても残りは続け、Result に数を返す。
func Apply(ctx context.Context, c mailcore.Core, p Plan) Result {
	res := Result{Moved: map[string]int{}}
	failed := map[mailcore.MessageID]bool{}
	fail := func(ids []mailcore.MessageID, err error) {
		for _, id := range ids {
			failed[id] = true
		}
		if res.Err == nil {
			res.Err = err
		}
	}
	// フラグ：同じ変更のものをまとめる
	groups := map[string][]mailcore.MessageID{}
	moving := map[mailcore.MessageID]bool{}
	changes := map[string]mailcore.FlagChange{}
	for _, it := range p.Items {
		var fc mailcore.FlagChange
		a := it.Actions
		moving[it.ID] = a.Move != ""
		if a.Seen != nil {
			if *a.Seen {
				fc.Add = append(fc.Add, mailcore.FlagSeen)
			} else {
				fc.Remove = append(fc.Remove, mailcore.FlagSeen)
			}
		}
		if a.Flagged != nil {
			if *a.Flagged {
				fc.Add = append(fc.Add, mailcore.FlagFlagged)
			} else {
				fc.Remove = append(fc.Remove, mailcore.FlagFlagged)
			}
		}
		for _, k := range a.Keywords {
			fc.Add = append(fc.Add, mailcore.Flag(k))
		}
		if len(fc.Add)+len(fc.Remove) == 0 {
			continue
		}
		key := flagKey(fc.Add) + "|" + flagKey(fc.Remove)
		groups[key] = append(groups[key], it.ID)
		changes[key] = fc
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ids := groups[k]
		if err := c.SetFlags(ctx, ids, changes[k]); err != nil {
			bad := partialFailed(ids, err)
			res.Changed += len(ids) - len(bad)
			if keywordsOnly(changes[k]) {
				// キーワードを受け付けないサーバーもあるので、動かすものは付けられなくても動かす
				bad = slices.DeleteFunc(slices.Clone(bad), func(id mailcore.MessageID) bool { return moving[id] })
			}
			if len(bad) > 0 {
				fail(bad, err)
			}
			continue
		}
		res.Changed += len(ids)
	}
	// 移動：行き先ごと
	byDest := map[string][]mailcore.MessageID{}
	var dests []string
	for _, it := range p.Items {
		if d := it.Actions.Move; d != "" && !failed[it.ID] {
			if byDest[d] == nil {
				dests = append(dests, d)
			}
			byDest[d] = append(byDest[d], it.ID)
		}
	}
	sort.Strings(dests)
	for _, d := range dests {
		ids := byDest[d]
		to, err := Destination(ctx, c, p.Account, d)
		if err != nil {
			fail(ids, err)
			continue
		}
		if _, err := c.Move(ctx, ids, to); err != nil {
			bad := partialFailed(ids, err)
			fail(bad, err)
			res.Moved[d] += len(ids) - len(bad)
			continue
		}
		res.Moved[d] += len(ids)
	}
	res.Failed = len(failed)
	return res
}

func keywordsOnly(ch mailcore.FlagChange) bool {
	return !slices.ContainsFunc(append(slices.Clone(ch.Add), ch.Remove...), func(f mailcore.Flag) bool { return !f.IsKeyword() })
}

func flagKey(l []mailcore.Flag) string {
	s := make([]string, len(l))
	for i, f := range l {
		s[i] = string(f)
	}
	sort.Strings(s)
	return strings.Join(s, " ")
}

// partialFailed はエラーのうちできなかった ID（分からなければ全部）。
func partialFailed(ids []mailcore.MessageID, err error) []mailcore.MessageID {
	var me *mailcore.Error
	if errors.As(err, &me) && me.Partial != nil {
		return me.Partial.Failed
	}
	return ids
}

// Destination は "仕事/請求" のような行き先のメールボックスの ID。無ければ階層ごとに作って購読する。
// INBOX（大文字小文字を区別しない）は受信箱。
func Destination(ctx context.Context, c mailcore.Core, account mailcore.AccountID, path string) (mailcore.MailboxID, error) {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	if len(segs) == 1 && strings.EqualFold(segs[0], "INBOX") {
		return c.SpecialMailbox(ctx, account, mailcore.UseInbox)
	}
	boxes, err := c.Mailboxes(ctx, account, mailcore.MailboxListOptions{})
	if err != nil {
		return "", err
	}
	find := func(p []string) (mailcore.Mailbox, bool) {
		for _, mb := range boxes {
			if len(mb.Path) != len(p) {
				continue
			}
			ok := true
			for i := range p {
				a, b := mb.Path[i], p[i]
				if i == 0 && strings.EqualFold(a, "INBOX") && strings.EqualFold(b, "INBOX") {
					continue
				}
				if a != b {
					ok = false
					break
				}
			}
			if ok {
				return mb, true
			}
		}
		return mailcore.Mailbox{}, false
	}
	var parent mailcore.MailboxID
	for i := range segs {
		if mb, ok := find(segs[:i+1]); ok {
			parent = mb.ID
			if i == len(segs)-1 && !mb.Selectable {
				return "", fmt.Errorf("autosort: %q cannot hold messages", path)
			}
			continue
		}
		id, err := c.CreateMailbox(ctx, account, parent, segs[i])
		if err != nil {
			return "", err
		}
		if err := c.SetSubscribed(ctx, id, true); err != nil {
			return "", err
		}
		parent = id
	}
	return parent, nil
}
