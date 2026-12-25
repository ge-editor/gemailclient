// Package undo は利用者の操作で動いたメール（移動・ゴミ箱への削除・迷惑メールの指定と解除・振り分けの
// 実行）を元に戻す。
//
// 操作を始めるときに History.Begin、終わったら Op.End を呼び、その間は Op.Core の返す Core で動かす：
// どのメールがどこからどこへ動き、どのフラグが変わったかを、その Core が書き留める。History.Undo は
// 最後の操作から順に、フラグと迷惑メールのフィルタの学習を戻し、元のメールボックスへ移す。
//
// 記録はメモリだけに置く（gemail を終えると消える）。ge には依存しない。
package undo

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/spam"
)

// MaxOps は覚えておく操作の数。古いものから忘れる。
const MaxOps = 100

// ErrNothing は、元に戻す操作が無いこと。
var ErrNothing = errors.New("undo: nothing to undo")

// History は元に戻せる操作の列。どのゴルーチンからでも呼べる。
type History struct {
	run sync.Mutex // Undo は 1 つずつ

	mu  sync.Mutex
	ops []*Op // 古い順

	// back は、元のメールボックスへ移してから returned に書くまで持つ（Returned はそれを待つ）。
	back       sync.Mutex
	returned   map[mailcore.MessageID]bool
	returnedBy map[key]bool // 新しい ID の分からないもの（サーバーに UIDPLUS が無い）
}

// New は空の History を作る。
func New() *History { return &History{} }

// Op は 1 回の操作の記録。
type Op struct {
	h     *History
	label string
	done  chan struct{}
	once  sync.Once

	mu      sync.Mutex
	items   []*item
	byID    map[mailcore.MessageID]*item // 今の ID から
	lessons []spam.Lesson
}

// key はメールを ID のほかで見分けるもの。Message-ID ヘッダが無ければ到着時刻も使う。
type key struct {
	header string
	size   int64
	date   int64
}

func keyOf(s mailcore.Summary) key {
	k := key{header: s.Envelope.MessageIDHeader, size: s.Size}
	if k.header == "" {
		k.date = s.InternalDate.Unix()
	}
	return k
}

// item は操作の対象のメール 1 通。
type item struct {
	orig mailcore.MessageID // 操作の前の ID
	now  mailcore.MessageID // 今の ID（分からなければ空。box の中を key で探す）
	from mailcore.MailboxID // 操作の前のメールボックス
	box  mailcore.MailboxID // 今のメールボックス
	key  key
	gone bool // 完全に消した

	flags          map[mailcore.Flag]bool // 今のフラグ
	added, removed map[mailcore.Flag]bool // 操作で付いた・外れたフラグ
	lesson         *spam.Lesson
}

func (it *item) changed() bool {
	return it.gone || it.box != it.from || len(it.added)+len(it.removed) > 0 || it.lesson != nil
}

// flag は f が付いた（on）・外れたことを書く。元と同じになれば変化なしに戻る。
func (it *item) flag(f mailcore.Flag, on bool) {
	if it.flags[f] == on {
		return
	}
	it.flags[f] = on
	same, other := it.added, it.removed
	if !on {
		same, other = other, same
	}
	if other[f] {
		delete(other, f)
	} else {
		same[f] = true
	}
}

// Begin は操作を始める。label は操作の名前（結果の文に出す）。操作を別のゴルーチンでするときも、
// 利用者が命じたところで呼ぶ（続けて Undo が呼ばれても、順番が入れ替わらない）。必ず End を呼ぶ。
func (h *History) Begin(label string) *Op {
	op := &Op{h: h, label: label, done: make(chan struct{}), byID: map[mailcore.MessageID]*item{}}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ops = append(h.ops, op)
	if n := len(h.ops) - MaxOps; n > 0 {
		h.ops = slices.Delete(h.ops, 0, n)
	}
	return op
}

// End は操作を終える。何も変わらなかった操作は忘れる（nil の Op なら何もしない）。
func (op *Op) End() {
	if op == nil {
		return
	}
	op.once.Do(func() {
		op.mu.Lock()
		for i := range op.lessons {
			l := &op.lessons[i]
			for _, it := range op.items {
				if it.orig == l.ID {
					it.lesson = l
				}
			}
		}
		op.items = slices.DeleteFunc(op.items, func(it *item) bool { return !it.changed() })
		empty := len(op.items) == 0
		op.mu.Unlock()
		if empty {
			op.h.mu.Lock()
			op.h.ops = slices.DeleteFunc(op.h.ops, func(o *Op) bool { return o == op })
			op.h.mu.Unlock()
		}
		close(op.done)
	})
}

// Learned は操作でフィルタが学んだことを書き留める（Op.Core でフラグを変えるか動かしたメールのもの）。
func (op *Op) Learned(l []spam.Lesson) {
	op.mu.Lock()
	defer op.mu.Unlock()
	op.lessons = append(op.lessons, l...)
}

// Clear は全部忘れる（別のメールの名前に切り替えるとき）。
func (h *History) Clear() {
	h.mu.Lock()
	h.ops = nil
	h.mu.Unlock()
	h.back.Lock()
	h.returned, h.returnedBy = nil, nil
	h.back.Unlock()
}

// Returned は s が Undo で戻したメールか。新着の振り分け（autosort）が、戻したメールを新着と見て
// また動かさないように使う。戻している途中なら終わるのを待つ。
func (h *History) Returned(s mailcore.Summary) bool {
	h.back.Lock()
	defer h.back.Unlock()
	return h.returned[s.ID] || h.returnedBy[keyOf(s)]
}

// ---- 書き留める Core ----

type recorder struct {
	mailcore.Core
	op *Op
}

// Core は c の Move・Delete・SetFlags を書き留める Core を返す（nil の Op なら c のまま）。
func (op *Op) Core(c mailcore.Core) mailcore.Core {
	if op == nil {
		return c
	}
	return &recorder{Core: c, op: op}
}

// look は、まだ知らないメールの今の場所とフラグを調べておく。調べられないメールは書き留められないが、
// 操作は止めない。
func (r *recorder) look(ctx context.Context, ids []mailcore.MessageID) {
	op := r.op
	op.mu.Lock()
	var ask []mailcore.MessageID
	for _, id := range ids {
		if op.byID[id] == nil {
			ask = append(ask, id)
		}
	}
	op.mu.Unlock()
	if len(ask) == 0 {
		return
	}
	sums, err := r.Core.Summaries(ctx, ask)
	if err != nil {
		return
	}
	op.mu.Lock()
	defer op.mu.Unlock()
	for _, s := range sums {
		it := &item{orig: s.ID, now: s.ID, from: s.Mailbox, box: s.Mailbox, key: keyOf(s),
			flags: map[mailcore.Flag]bool{}, added: map[mailcore.Flag]bool{}, removed: map[mailcore.Flag]bool{}}
		for _, f := range s.Flags {
			it.flags[f] = true
		}
		op.items = append(op.items, it)
		op.byID[s.ID] = it
	}
}

// succeeded は err で終わった操作のうち、できた ID か。
func succeeded(err error) func(mailcore.MessageID) bool {
	if err == nil {
		return func(mailcore.MessageID) bool { return true }
	}
	ok := map[mailcore.MessageID]bool{}
	var me *mailcore.Error
	if errors.As(err, &me) && me.Partial != nil {
		for _, id := range me.Partial.Succeeded {
			ok[id] = true
		}
	}
	return func(id mailcore.MessageID) bool { return ok[id] }
}

// place は id のメールが box に動いて ID が now になったと書く（op.mu を持って呼ぶ）。
func (op *Op) place(id, now mailcore.MessageID, box mailcore.MailboxID) {
	it := op.byID[id]
	if it == nil {
		return
	}
	delete(op.byID, id)
	it.now, it.box = now, box
	if now != "" {
		op.byID[now] = it
	}
}

func (r *recorder) Move(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	r.look(ctx, ids)
	out, err := r.Core.Move(ctx, ids, to)
	ok := succeeded(err)
	r.op.mu.Lock()
	defer r.op.mu.Unlock()
	for i, id := range ids {
		if ok(id) {
			now := mailcore.MessageID("")
			if i < len(out) {
				now = out[i]
			}
			r.op.place(id, now, to)
		}
	}
	return out, err
}

func (r *recorder) Delete(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Placement, error) {
	r.look(ctx, ids)
	out, err := r.Core.Delete(ctx, ids)
	ok := succeeded(err)
	r.op.mu.Lock()
	defer r.op.mu.Unlock()
	for i, id := range ids {
		it := r.op.byID[id]
		if it == nil || !ok(id) || i >= len(out) {
			continue
		}
		switch p := out[i]; p.Mailbox {
		case "":
			it.gone = true
		case it.box: // \Deleted を付けただけ
			it.flag(mailcore.FlagDeleted, true)
		default:
			r.op.place(id, p.ID, p.Mailbox)
		}
	}
	return out, err
}

func (r *recorder) SetFlags(ctx context.Context, ids []mailcore.MessageID, ch mailcore.FlagChange) error {
	r.look(ctx, ids)
	err := r.Core.SetFlags(ctx, ids, ch)
	ok := succeeded(err)
	r.op.mu.Lock()
	defer r.op.mu.Unlock()
	for _, id := range ids {
		it := r.op.byID[id]
		if it == nil || !ok(id) {
			continue
		}
		for _, f := range ch.Add {
			if !slices.Contains(ch.Remove, f) {
				it.flag(f, true)
			}
		}
		for _, f := range ch.Remove {
			it.flag(f, false)
		}
	}
	return err
}

// ---- 元に戻す ----

// Result は Undo の結果。
type Result struct {
	Label    string // 戻した操作の名前
	Restored int    // 元に戻した数
	Missing  int    // もう見つからなかった数（ほかで動かした・消した）
	Gone     int    // 完全に消してあって戻せない数
	Failed   int    // できなかった数
	Err      error  // できなかった最初の理由
	// Again は、できなかった分を次の Undo でもう一度試すこと（接続が切れたときなど）。
	Again bool
	// To は戻した先のメールボックス（動かしたものだけ）。
	To []mailcore.MailboxID
	// Unlearned はフィルタの学習を取り消した数、LearnErr は取り消せなかった最初の理由。
	Unlearned int
	LearnErr  error
}

// pop は最後の操作を取り出す。まだ終わっていなければ待つ。
func (h *History) pop(ctx context.Context) (*Op, error) {
	for {
		h.mu.Lock()
		if len(h.ops) == 0 {
			h.mu.Unlock()
			return nil, ErrNothing
		}
		op := h.ops[len(h.ops)-1]
		h.mu.Unlock()
		select {
		case <-op.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		h.mu.Lock()
		i := slices.Index(h.ops, op)
		if i >= 0 {
			h.ops = slices.Delete(h.ops, i, i+1)
		}
		h.mu.Unlock()
		if i >= 0 {
			return op, nil
		}
		// 何も変えずに終わった：その前の操作
	}
}

// Undo は最後の操作を元に戻す（続けて呼べば、その前の操作）。戻す操作が無ければ ErrNothing。
// f はフィルタ（使っていなければ nil でよい）。
func (h *History) Undo(ctx context.Context, c mailcore.Core, f *spam.Filter) (Result, error) {
	h.run.Lock()
	defer h.run.Unlock()
	op, err := h.pop(ctx)
	if err != nil {
		return Result{}, err
	}
	res := Result{Label: op.label}
	var items []*item
	for _, it := range op.items {
		if it.gone {
			res.Gone++
		} else {
			items = append(items, it)
		}
	}
	var again []*item
	fail := func(l []*item, err error) {
		if len(l) == 0 {
			return
		}
		res.Failed += len(l)
		if res.Err == nil {
			res.Err = err
		}
		if transient(err) {
			again = append(again, l...)
		}
	}
	found, err := locate(ctx, c, items)
	if err != nil {
		fail(items, err)
		found = nil
	} else {
		res.Missing = len(items) - len(found)
	}

	// 移すと ID が変わるので、学習とフラグを先に戻す
	for _, it := range found {
		if it.lesson == nil {
			continue
		}
		ok, err := f.UnlearnMessage(ctx, c, it.now, *it.lesson)
		if ok {
			res.Unlearned++
		}
		if err == nil {
			it.lesson = nil
		} else if res.LearnErr == nil {
			res.LearnErr = err
		}
	}
	bad := map[*item]bool{}
	for _, g := range flagGroups(found) {
		err := c.SetFlags(ctx, ids(g.items), g.ch)
		ok := succeeded(err)
		var failed []*item
		for _, it := range g.items {
			switch {
			case ok(it.now):
				it.added, it.removed = nil, nil
			case it.box != it.from && !transient(err) && keywordsOnly(g.ch):
				// キーワードを受け付けないサーバーもあるので、付けられなくても移す
			default:
				bad[it] = true
				failed = append(failed, it)
			}
		}
		fail(failed, err)
	}

	byBox := map[mailcore.MailboxID][]*item{}
	for _, it := range found {
		switch {
		case bad[it]:
		case it.box == it.from:
			res.Restored++
		default:
			if byBox[it.from] == nil {
				res.To = append(res.To, it.from)
			}
			byBox[it.from] = append(byBox[it.from], it)
		}
	}
	res.To = slices.DeleteFunc(res.To, func(to mailcore.MailboxID) bool {
		l := byBox[to]
		failed, err := h.moveBack(ctx, c, l, to)
		fail(failed, err)
		res.Restored += len(l) - len(failed)
		return len(failed) == len(l)
	})

	if len(again) > 0 {
		op.items = again
		res.Again = true
		h.mu.Lock()
		h.ops = append(h.ops, op)
		h.mu.Unlock()
	}
	return res, nil
}

// moveBack は l を元のメールボックス to へ移し、できなかったものを返す。
func (h *History) moveBack(ctx context.Context, c mailcore.Core, l []*item, to mailcore.MailboxID) ([]*item, error) {
	h.back.Lock()
	defer h.back.Unlock()
	out, err := c.Move(ctx, ids(l), to)
	ok := succeeded(err)
	var failed []*item
	moved := map[mailcore.MessageID]mailcore.MessageID{}
	for i, it := range l {
		if !ok(it.now) {
			failed = append(failed, it)
			continue
		}
		now := mailcore.MessageID("")
		if i < len(out) {
			now = out[i]
		}
		if now != "" {
			if h.returned == nil {
				h.returned = map[mailcore.MessageID]bool{}
			}
			h.returned[now] = true
		} else {
			if h.returnedBy == nil {
				h.returnedBy = map[key]bool{}
			}
			h.returnedBy[it.key] = true
		}
		moved[it.orig] = now
	}
	h.rename(moved)
	return failed, err
}

// rename は、戻して ID の変わったメールを、それより前の操作の記録に反映する。
func (h *History) rename(moved map[mailcore.MessageID]mailcore.MessageID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, op := range h.ops {
		op.mu.Lock()
		for _, it := range op.items {
			if now, ok := moved[it.now]; ok && it.now != "" {
				it.now = now
			}
		}
		op.mu.Unlock()
	}
}

func ids(l []*item) []mailcore.MessageID {
	out := make([]mailcore.MessageID, len(l))
	for i, it := range l {
		out[i] = it.now
	}
	return out
}

// transient は、後でもう一度試せばできるかもしれないエラーか。
func transient(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch mailcore.KindOf(err) {
	case mailcore.KindUnavailable, mailcore.KindAuth, mailcore.KindCanceled, mailcore.KindNoSpace, mailcore.KindConflict:
		return true
	}
	return false
}

func keywordsOnly(ch mailcore.FlagChange) bool {
	return !slices.ContainsFunc(append(slices.Clone(ch.Add), ch.Remove...), func(f mailcore.Flag) bool { return !f.IsKeyword() })
}

// locate は items の今の ID を確かめ、見つかったものを返す（it.now と it.flags を今のものにする）。
// ID が分からない・違うメールになっているものは、動かした先のメールボックスを新しい順に見て探す。
func locate(ctx context.Context, c mailcore.Core, items []*item) ([]*item, error) {
	var known []mailcore.MessageID
	for _, it := range items {
		if it.now != "" {
			known = append(known, it.now)
		}
	}
	byID := map[mailcore.MessageID]mailcore.Summary{}
	if len(known) > 0 {
		sums, err := c.Summaries(ctx, known)
		if err != nil {
			return nil, err
		}
		for _, s := range sums {
			byID[s.ID] = s
		}
	}
	at := map[*item]mailcore.Summary{}
	used := map[mailcore.MessageID]bool{}
	lost := map[mailcore.MailboxID]map[key][]*item{}
	for _, it := range items {
		if s, ok := byID[it.now]; ok && s.Mailbox == it.box && keyOf(s) == it.key {
			at[it] = s
			used[s.ID] = true
			continue
		}
		if lost[it.box] == nil {
			lost[it.box] = map[key][]*item{}
		}
		lost[it.box][it.key] = append(lost[it.box][it.key], it)
	}
	for box, want := range lost {
		if err := scan(ctx, c, box, want, used, at); err != nil {
			return nil, err
		}
	}
	var found []*item
	for _, it := range items {
		s, ok := at[it]
		if !ok {
			continue
		}
		it.now = s.ID
		it.flags = map[mailcore.Flag]bool{}
		for _, f := range s.Flags {
			it.flags[f] = true
		}
		found = append(found, it)
	}
	return found, nil
}

// scanLimit は scan の見る数の上限（動かしたばかりのメールは新しい方にある）。
const scanLimit = 5000

func scan(ctx context.Context, c mailcore.Core, box mailcore.MailboxID, want map[key][]*item, used map[mailcore.MessageID]bool, at map[*item]mailcore.Summary) error {
	for off := 0; len(want) > 0 && off < scanLimit; {
		p, err := c.List(ctx, box, mailcore.ListQuery{Sort: mailcore.SortArrival, Descending: true, Offset: off, Limit: 500})
		if mailcore.KindOf(err) == mailcore.KindNotFound && err != nil {
			return nil // メールボックスごと消えた
		}
		if err != nil {
			return err
		}
		for _, s := range p.Items {
			k := keyOf(s)
			l := want[k]
			if len(l) == 0 || used[s.ID] {
				continue
			}
			at[l[0]] = s
			used[s.ID] = true
			if want[k] = l[1:]; len(l) == 1 {
				delete(want, k)
			}
		}
		off += len(p.Items)
		if len(p.Items) == 0 || off >= p.Total {
			break
		}
	}
	return nil
}

type flagGroup struct {
	ch    mailcore.FlagChange
	items []*item
}

// flagGroups はフラグを戻す変更を、同じもの同士にまとめる。もう元と同じになっているフラグは触らない。
func flagGroups(items []*item) []*flagGroup {
	var out []*flagGroup
	by := map[string]*flagGroup{}
	for _, it := range items {
		var ch mailcore.FlagChange
		for f := range it.added {
			if it.flags[f] {
				ch.Remove = append(ch.Remove, f)
			}
		}
		for f := range it.removed {
			if !it.flags[f] {
				ch.Add = append(ch.Add, f)
			}
		}
		if len(ch.Add)+len(ch.Remove) == 0 {
			continue
		}
		k := join(ch.Add) + "|" + join(ch.Remove)
		if by[k] == nil {
			by[k] = &flagGroup{ch: ch}
			out = append(out, by[k])
		}
		by[k].items = append(by[k].items, it)
	}
	return out
}

func join(l []mailcore.Flag) string {
	sort.Slice(l, func(i, j int) bool { return l[i] < l[j] })
	s := make([]string, len(l))
	for i, f := range l {
		s[i] = string(f)
	}
	return strings.Join(s, " ")
}
