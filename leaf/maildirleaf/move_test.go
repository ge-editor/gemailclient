package maildirleaf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

func selectLabel(t *testing.T, l *Leaf, label string) {
	t.Helper()
	for i, r := range l.rows {
		if r.label == label {
			l.cur.Sel = i
			return
		}
	}
	t.Fatalf("no row %q", label)
}

func TestMoveMailbox(t *testing.T) {
	e, _ := setup(t)
	e.Core.AddMailbox("home", "保管", "")
	e.Core.AddMailbox("home", "保管/古い", "")
	e.Core.AddMailbox("home", "保管/古い/2026年", "")
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "loaded", func() bool { return len(l.rows) == 8 })

	// アカウントの行・INBOX では何もしない
	l.cur.Sel = 0
	l.DispatchKey(leaftest.Key("m"))
	l.cur.Sel = 1
	l.DispatchKey(leaftest.Key("m"))
	if len(e.Picker.Requests) != 0 || !strings.Contains(e.LastEcho(), "INBOX は移動できません") {
		t.Fatalf("requests %d echo %q", len(e.Picker.Requests), e.LastEcho())
	}

	selectLabel(t, l, "仕事")
	l.DispatchKey(leaftest.Key("m"))
	want := strings.Join([]string{
		"▾ 自宅（今の場所）",
		"    INBOX           1",
		"    Trash",
		"  ▾ 仕事",
		"      2026年",
		"  ▾ 保管",
		"    ▾ 古い",
		"        2026年",
	}, "\n")
	if got := strings.Join(e.Picker.Labels(""), "\n"); got != want {
		t.Errorf("rows:\n%s\nwant:\n%s", got, want)
	}
	for label, why := range map[string]string{"自宅": "今ある場所", "▾ 仕事": "自分自身", "2026年": "自分自身"} {
		if err := e.Picker.Choose("", label); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", label, err)
		}
	}
	// 閉じている階層へ移すと、開いて移したものを選んだままにする
	l.collapsed["m:home:保管"] = true
	if err := e.Picker.Choose("古い", "保管/古い"); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "moved", func() bool {
		_, mb := l.Selected()
		return mb != nil && strings.Join(mb.Path, "/") == "保管/古い/仕事"
	})
	if !hasCall(e, "MoveMailbox home:仕事 home:保管/古い") || e.LastEcho() != "仕事 を 保管/古い の下に移動しました" {
		t.Errorf("calls %v echo %q", e.Core.Calls(), e.LastEcho())
	}

	// 子の 2026年 を 古い へ：同じ名前があるので選べない。最上位へは、絞り込んでいる間は選べない
	for i, r := range l.rows {
		if r.path == "保管\x00古い\x00仕事\x002026年" {
			l.cur.Sel = i
		}
	}
	l.DispatchKey(leaftest.Key("m"))
	if err := e.Picker.Choose("", "▾ 古い"); err == nil || !strings.Contains(err.Error(), "既にあります") {
		t.Errorf("same name: %v", err)
	}
	if err := e.Picker.Choose("保管", "自宅"); err == nil {
		t.Error("the top level was chosen while filtering")
	}
	path := filepath.Join(t.TempDir(), "rules.toml")
	src := `# 手書きのメモ
[[rule]]
account = ["home", "home2"] # 同じ置き場所
if.subject = ["a"]
then.move = "保管/古い/仕事/2026年/請求" # 請求
[[rule]]
account = "home"
if.subject = ["b"]
then.move = "保管/古い/仕事/2026年度"
[[rule]]
account = ["home", "other"]
if.subject = ["c"]
then.move = "保管/古い/仕事/2026年"
`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	env := *mailenv.Current()
	env.RulesPath = path
	env.SameStore = map[mailcore.AccountID][]string{"home": {"home", "home2"}}
	mailenv.Set(&env)
	if err := e.Picker.Choose("", "自宅（最上位）"); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "moved to the top", func() bool {
		_, mb := l.Selected()
		return mb != nil && strings.Join(mb.Path, "/") == "2026年"
	})
	want = "2026年 を最上位に移動しました（振り分けの規則 1 件の移動先も直しました）（ほかのアカウントにも当たる規則 1 件は"
	if got := strings.ReplaceAll(e.LastEcho(), "2026年 を 最", "2026年 を最"); !strings.HasPrefix(got, want) {
		t.Errorf("echo %q", got)
	}
	b, _ := os.ReadFile(path)
	if got := string(b); got != strings.Replace(src, `"保管/古い/仕事/2026年/請求"`, `"2026年/請求"`, 1) {
		t.Errorf("rules:\n%s", got)
	}
}

// 役割のあるメールボックスは確かめてから移す。
func TestMoveSpecialMailbox(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "loaded", func() bool { return len(l.rows) == 5 })
	move := func() {
		selectLabel(t, l, "Trash")
		l.MoveMailbox()
		if err := e.Picker.Choose("", "▾ 仕事"); err != nil {
			t.Fatal(err)
		}
	}
	e.Prompt.Yes = false
	move()
	l.Run.Wait()
	if hasCall(e, "MoveMailbox home:Trash home:仕事") {
		t.Fatal("moved without asking")
	}
	e.Prompt.Yes = true
	move()
	e.Until(l, "moved", func() bool {
		_, mb := l.Selected()
		return mb != nil && mb.Use == mailcore.UseTrash && len(mb.Path) == 2
	})
}
