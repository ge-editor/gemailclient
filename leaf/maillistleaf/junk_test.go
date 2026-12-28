package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
)

// J：受信箱では迷惑メールに指定して移す（1 通は確かめない、印のあるものは確かめる）。迷惑メールの中では
// 解除して受信箱に戻す。
func TestToggleJunk(t *testing.T) {
	e, inbox, _ := setup(t)
	jbox := e.Core.AddMailbox("home", "Spam", mailcore.UseJunk)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "one", func() bool {
		return len(l.items) == 2 && strings.Contains(e.LastEcho(), "1 通を迷惑メールに指定しました")
	})
	if len(e.Prompt.Asked) != 0 {
		t.Errorf("asked %v", e.Prompt.Asked)
	}

	// 印の 2 通：n なら動かさず、印も残る
	l.DispatchKey(leaftest.Key(" "))
	l.DispatchKey(leaftest.Key(" "))
	e.Prompt.Yes = false
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "asked", func() bool { return len(e.Prompt.Asked) == 1 })
	if len(l.items) != 2 || len(l.marked) != 2 {
		t.Fatalf("after n: %d items, %d marked", len(l.items), len(l.marked))
	}
	e.Prompt.Yes = true
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "both", func() bool { return len(l.items) == 0 && len(l.marked) == 0 })

	l.ShowMailbox(jbox)
	e.Until(l, "junk", func() bool { return len(l.items) == 3 })
	for _, it := range l.items {
		if !it.Has(mailcore.KeywordJunk) {
			t.Errorf("no $Junk: %v", it.Flags)
		}
	}
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "back", func() bool { return len(l.items) == 2 && strings.Contains(e.LastEcho(), "指定を解除しました") })
	l.ShowMailbox(inbox)
	e.Until(l, "inbox", func() bool { return len(l.items) == 1 })
	if it := l.items[0]; !it.Has(mailcore.KeywordNotJunk) || it.Has(mailcore.KeywordJunk) {
		t.Errorf("flags %v", it.Flags)
	}
}

// R：今のメールボックスに振り分けの規則を当てる（mail-apply-rules と同じ）。
func TestRulesKey(t *testing.T) {
	e, inbox, _ := setup(t)
	r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"見積\"]\n[rule.then]\nmove = \"見積\"\n")
	if err != nil {
		t.Fatal(err)
	}
	e.Env.Rules = func() (*rules.Rules, error) { return r, nil }
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	e.Prompt.Yes = true
	l.DispatchKey(leaftest.Key("R"))
	e.Until(l, "applied", func() bool { return len(l.items) == 2 })
}

// 迷惑メールの外で、フィルタの J の印が付いたメールの J は解除：印を外して正常と学び、動かさない。z で戻る。
// ? の印のメールは今までどおり迷惑メールに指定する。
func TestToggleJunkMarked(t *testing.T) {
	e, _, arch := setup(t)
	jbox := e.Core.AddMailbox("home", "Junk", mailcore.UseJunk)
	e.Env.Spam = spamtest.New(t, "", 0)
	for i, k := range []mailcore.Flag{mailcore.KeywordMaybeJunk, mailcore.KeywordAutoJunk} {
		m := mail("印", "鈴木", 14+i, k, mailcore.FlagSeen)
		m.Raw = spamtest.Ham(i)
		e.Core.AddMail(arch, m)
	}
	l := newLeaf(t, e)
	l.ShowMailbox(arch)
	e.Until(l, "list", func() bool { return len(l.items) == 2 && l.items[0].Has(mailcore.KeywordAutoJunk) })
	id := l.items[0].ID
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "unmarked", func() bool {
		return !l.items[0].Has(mailcore.KeywordAutoJunk) && strings.Contains(e.LastEcho(), "指定を解除しました。学習しました")
	})
	if it := l.items[0]; it.ID != id || len(l.items) != 2 || !it.Has(mailcore.KeywordNotJunk) || it.Has(mailcore.KeywordJunk) {
		t.Errorf("after J: %d items, %+v", len(l.items), it)
	}
	if s, h, err := e.Env.Spam.Learned(t.Context()); s != 0 || h != 1 || err != nil {
		t.Errorf("learned %d %d %v", s, h, err)
	}
	e.Prompt.Yes = true
	l.DispatchKey(leaftest.Key("z"))
	e.Until(l, "undone", func() bool {
		return l.items[0].Has(mailcore.KeywordAutoJunk) && !l.items[0].Has(mailcore.KeywordNotJunk)
	})
	e.Until(l, "unlearned", func() bool { _, h, _ := e.Env.Spam.Learned(t.Context()); return h == 0 })

	l.DispatchKey(leaftest.Key("Down"))
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "junked", func() bool { return len(l.items) == 1 })
	if p, err := e.Core.List(t.Context(), jbox, mailcore.ListQuery{}); err != nil || len(p.Items) != 1 {
		t.Errorf("junk %+v %v", p.Items, err)
	}
}
