package core

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// slowList は、hold した次の LIST の結果を、release するまで返さない Backend。
type slowList struct {
	mailcore.Backend
	mu   sync.Mutex
	got  chan struct{} // 結果を取ったら閉じる
	wait chan struct{}
}

func (b *slowList) hold() (got <-chan struct{}, release func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.got, b.wait = make(chan struct{}), make(chan struct{})
	w := b.wait
	return b.got, func() { close(w) }
}

func (b *slowList) ListMailboxes(ctx context.Context, sub bool) ([]mailcore.BackendMailbox, error) {
	b.mu.Lock()
	got, wait := b.got, b.wait
	b.got, b.wait = nil, nil
	b.mu.Unlock()
	l, err := b.Backend.ListMailboxes(ctx, sub)
	if got != nil {
		close(got)
		<-wait
	}
	return l, err
}

// 先に始めた LIST の古い結果が後から届いても、新しい一覧と ID を上書きしない。
func TestLateListResult(t *testing.T) {
	for _, disable := range [][]string{nil, {"OBJECTID"}} {
		t.Run(fmt.Sprint("disable=", disable), func(t *testing.T) {
			e := &env{s: imaptest.StartProvider(t, nil), stateDir: t.TempDir()}
			e.disable = disable
			var b *slowList
			c := e.core(t, func(_ *Options, ac *AccountConfig) {
				b = &slowList{Backend: ac.Backend}
				ac.Backend = b
			})
			ctx := tctx(t)
			list := func() map[string]mailcore.MailboxID {
				t.Helper()
				l, err := c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
				if err != nil {
					t.Fatal(err)
				}
				out := map[string]mailcore.MailboxID{}
				for _, m := range l {
					out[m.Name()] = m.ID
				}
				return out
			}
			list()
			// late は、op の前に始めた LIST の結果を op の後に届ける
			late := func(op func()) {
				t.Helper()
				got, release := b.hold()
				done := make(chan error, 1)
				go func() {
					_, err := c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
					done <- err
				}()
				<-got
				op()
				release()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			known := func(name mailcore.MailboxName) mailcore.MailboxID {
				a, _ := c.account("home")
				id, _ := a.idOf(name)
				return id
			}
			var id mailcore.MailboxID
			late(func() {
				var err error
				if id, err = c.CreateMailbox(ctx, "home", "", "Ads"); err != nil {
					t.Fatal(err)
				}
			})
			if got := known("Ads"); got != id || id == "" {
				t.Errorf("created %q, listed %q", id, got)
			}
			late(func() {
				if err := c.RenameMailbox(ctx, id, "New"); err != nil {
					t.Fatal(err)
				}
			})
			if got := known("New"); got != id || known("Ads") != "" {
				t.Errorf("renamed %q, listed %q, old %q", id, got, known("Ads"))
			}
			if got := list(); got["New"] != id {
				t.Errorf("ID changed: %q → %q", id, got["New"])
			}
			late(func() {
				if err := c.DeleteMailbox(ctx, id); err != nil {
					t.Fatal(err)
				}
			})
			if got := known("New"); got != "" {
				t.Errorf("deleted, still listed: %q", got)
			}
		})
	}
}

// 一覧の取得とメールボックスの作成が重なっても、ID の無いメールボックスを返さず、作ったものを見失わない。
func TestListWhileCreating(t *testing.T) {
	e := &env{s: imaptest.StartProvider(t, nil), stateDir: t.TempDir()}
	c := e.core(t, nil)
	ctx := tctx(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				l, err := c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
				if err != nil {
					t.Error(err)
					return
				}
				for _, m := range l {
					if m.ID == "" {
						t.Errorf("%v has no ID", m.Path)
						return
					}
				}
			}
		}()
	}
	for i := range 40 {
		if _, err := c.CreateMailbox(ctx, "home", "", fmt.Sprintf("box%d", i)); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	wg.Wait()
}
