package core

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 別の親の下・最上位へ子ごと移しても、ID・メール・購読は変わらない。
func TestMoveMailbox(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		mk := func(parent mailcore.MailboxID, name string) mailcore.MailboxID {
			t.Helper()
			id, err := c.CreateMailbox(ctx, "home", parent, name)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		path := func(id mailcore.MailboxID) string {
			t.Helper()
			m, err := c.Mailbox(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			return strings.Join(m.Path, "/")
		}
		work := mk("", "仕事")
		client := mk(work, "顧客")
		year := mk(client, "2026年")
		old := mk("", "保管")
		similar := mk(work, "顧客2") // 名前の頭が同じだけの隣は動かない
		if err := c.SetSubscribed(ctx, year, true); err != nil {
			t.Fatal(err)
		}
		msg := appendTo(t, c, year, plainMail("in child", "Thu, 17 Dec 2026 10:00:00 +0000"))

		check := func(wantClient string) {
			t.Helper()
			if p := path(client); p != wantClient {
				t.Errorf("moved to %q, want %q", p, wantClient)
			}
			if p := path(year); p != wantClient+"/2026年" {
				t.Errorf("child %q", p)
			}
			if p := path(similar); p != "仕事/顧客2" {
				t.Errorf("neighbour %q", p)
			}
			if m, _ := c.Mailbox(ctx, year); !m.Subscribed {
				t.Error("subscription lost")
			}
			if s, err := c.Summaries(ctx, []mailcore.MessageID{msg}); err != nil || len(s) != 1 || s[0].Envelope.Subject != "in child" {
				t.Errorf("message %+v %v", s, err)
			}
		}
		if err := c.MoveMailbox(ctx, client, old); err != nil {
			t.Fatal(err)
		}
		check("保管/顧客")
		if err := c.MoveMailbox(ctx, client, old); err != nil {
			t.Errorf("move to the same place: %v", err)
		}
		if err := c.MoveMailbox(ctx, client, ""); err != nil {
			t.Fatal(err)
		}
		check("顧客")

		kindIs(t, c.MoveMailbox(ctx, client, client), mailcore.KindInvalid)
		kindIs(t, c.MoveMailbox(ctx, client, year), mailcore.KindInvalid)
		kindIs(t, c.MoveMailbox(ctx, inbox(t, c), old), mailcore.KindInvalid)
		kindIs(t, c.MoveMailbox(ctx, client, "other:x1"), mailcore.KindInvalid)
		mk(old, "顧客")
		kindIs(t, c.MoveMailbox(ctx, client, old), mailcore.KindExists)
		check("顧客")
	})
}
