package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// ESC x mail-dedupe・mail-dedupe-account：件数を見せて確かめ、y で削除し、z で戻す。
func TestDedupe(t *testing.T) {
	e, inbox, arch := setup(t)
	trash := e.Core.AddMailbox("home", "Trash", mailcore.UseTrash)
	add := func(box mailcore.MailboxID, id, received string, flags ...mailcore.Flag) mailcore.MessageID {
		m := mail("写し "+id, "店", 14, flags...)
		m.Summary.Envelope.MessageIDHeader = "<" + id + "@example.jp>"
		m.Raw = "Received: " + received + "\nSubject: x\n\n" + id
		return e.Core.AddMail(box, m)
	}
	keep := add(inbox, "a", "1")
	add(inbox, "a", "2", mailcore.FlagSeen)
	add(arch, "a", "1") // 別のメールボックスの写し
	add(arch, "b", "1")
	add(arch, "b", "1")
	add(trash, "c", "1")
	add(trash, "c", "1")
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	count := func(n int) {
		t.Helper()
		e.Until(l, "list", func() bool { return len(l.items) == n && !l.loading })
	}
	asked := func(want ...string) {
		t.Helper()
		q := e.Prompt.Asked[len(e.Prompt.Asked)-1]
		for _, w := range want {
			if !strings.Contains(q, w) {
				t.Errorf("question %q has no %q", q, w)
			}
		}
	}
	run := func(f func(), echo string) {
		t.Helper()
		f()
		e.Until(l, echo, func() bool { return strings.Contains(e.LastEcho(), echo) })
	}
	count(5)

	// n なら何もしない
	l.Dedupe()
	e.Until(l, "asked", func() bool { return len(e.Prompt.Asked) == 1 })
	asked("5 通のうち重複 1 通", "受信経路だけが違う写し: 1 通")
	if len(e.Core.Mails[inbox]) != 5 {
		t.Fatal("deleted without yes")
	}

	e.Prompt.Yes = true
	run(l.Dedupe, "重複 1 通を削除しました（z で元に戻せます）")
	count(4)
	if m := e.Core.Mail(keep); m == nil || !m.Summary.Has(mailcore.FlagSeen) {
		t.Error("kept message lost or not marked read")
	}
	run(l.Dedupe, "4 通を調べました。重複はありません")
	run(func() { l.DispatchKey(leaftest.Key("z")) }, "元に戻しました")
	count(5)
	if e.Core.Mail(keep).Summary.Has(mailcore.FlagSeen) {
		t.Error("read state not undone")
	}

	// アカウント全体：メールボックスごとに調べ、ゴミ箱には触らない
	run(l.DedupeAccount, "重複 2 通を削除しました")
	asked("Archive/2026 1", "INBOX 1")
	if len(e.Core.Mails[inbox]) != 4 || len(e.Core.Mails[arch]) != 2 || len(e.Core.Mails[trash]) != 4 {
		t.Errorf("inbox %d arch %d trash %d", len(e.Core.Mails[inbox]), len(e.Core.Mails[arch]), len(e.Core.Mails[trash]))
	}

	// ゴミ箱：戻せないことを示して確かめる
	l.ShowMailbox(trash)
	count(4)
	run(l.Dedupe, "重複 1 通を消しました")
	asked("元に戻せません")
	count(3)

	// 検索結果では使わない
	l.search = "x"
	run(l.Dedupe, "検索結果では")
	l.search = ""
}
