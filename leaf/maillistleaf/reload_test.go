package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Core を作り直したら、同じメールボックスを新しい Core で読み直し、その変更通知を受ける。
func TestReloadResubscribes(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })

	c2 := fakecore.New()
	c2.AddAccount("home", "自宅", "me@home.arpa")
	box2 := c2.AddMailbox("home", "INBOX", mailcore.UseInbox)
	if box2 != inbox {
		t.Fatalf("mailbox id %q != %q", box2, inbox)
	}
	c2.AddMail(box2, mail("新しい Core のメール", "鈴木", 14))
	if err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) {
		n := *old
		n.Core = c2
		return &n, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "new core", func() bool {
		return strings.Contains(e.Text(), "新しい Core のメール") && !strings.Contains(e.Text(), "見積書")
	})
	c2.AddMail(box2, mail("通知で来たメール", "高橋", 15))
	c2.Emit(mailcore.Event{Kind: mailcore.EventMessagesAdded, Mailbox: box2})
	e.Until(l, "event", func() bool { return strings.Contains(e.Text(), "通知で来たメール") })
}
