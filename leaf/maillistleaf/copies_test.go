package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// ESC x mail-mark-copies：まだ読み込んでいない行にも印を付け、d と z で捨てて戻せる。
func TestMarkCopies(t *testing.T) {
	old := PageSize
	PageSize = 5
	t.Cleanup(func() { PageSize = old })
	e, inbox, arch := setup(t)
	trash := e.Core.AddMailbox("home", "Trash", mailcore.UseTrash)
	sent := e.Core.AddMailbox("home", "Sent", mailcore.UseSent)
	add := func(box mailcore.MailboxID, id string, day int, flags ...mailcore.Flag) mailcore.MessageID {
		m := mail("写し "+id, "店", day, flags...)
		m.Summary.Envelope.MessageIDHeader = "<" + id + "@example.jp>"
		m.Raw = "Subject: x\n\n" + id
		return e.Core.AddMail(box, m)
	}
	add(trash, "a", 1)
	add(arch, "b", 1, mailcore.FlagSeen)
	add(sent, "c", 1)
	a, b := add(inbox, "a", 2), add(inbox, "b", 2) // 新しい順の一覧では後のページ
	add(inbox, "c", 2)
	for _, id := range []string{"n1", "n2", "n3", "n4"} {
		add(inbox, id, 15)
	}
	e.Prompt.Yes = true
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) > 0 && !l.loading })
	run := func(f func(), echo string) {
		t.Helper()
		f()
		e.Until(l, echo, func() bool { return strings.Contains(e.LastEcho(), echo) })
	}
	l.filter = "n1"
	run(l.MarkCopies, "2 通に印を付けました。元の場所: Archive/2026 1, Trash 1")
	if len(l.marked) != 2 || !l.marked[a] || !l.marked[b] || l.filter != "" || !l.marked[l.Current()] {
		t.Errorf("marked %v filter %q current %s", l.marked, l.filter, l.Current())
	}
	if len(e.Core.Mails[inbox]) != 10 {
		t.Fatal("moved something")
	}
	run(func() { l.DispatchKey(leaftest.Key("d")) }, "2 通を削除しました")
	if len(e.Core.Mails[inbox]) != 8 || len(e.Core.Mails[trash]) != 3 || len(e.Core.Mails[arch]) != 1 {
		t.Error("wrong messages deleted")
	}
	run(l.MarkCopies, "写しのあるメールはありません")
	run(func() { l.DispatchKey(leaftest.Key("z")) }, "元に戻しました")
	if len(e.Core.Mails[inbox]) != 10 {
		t.Error("not restored")
	}
	l.ShowMailbox(trash)
	e.Until(l, "trash", func() bool { return len(l.items) == 1 && !l.loading })
	run(l.MarkCopies, "送信済みでは写しを探しません")
}
