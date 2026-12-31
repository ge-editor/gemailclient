package compose

import (
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 下書きの保存・置き換え・破棄（送信の後も同じく \Deleted と EXPUNGE で消す）のたびに、下書きの総数が届く。
func TestDraftStatusEvents(t *testing.T) {
	c := newCore(t, imaptest.StartProvider(t, nil))
	cx := ctx(t)
	cp := New(Options{Core: c, TempDir: t.TempDir()})
	d, err := cp.NewDraft(cx, "home")
	if err != nil {
		t.Fatal(err)
	}
	events, cancel := c.Subscribe(mailcore.EventFilter{})
	defer cancel()
	// 操作が終わった時点までに届いた、最後の件数
	want := func(what string, n int) {
		t.Helper()
		last := -1
		for {
			select {
			case ev := <-events:
				if ev.Kind == mailcore.EventMailboxStatus && ev.Status != nil {
					last = ev.Status.Messages
				}
				continue
			case <-time.After(200 * time.Millisecond):
			}
			break
		}
		if last != n {
			t.Errorf("%s: last count %d, want %d", what, last, n)
		}
	}
	d1, err := cp.Save(cx, d, "")
	if err != nil {
		t.Fatal(err)
	}
	want("save", 1)
	d2, err := cp.Save(cx, d, d1)
	if err != nil {
		t.Fatal(err)
	}
	want("replace", 1)
	if err := cp.Discard(cx, d2); err != nil {
		t.Fatal(err)
	}
	want("discard", 0)
}
