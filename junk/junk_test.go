package junk

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/core"
)

// 本物の IMAP Provider につないで、指定（無ければ Junk を作って移す）と解除（受信箱に戻す）。
func TestMark(t *testing.T) {
	srv := imaptest.StartProvider(t, nil)
	quiet := log.New(io.Discard, "", 0)
	b, err := imapclient.New(imapclient.Config{Server: srv.Addr, Security: imapclient.SecurityNone, Username: srv.User,
		Password: func(context.Context) (string, error) { return srv.Password, nil }, Timeout: 5 * time.Second, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.New(core.Options{StateDir: t.TempDir(), NoWatch: true, Logger: quiet,
		Accounts: []core.AccountConfig{{ID: "home", Backend: b}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	inbox, err := c.SpecialMailbox(ctx, "home", mailcore.UseInbox)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"a", "b"} {
		if _, err := c.Append(ctx, inbox, strings.NewReader("From: x@home.arpa\r\nSubject: "+s+"\r\n\r\nbody\r\n"), mailcore.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(box mailcore.MailboxID) []mailcore.Summary {
		t.Helper()
		p, err := c.List(ctx, box, mailcore.ListQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return p.Items
	}

	if _, err := c.SpecialMailbox(ctx, "home", mailcore.UseJunk); mailcore.KindOf(err) != mailcore.KindNotFound {
		t.Fatalf("junk mailbox before: %v", err)
	}
	res, err := Mark(ctx, c, list(inbox)[:1], true, nil)
	if err != nil || res.Moved != 1 {
		t.Fatalf("mark %+v %v", res, err)
	}
	jbox, err := c.SpecialMailbox(ctx, "home", mailcore.UseJunk)
	if err != nil || jbox != res.To {
		t.Fatalf("junk mailbox %q %v, moved to %q", jbox, err, res.To)
	}
	if mb, _ := c.Mailbox(ctx, jbox); !mb.Subscribed || mb.Name() != MailboxName {
		t.Errorf("junk mailbox %+v", mb)
	}
	in := list(jbox)
	if len(in) != 1 || !in[0].Has(mailcore.KeywordJunk) || len(list(inbox)) != 1 {
		t.Fatalf("junk %+v", in)
	}
	// もう中にあるものを指定しても動かさない
	if res, err := Mark(ctx, c, in, true, nil); err != nil || res.Moved != 0 {
		t.Errorf("again %+v %v", res, err)
	}
	// 見張っていないメールボックスの件数も届く（メールボックスの窓の未読数）
	events, stop := c.Subscribe(mailcore.EventFilter{Mailboxes: []mailcore.MailboxID{jbox}})
	defer stop()
	// 解除：受信箱に戻り、キーワードが入れ替わる
	if res, err := Mark(ctx, c, in, false, nil); err != nil || res.Moved != 1 || res.To != inbox {
		t.Fatalf("unmark %+v %v", res, err)
	}
	for got := false; !got; {
		select {
		case ev := <-events:
			if ev.Kind == mailcore.EventMailboxStatus {
				got = true
				if ev.Status == nil || ev.Status.Messages != 0 {
					t.Errorf("status %+v", ev.Status)
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no status of the junk mailbox")
		}
	}
	n := 0
	for _, m := range list(inbox) {
		if m.Has(mailcore.KeywordJunk) {
			t.Errorf("still $Junk: %v", m.Flags)
		}
		if m.Has(mailcore.KeywordNotJunk) {
			n++
		}
	}
	if n != 1 || len(list(inbox)) != 2 || len(list(jbox)) != 0 {
		t.Errorf("after unmark: %d with $NotJunk, inbox %d, junk %d", n, len(list(inbox)), len(list(jbox)))
	}
	// 迷惑メールの外にあるものの解除はキーワードだけ
	if res, err := Mark(ctx, c, list(inbox), false, nil); err != nil || res.Moved != 0 || res.To != "" {
		t.Errorf("unmark in INBOX %+v %v", res, err)
	}
}

// 指定と解除をフィルタに学ばせ、フィルタの印を外す。もう学んだものは数えない。
func TestMarkLearns(t *testing.T) {
	srv := imaptest.StartProvider(t, nil)
	quiet := log.New(io.Discard, "", 0)
	b, err := imapclient.New(imapclient.Config{Server: srv.Addr, Security: imapclient.SecurityNone, Username: srv.User,
		Password: func(context.Context) (string, error) { return srv.Password, nil }, Timeout: 5 * time.Second, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.New(core.Options{StateDir: t.TempDir(), NoWatch: true, Logger: quiet,
		Accounts: []core.AccountConfig{{ID: "home", Backend: b}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ctx := t.Context()
	inbox, err := c.SpecialMailbox(ctx, "home", mailcore.UseInbox)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Append(ctx, inbox, strings.NewReader(spamtest.Spam(1)),
		mailcore.AppendOptions{Flags: []mailcore.Flag{mailcore.KeywordMaybeJunk}}); err != nil {
		t.Fatal(err)
	}
	f := spamtest.New(t, "", 0)
	box := inbox
	for i, want := range []struct {
		isSpam    bool
		spam, ham int
	}{{true, 1, 0}, {false, 0, 1}} {
		p, err := c.List(ctx, box, mailcore.ListQuery{})
		if err != nil || len(p.Items) != 1 {
			t.Fatalf("%d: %+v %v", i, p, err)
		}
		res, err := Mark(ctx, c, p.Items, want.isSpam, f)
		if err != nil || res.Learned != 1 || res.LearnErr != nil || res.Moved != 1 {
			t.Fatalf("%d: %+v %v", i, res, err)
		}
		if s, h, err := f.Learned(ctx); s != want.spam || h != want.ham || err != nil {
			t.Errorf("%d: learned %d %d %v", i, s, h, err)
		}
		box = res.To
	}
	p, err := c.List(ctx, inbox, mailcore.ListQuery{})
	if err != nil || len(p.Items) != 1 || p.Items[0].Has(mailcore.KeywordMaybeJunk) || !p.Items[0].Has(mailcore.KeywordNotJunk) {
		t.Errorf("after: %+v %v", p, err)
	}
	if res, err := Mark(ctx, c, p.Items, false, f); err != nil || res.Learned != 0 {
		t.Errorf("again: %+v %v", res, err)
	}
}
