package ui

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

// カーソルに連動した表示（メールボックス → 一覧 → 本文）を軽く保つための部品：
//   - Follower：カーソルが FollowDelay の間止まってから 1 回だけ頼む（通り過ぎた行は頼まない）
//   - Latest：読み込みは 1 つずつ。待っている間に頼まれたものは最後の 1 つだけを読む

var (
	// FollowDelay は、カーソルが止まってから隣の窓に表示を頼むまでの時間。押し続けたときの
	// キーの間隔（30 ms ほど）より長く、待たされたと感じない長さにする。
	FollowDelay = 120 * time.Millisecond
	// SupersedeGrace は、もう要らなくなった読み込みが終わるのを待つ時間。過ぎたら取り消して次を
	// 始める。取り消すと IMAP の接続を張り直すことになるので、すぐには取り消さない。
	SupersedeGrace = 2 * time.Second
)

// After は d の後に fn を UI ゴルーチンで呼ぶ（Leaf が閉じられたら呼ばない）。stop で止めても、
// もう積まれた fn は走るので、呼び手は要るかどうかを fn の中でも確かめる。
func (r *Runner) After(d time.Duration, fn func()) (stop func()) {
	ctx := r.Context()
	t := time.AfterFunc(d, func() {
		if ctx.Err() != nil {
			return
		}
		r.Q.Run(func() {
			if ctx.Err() == nil {
				fn()
			}
		})
	})
	return func() { t.Stop() }
}

// Follower はカーソルの当たっている ID を見張り、止まったら 1 回だけ知らせる（UI ゴルーチン）。
type Follower struct {
	want string // カーソルの当たっている ID（無ければ空）
	sent string // 最後に頼んだ ID
	gen  int
	stop func()
}

// Update はカーソルの当たっている ID を伝える（描くたびに呼んでよい）。変わってから FollowDelay
// の間そのままなら send を呼ぶ。空の ID と、最後に頼んだものと同じ ID では呼ばない。
func (f *Follower) Update(r *Runner, id string, send func()) {
	if id == f.want {
		return
	}
	f.Cancel()
	f.want = id
	if id == "" || id == f.sent {
		return
	}
	gen := f.gen
	f.stop = r.After(FollowDelay, func() {
		if gen == f.gen {
			f.sent = id
			send()
		}
	})
}

// Sent は id をもう頼んだことにする（Enter のとき）。待っているものはやめる。
func (f *Follower) Sent(id string) {
	f.Cancel()
	f.want, f.sent = id, id
}

// Cancel は待っているものをやめる。
func (f *Follower) Cancel() {
	f.gen++
	f.want = ""
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
}

// Latest は読み込みを 1 つずつ動かす（UI ゴルーチンから使う）。動いている間に頼まれたものは、
// 最後の 1 つだけを後で動かす。
type Latest struct {
	cur  *flight
	next func()
}

type flight struct {
	stale  atomic.Bool
	cancel context.CancelFunc
}

// Go は work を動かす。work は、stale() が true になったら（次が頼まれた）残りの読み込みを省いて
// よい。work が返す関数は Runner.Go と同じく UI ゴルーチンで呼ぶ。取り消した後に終わった古い
// 読み込みのものも呼ぶので、結果が要るかどうかは呼び手が確かめる。
func (x *Latest) Go(r *Runner, work func(ctx context.Context, stale func() bool) func()) {
	if x.cur == nil {
		x.start(r, work)
		return
	}
	first := x.next == nil
	x.next = func() { x.start(r, work) }
	if !first {
		return
	}
	f := x.cur
	f.stale.Store(true)
	r.After(SupersedeGrace, func() {
		if x.cur == f { // 応答が無い：次を待たせない
			f.cancel()
			x.finish()
		}
	})
}

func (x *Latest) start(r *Runner, work func(ctx context.Context, stale func() bool) func()) {
	ctx, cancel := context.WithCancel(r.Context())
	f := &flight{cancel: cancel}
	x.cur = f
	r.Go(func(context.Context) func() {
		done := work(ctx, f.stale.Load)
		return func() {
			cancel()
			if done != nil {
				done()
			}
			if x.cur == f {
				x.finish()
			}
		}
	})
}

// finish は動いているものを終わりにして、待っているものがあれば始める。
func (x *Latest) finish() {
	next := x.next
	x.cur, x.next = nil, nil
	if next != nil {
		next()
	}
}

// followOnly は、カーソルが当たっただけの要求なら true（窓を開かない・移らない）。
func followOnly(data any) bool {
	switch r := data.(type) {
	case mailcore.ShowMailboxRequest:
		return r.Follow
	case mailcore.ShowMessageRequest:
		return r.Follow
	}
	return false
}
