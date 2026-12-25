// Package ui はメール Leaf に共通の部品。
//
// ge の UI ゴルーチン（キーの処理と描画。どちらも ge の uiMu を持って走る）を
// 塞がないため、Core の呼び出しはすべて Runner.Go で別のゴルーチンで行い、結果を
// 画面に反映する関数を Queue に積んで screen.Post で ge のイベントループを起こす。
// 積んだ関数は Leaf の Draw と DispatchKey の頭（どちらも UI ゴルーチン）で実行する。
package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

// wakeMarker は ge のイベントループを起こす EventInterrupt のデータ。ge は知らない
// データの割り込みを無視し、その後で画面を描き直す。
const wakeMarker = "gemail-wake"

// 差し替えられる外界（テストで置き換える）。
var (
	// Wake は ge のイベントループを起こす（どのゴルーチンからでも呼べる）。
	Wake = func() {
		if s := Screen(); s != nil {
			s.Post(tcell.NewEventInterrupt(wakeMarker))
		}
	}
	// Screen は描画先。
	Screen = func() *screen.Screen { return screen.Get() }
	// Echo はエコー行に出す。
	Echo = func(s string) { gecore.Echo.AddText(s) }
	// Dispatch は Leaf 間の要求を送る。
	Dispatch = tree.DispatchLeafRequest
)

// Echof は書式付きで Echo する。
func Echof(format string, a ...any) { Echo(fmt.Sprintf(format, a...)) }

// Queue は UI ゴルーチンで実行する関数の列。
type Queue struct {
	mu  sync.Mutex
	fns []func()
}

// Run は fn を積んで ge を起こす。どのゴルーチンからでも呼べる。
func (q *Queue) Run(fn func()) {
	q.mu.Lock()
	q.fns = append(q.fns, fn)
	q.mu.Unlock()
	Wake()
}

// Drain は積まれた関数を順に実行する（UI ゴルーチンから呼ぶ）。実行したら true。
func (q *Queue) Drain() bool {
	ran := false
	for {
		q.mu.Lock()
		fns := q.fns
		q.fns = nil
		q.mu.Unlock()
		if len(fns) == 0 {
			return ran
		}
		for _, f := range fns {
			f()
		}
		ran = true
	}
}

// Runner は Leaf の非同期処理を管理する。Close で取り消し、終わるのを待たない。
type Runner struct {
	Q      Queue
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	subs   sync.WaitGroup // 変更通知を受けるゴルーチン（閉じるまで走る）
	once   sync.Once
}

func (r *Runner) init() {
	r.once.Do(func() { r.ctx, r.cancel = context.WithCancel(context.Background()) })
}

// Context は Leaf が閉じられると取り消される ctx。
func (r *Runner) Context() context.Context { r.init(); return r.ctx }

// Go は work を別のゴルーチンで実行し、work が返した関数を UI ゴルーチンで実行する。
// Leaf が閉じられた後は、返した関数を実行しない。
func (r *Runner) Go(work func(ctx context.Context) func()) {
	r.init()
	r.wg.Add(1)
	allWork.Add(1)
	go func() {
		defer allWork.Done()
		defer r.wg.Done()
		done := work(r.ctx)
		if done == nil || r.ctx.Err() != nil {
			return
		}
		r.Q.Run(func() {
			if r.ctx.Err() == nil {
				done()
			}
		})
	}()
}

// Close は実行中の処理を取り消す。
func (r *Runner) Close() {
	r.init()
	r.cancel()
}

// allWork はすべての Runner の実行中の処理（WaitAll 用）。
var allWork sync.WaitGroup

// WaitAll はすべての Leaf の実行中の処理が終わるのを待つ（テスト用。閉じた Leaf も含む）。
func WaitAll() { allWork.Wait() }

// Wait は実行中の処理が終わるのを待つ（テスト用）。Close の後なら変更通知の受け手も待つ。
func (r *Runner) Wait() {
	r.wg.Wait()
	if r.Context().Err() != nil {
		r.subs.Wait()
	}
}

// ShortReason はエラーの理由を短くする（接続の失敗なら "connection refused" や
// "i/o timeout" など、最後の部分だけ）。
func ShortReason(err error) string {
	if err == nil {
		return ""
	}
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		s := oe.Err.Error()
		if i := strings.LastIndex(s, ": "); i >= 0 {
			s = s[i+2:]
		}
		return s
	}
	for {
		var me *mailcore.Error
		if !errors.As(err, &me) || me.Err == nil {
			return err.Error()
		}
		err = me.Err
	}
}

// ErrorText はエラーを利用者向けの短い文にする。
func ErrorText(op string, err error) string {
	if err == nil {
		return ""
	}
	var reason string
	switch mailcore.KindOf(err) {
	case mailcore.KindNotFound:
		reason = i18n.T("ui.err.notfound")
	case mailcore.KindStale:
		reason = i18n.T("ui.err.stale")
	case mailcore.KindExists:
		reason = i18n.T("ui.err.exists")
	case mailcore.KindAuth:
		reason = i18n.T("ui.err.auth")
	case mailcore.KindUnavailable:
		reason = i18n.T("ui.err.unavailable")
	case mailcore.KindReadOnly:
		reason = i18n.T("ui.err.readonly")
	case mailcore.KindUnsupported:
		reason = i18n.T("ui.err.unsupported")
	case mailcore.KindNoSpace:
		reason = i18n.T("ui.err.nospace")
	case mailcore.KindConflict:
		reason = i18n.T("ui.err.conflict")
	case mailcore.KindCanceled:
		reason = i18n.T("ui.err.canceled")
	}
	detail := err.Error()
	var me *mailcore.Error
	if errors.As(err, &me) && me.Err != nil {
		detail = me.Err.Error()
	}
	if reason == "" {
		return op + ": " + detail
	}
	if mailcore.KindOf(err) == mailcore.KindInvalid || detail == "" {
		return op + ": " + reason
	}
	return op + ": " + reason + " (" + detail + ")"
}

// ShowError はエラーをエコー行に出す（取り消しは出さない）。
func ShowError(op string, err error) {
	if err == nil || mailcore.KindOf(err) == mailcore.KindCanceled || errors.Is(err, context.Canceled) {
		return
	}
	Echo(ErrorText(op, err))
}
