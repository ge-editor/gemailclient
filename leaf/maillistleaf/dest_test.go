package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

// choose は行き先のポップアップが出るのを待ち、filter と打って label の行を選ぶ。
func choose(t *testing.T, e *leaftest.Env, l *Leaf, filter, label string) {
	t.Helper()
	n := len(e.Picker.Requests)
	e.Until(l, "picker", func() bool { return len(e.Picker.Requests) > n })
	if err := e.Picker.Choose(filter, label); err != nil {
		t.Fatal(err)
	}
}

// 行き先のポップアップ：メールボックスの窓と同じ階層の見た目、未読数、絞り込み、今のメールボックスは選べない。
func TestDestPopup(t *testing.T) {
	e, inbox, arch := setup(t)
	e.Core.AddMailbox("home", "Sent", mailcore.UseSent)
	e.Core.AddMailbox("home", "仕事/顧客/山田商事", "")
	e.Core.AddMail(arch, mail("古いメール", "鈴木", 1))
	e.Core.AddAccount("work", "会社", "taro@company.example")
	e.Core.AddMailbox("work", "INBOX", mailcore.UseInbox)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	l.DispatchKey(leaftest.Key(" "))
	l.DispatchKey(leaftest.Key(" "))
	l.DispatchKey(leaftest.Key("m"))
	e.Until(l, "picker", func() bool { return e.Picker.Last() != nil })
	r := e.Picker.Last()
	if r.Prompt != "2 通の移動先（文字で絞り込み）: " {
		t.Errorf("prompt %q", r.Prompt)
	}
	got := strings.Join(e.Picker.Labels(""), "\n")
	want := strings.Join([]string{
		"▾ 自宅",
		"    INBOX（今のメールボックス）  1",
		"    Sent",
		"  ▾ Archive",
		"      2026                       1",
		"  ▾ 仕事",
		"    ▾ 顧客",
		"        山田商事",
	}, "\n")
	if got != want {
		t.Errorf("rows:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "会社") {
		t.Error("another account is listed")
	}
	// 絞り込み（日本語・大文字小文字を区別しない）：パスで並べる
	if got := e.Picker.Labels("顧客"); strings.Join(got, "|") != "▾ 自宅|    仕事/顧客/山田商事" {
		t.Errorf("filtered %q", got)
	}
	if got := e.Picker.Labels("inbox"); len(got) != 2 || !strings.Contains(got[1], "INBOX/") && !strings.Contains(got[1], "INBOX（今") {
		t.Errorf("inbox %q", got)
	}
	// 選べない行：今のメールボックス・アカウント・中間の階層
	for _, label := range []string{"INBOX", "自宅", "顧客"} {
		if err := e.Picker.Choose("", label); err == nil {
			t.Errorf("%s was chosen", label)
		}
	}
	items := r.Items("")
	if i := ui.FirstEnabled(items, 0); !strings.Contains(items[i].Label, "Sent") {
		t.Errorf("first enabled %q", items[i].Label)
	}
	// 決める：印の 2 通を移動
	if err := e.Picker.Choose("山田", "山田商事"); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "moved", func() bool { return len(l.items) == 1 })
	if !strings.Contains(e.LastEcho(), "2 通を 仕事/顧客/山田商事 に移動しました") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// 取り消し（Done を呼ばない）なら何もしない
	n := len(e.Core.Calls())
	l.DispatchKey(leaftest.Key("c"))
	e.Until(l, "copy picker", func() bool { return len(e.Picker.Requests) == 2 })
	if e.Picker.Last().Prompt != "1 通のコピー先（文字で絞り込み）: " {
		t.Errorf("copy prompt %q", e.Picker.Last().Prompt)
	}
	for _, c := range e.Core.Calls()[n:] {
		if strings.HasPrefix(c, "Move") || strings.HasPrefix(c, "Copy") {
			t.Errorf("changed without choosing: %s", c)
		}
	}
}
