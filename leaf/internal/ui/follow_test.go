package ui

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// 端末を開かない。
func init() { Wake = func() {} }

// pump は cond が真になるまで r の結果を反映する。
func pump(t *testing.T, r *Runner, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(end) {
			t.Fatalf("timeout: %s", what)
		}
		r.Q.Drain()
		time.Sleep(time.Millisecond)
	}
}

func quiet(t *testing.T, delay, grace time.Duration) *Runner {
	oldDelay, oldGrace := FollowDelay, SupersedeGrace
	FollowDelay, SupersedeGrace = delay, grace
	r := &Runner{}
	t.Cleanup(func() {
		r.Close()
		r.Wait()
		FollowDelay, SupersedeGrace = oldDelay, oldGrace
	})
	return r
}

// 通り過ぎた ID は頼まず、止まった ID だけを 1 回頼む。最後に頼んだものに戻ったら頼まない。
func TestFollower(t *testing.T) {
	r := quiet(t, 40*time.Millisecond, time.Hour)
	var f Follower
	var got []string
	at := func(id string) { f.Update(r, id, func() { got = append(got, id) }) }
	settle := func() {
		for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
			r.Q.Drain()
		}
	}
	for i := 0; i < 30; i++ {
		at(fmt.Sprint(i))
		at(fmt.Sprint(i)) // 描き直しでは数え直さない
		r.Q.Drain()
	}
	settle()
	if !slices.Equal(got, []string{"29"}) {
		t.Fatalf("sent %v", got)
	}
	at("1")
	at("29") // 戻った
	settle()
	at("2")
	at("") // 頼む前に、何も無い行へ
	settle()
	at("3")
	f.Sent("3") // Enter
	at("3")
	settle()
	if !slices.Equal(got, []string{"29"}) {
		t.Errorf("sent %v", got)
	}
}

// 読み込みは同時に 1 つで、待っている間に頼まれたものは最後の 1 つだけを動かす。
func TestLatest(t *testing.T) {
	r := quiet(t, 0, time.Hour)
	var x Latest
	gate := make(chan struct{})
	var ran []int
	sawStale := false
	load := func(i int) {
		x.Go(r, func(_ context.Context, stale func() bool) func() {
			<-gate
			s := stale()
			return func() { ran = append(ran, i); sawStale = sawStale || i == 0 && s }
		})
	}
	for i := 0; i < 50; i++ {
		load(i)
	}
	close(gate)
	pump(t, r, "last", func() bool { return slices.Contains(ran, 49) })
	if !slices.Equal(ran, []int{0, 49}) || !sawStale {
		t.Errorf("ran %v stale %v", ran, sawStale)
	}
}

// 応答しない読み込みは、猶予が過ぎたら取り消して次を始める。
func TestLatestStuck(t *testing.T) {
	r := quiet(t, 0, 20*time.Millisecond)
	var x Latest
	x.Go(r, func(ctx context.Context, _ func() bool) func() { <-ctx.Done(); return nil })
	done := false
	x.Go(r, func(context.Context, func() bool) func() { return func() { done = true } })
	pump(t, r, "next", func() bool { return done })
}
