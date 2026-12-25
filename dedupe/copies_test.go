package dedupe

import (
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

func TestCopies(t *testing.T) {
	e := setup(t)
	work, err := e.c.CreateMailbox(e.ctx, "home", "", "Work")
	if err != nil {
		t.Fatal(err)
	}
	const r1, r2 = "Received: from a\r\n", "Received: from b\r\n"
	m := func(top, id string) string { return eml(top, id, "hi") }
	// 先に届いて、捨てた・整理したもの
	e.add(e.trash, m(r1, "back@x"))
	e.add(e.trash, m(r1, "both@x"))
	e.add(work, m(r1, "both@x"), mailcore.FlagSeen)
	e.add(e.trash, m(r1, "route@x"))
	e.add(e.trash, m(r1, "read@x"))
	e.add(e.trash, eml(r1, "body@x", "other"))
	e.add(e.trash, m(r1, "expunged@x"), mailcore.FlagDeleted)
	e.add(e.trash, m(r1, "")) // Message-ID 無し
	// 受信箱
	back := e.add(e.inbox, m(r1, "back@x"))
	both := e.add(e.inbox, m(r1, "both@x"))
	route := e.add(e.inbox, m(r2, "route@x"))
	e.add(e.inbox, m(r1, "read@x"), mailcore.FlagSeen)
	e.add(e.inbox, m(r1, "body@x"))
	e.add(e.inbox, m(r1, "expunged@x"))
	e.add(e.inbox, m(r2, ""))
	e.add(e.inbox, m(r1, "later@x"))
	e.add(e.inbox, m(r1, "new@x"))
	e.add(e.trash, m(r1, "later@x")) // 後から入った写し

	listing := func(id mailcore.MailboxID) Listing {
		mb, err := e.c.Mailbox(e.ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return Listing{mb, e.list(id)}
	}
	here := listing(e.inbox)
	got, err := Copies(e.ctx, e.c, here, []Listing{listing(e.trash), here, listing(work)})
	if err != nil {
		t.Fatal(err)
	}
	want := []Copy{{Message: mailcore.Summary{ID: back}, In: mailcore.Mailbox{ID: e.trash}},
		{Message: mailcore.Summary{ID: both}, In: mailcore.Mailbox{ID: work}},
		{Message: mailcore.Summary{ID: route}, In: mailcore.Mailbox{ID: e.trash}}}
	if len(got) != len(want) {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	for i := range want {
		if got[i].Message.ID != want[i].Message.ID || got[i].In.ID != want[i].In.ID {
			t.Errorf("%d: %s in %s", i, got[i].Message.ID, got[i].In.ID)
		}
	}
}
