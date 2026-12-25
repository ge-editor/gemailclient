package core

import (
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 見張っていないメールボックス（既定では INBOX 以外）でも、件数の変わる操作のあとは
// EventMailboxStatus で件数が届く（一覧の窓で u を押してもメールボックスの窓の未読数が変わらなかった）。
func TestStatusOfUnwatchedMailbox(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil) // NoWatch：見張りからは何も届かない
		ctx := tctx(t)
		box, err := c.CreateMailbox(ctx, "home", "", "work")
		if err != nil {
			t.Fatal(err)
		}
		events, cancel := c.Subscribe(mailcore.EventFilter{})
		defer cancel()
		want := func(what string, messages, unseen int) {
			t.Helper()
			waitEvent(t, events, what, func(ev mailcore.Event) bool {
				return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == box && ev.Status != nil &&
					int(ev.Status.Messages) == messages && int(ev.Status.Unseen) == unseen
			})
		}
		seen := []mailcore.Flag{mailcore.FlagSeen}
		a := appendTo(t, c, box, plainMail("a", "Thu, 17 Dec 2026 12:00:00 +0000"))
		want("append", 1, 1)
		b := appendTo(t, c, box, plainMail("b", "Thu, 17 Dec 2026 12:00:00 +0000"))
		want("append 2", 2, 2)
		set := func(ch mailcore.FlagChange, ids ...mailcore.MessageID) {
			t.Helper()
			if err := c.SetFlags(ctx, ids, ch); err != nil {
				t.Fatal(err)
			}
		}
		set(mailcore.FlagChange{Add: seen}, a)
		want("one read", 2, 1)
		set(mailcore.FlagChange{Remove: seen}, a)
		want("one unread", 2, 2)
		set(mailcore.FlagChange{Add: seen}, a, b)
		want("both read", 2, 0)
		set(mailcore.FlagChange{Remove: seen}, a, b)
		want("both unread", 2, 2)
		set(mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}}, a)
		if err := c.Expunge(ctx, box, []mailcore.MessageID{a}); err != nil {
			t.Fatal(err)
		}
		want("expunge", 1, 1)
	})
}

// ゴミ箱の中のメールを消したときも件数が届く。
func TestStatusAfterDeleteInTrash(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		id := appendTo(t, c, inbox(t, c), plainMail("a", "Thu, 17 Dec 2026 12:00:00 +0000"))
		pl, err := c.Delete(ctx, []mailcore.MessageID{id})
		if err != nil || pl[0].ID == "" {
			t.Fatalf("%+v %v", pl, err)
		}
		events, cancel := c.Subscribe(mailcore.EventFilter{})
		defer cancel()
		if _, err := c.Delete(ctx, []mailcore.MessageID{pl[0].ID}); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, events, "trash empty", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == pl[0].Mailbox && ev.Status != nil &&
				ev.Status.Messages == 0 && ev.Status.Unseen == 0
		})
	})
}
