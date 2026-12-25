package core

import (
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 同じメールの既読・未読を続けて 2 回切り替えると、2 回目の未読数も EventMailboxStatus で届く
// （一覧の窓で u u と押したときにメールボックスの窓の数字が戻らなかった）。
func TestToggleSeenTwiceStatus(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, func(o *Options, ac *AccountConfig) { o.NoWatch = false })
		ctx := tctx(t)
		events, cancel := c.Subscribe(mailcore.EventFilter{Accounts: []mailcore.AccountID{"home"}})
		defer cancel()
		in := inbox(t, c)
		id := appendTo(t, c, in, plainMail("toggle", "Thu, 17 Dec 2026 12:00:00 +0000"))
		waitEvent(t, events, "unseen 1", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == in && ev.Status != nil && ev.Status.Unseen == 1
		})
		for round := 0; round < 3; round++ {
			if err := c.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagSeen}}); err != nil {
				t.Fatal(err)
			}
			waitEvent(t, events, "unseen 0", func(ev mailcore.Event) bool {
				return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == in && ev.Status != nil && ev.Status.Unseen == 0
			})
			if err := c.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Remove: []mailcore.Flag{mailcore.FlagSeen}}); err != nil {
				t.Fatal(err)
			}
			waitEvent(t, events, "unseen 1 again", func(ev mailcore.Event) bool {
				return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == in && ev.Status != nil && ev.Status.Unseen == 1
			})
		}
	})
}
