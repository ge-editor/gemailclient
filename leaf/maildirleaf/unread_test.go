package maildirleaf

import (
	"context"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 閉じた階層には下の未読の合計を括弧で出し、u で未読があるものだけにする（親は残る）。
func TestUnreadBadgeAndFilter(t *testing.T) {
	e, _ := setup(t)
	c := e.Core
	work := c.AddMailbox("home", "仕事/顧客", "")
	for i := 0; i < 3; i++ {
		c.AddMail(work, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "w"}}})
	}
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "mailboxes", func() bool { return strings.Contains(e.Text(), "顧客") })
	row := func(name string) string {
		for _, r := range strings.Split(e.Text(), "\n") {
			if strings.Contains(r, name) {
				return r
			}
		}
		return ""
	}
	if r := row("顧客"); !strings.HasSuffix(strings.TrimRight(r, " "), "3") {
		t.Errorf("unread of 顧客: %q", r)
	}
	if r := row("仕事"); strings.Contains(r, "(") {
		t.Errorf("open parent has a total: %q", r)
	}
	// 仕事 をたたむ：下の合計（3）を括弧で
	for i, r := range l.rows {
		if r.label == "仕事" {
			l.cur.Sel = i
		}
	}
	l.DispatchKey(leaftest.Key("Left"))
	l.Draw(context.Background())
	if r := row("仕事"); !strings.Contains(r, "(3)") {
		t.Errorf("collapsed parent: %q\n%s", r, e.Text())
	}
	// アカウントをたたむと全体（INBOX 1 + 顧客 3）
	l.DispatchKey(leaftest.Key("Home"))
	l.DispatchKey(leaftest.Key("Left"))
	l.Draw(context.Background())
	if r := row("自宅"); !strings.Contains(r, "(4)") {
		t.Errorf("collapsed account: %q", r)
	}
	l.DispatchKey(leaftest.Key("Right"))
	l.Draw(context.Background())
	// u：未読があるものだけ（Trash と 2026年 は消え、仕事 は子に未読があるので残る）
	l.DispatchKey(leaftest.Key("u"))
	l.Draw(context.Background())
	text := e.Text()
	for _, gone := range []string{"Trash", "2026年"} {
		if strings.Contains(text, gone) {
			t.Errorf("%s still shown:\n%s", gone, text)
		}
	}
	for _, want := range []string{"INBOX", "仕事", "未読ありのみ"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing:\n%s", want, text)
		}
	}
	// 作業領域に残り、戻せる
	b, _ := l.MarshalWorkspaceData()
	if !strings.Contains(string(b), `"unreadOnly":true`) {
		t.Errorf("workspace %s", b)
	}
	l.DispatchKey(leaftest.Key("u"))
	l.Draw(context.Background())
	if !strings.Contains(e.Text(), "Trash") {
		t.Errorf("u again:\n%s", e.Text())
	}
}

// 未読ありのみでも、メールのある下書きは出す（下書きは既読として保存される）。空の下書きは隠す。
func TestUnreadOnlyKeepsDrafts(t *testing.T) {
	e, _ := setup(t)
	drafts := e.Core.AddMailbox("home", "Drafts", mailcore.UseDrafts)
	l := newLeaf(t, e)
	l.Resume()
	shown := func() bool {
		for _, r := range l.rows {
			if r.box != nil && r.box.ID == drafts {
				return true
			}
		}
		return false
	}
	e.Until(l, "mailboxes", func() bool { return shown() && !l.loading })
	l.DispatchKey(leaftest.Key("u"))
	e.Until(l, "empty drafts hidden", func() bool { return !shown() })
	e.Core.AddMail(drafts, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "書きかけ"},
		Flags: []mailcore.Flag{mailcore.FlagDraft, mailcore.FlagSeen}}})
	l.Reload()
	e.Until(l, "drafts shown", shown)
}
