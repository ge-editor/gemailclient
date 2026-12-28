package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
)

// z：m・d・J・R をどれも元に戻す。続けて押せば前の操作へさかのぼり、無くなれば知らせる。
func TestUndoKey(t *testing.T) {
	e, inbox, arch := setup(t)
	jbox := e.Core.AddMailbox("home", "Junk", mailcore.UseJunk)
	trash := e.Core.AddMailbox("home", "Trash", mailcore.UseTrash)
	e.Env.Spam = spamtest.New(t, "", 0)
	r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"見積\"]\n[rule.then]\nmove = \"見積\"\nflagged = true\n")
	if err != nil {
		t.Fatal(err)
	}
	e.Env.Rules = func() (*rules.Rules, error) { return r, nil }
	e.Prompt.Yes = true
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	count := func(n int) {
		t.Helper()
		e.Until(l, "list", func() bool { return len(l.items) == n && !l.loading })
	}
	press := func(k, echo string) {
		t.Helper()
		l.DispatchKey(leaftest.Key(k))
		e.Until(l, k, func() bool { return strings.Contains(e.LastEcho(), echo) })
	}
	count(3)
	press("z", "元に戻す移動はありません")

	press("R", "振り分けました")
	count(2)
	press("J", "学習しました") // 下書きのメモ
	count(1)
	if len(e.Core.Mails[jbox]) != 1 {
		t.Fatal("not in Junk")
	}
	l.DispatchKey(leaftest.Key("m"))
	choose(t, e, l, "", "2026")
	count(0)

	press("z", "元に戻しました（移動）: 1 通を INBOX へ")
	count(1)
	press("d", "削除しました")
	count(0)
	press("z", "元に戻しました（削除）: 1 通を INBOX へ")
	count(1)
	press("z", "元に戻しました（迷惑メールの指定）: 1 通を INBOX へ。学習も取り消しました")
	count(2)
	press("z", "元に戻しました（振り分け）: 1 通を INBOX へ")
	count(3)
	for _, box := range []mailcore.MailboxID{arch, jbox, trash} {
		if n := len(e.Core.Mails[box]); n != 0 {
			t.Errorf("%s has %d", box, n)
		}
	}
	for _, it := range l.items {
		if it.Has(mailcore.KeywordJunk) || it.Has(mailcore.FlagFlagged) {
			t.Errorf("%s: %v", it.Envelope.Subject, it.Flags)
		}
	}
	if s, h, _ := e.Env.Spam.Learned(t.Context()); s != 0 || h != 0 {
		t.Errorf("learned %d %d", s, h)
	}
	press("z", "元に戻す移動はありません")
}

// 迷惑メールの解除も、受信箱から迷惑メールに戻る。
func TestUndoNotJunk(t *testing.T) {
	e, inbox, _ := setup(t)
	jbox := e.Core.AddMailbox("home", "Junk", mailcore.UseJunk)
	e.Core.AddMail(jbox, mail("広告", "x", 14, mailcore.KeywordJunk))
	l := newLeaf(t, e)
	l.ShowMailbox(jbox)
	e.Until(l, "list", func() bool { return len(l.items) == 1 })
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "off", func() bool { return len(l.items) == 0 && strings.Contains(e.LastEcho(), "解除しました") })
	l.DispatchKey(leaftest.Key("z"))
	e.Until(l, "undone", func() bool { return len(l.items) == 1 })
	if it := l.items[0]; !it.Has(mailcore.KeywordJunk) || it.Has(mailcore.KeywordNotJunk) || len(e.Core.Mails[inbox]) != 3 {
		t.Errorf("flags %v inbox %d", it.Flags, len(e.Core.Mails[inbox]))
	}
}
