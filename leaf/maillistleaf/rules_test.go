package maillistleaf

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/autosort"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
)

// ESC x mail-apply-rules：件数と行き先を見せて確かめ、y で動かす（無い行き先は作る）。n なら何もしない。
func TestApplyRules(t *testing.T) {
	e, inbox, _ := setup(t)
	r, err := rules.Parse(`
[[rule]]
account = "*"
[rule.if]
subject = ["見積"]
[rule.then]
move = "仕事/見積"
seen = true
`)
	if err != nil {
		t.Fatal(err)
	}
	e.Env.Rules = func() (*rules.Rules, error) { return r, nil }
	e.Env.RulesPath = "/x/rules.toml"
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })

	e.Prompt.Yes = false
	l.ApplyRules()
	e.Until(l, "asked", func() bool { return len(e.Prompt.Asked) == 1 })
	if q := e.Prompt.Asked[0]; !strings.Contains(q, "3 通のうち 1 通") || !strings.Contains(q, "仕事/見積 1") {
		t.Errorf("question %q", q)
	}
	if !strings.Contains(e.Text(), "見積書") {
		t.Fatal("moved without yes")
	}

	e.Prompt.Yes = true
	l.ApplyRules()
	e.Until(l, "applied", func() bool { return strings.Contains(e.LastEcho(), "振り分けました") })
	if got := e.LastEcho(); !strings.HasPrefix(got, "自宅: ") || !strings.Contains(got, "今あるメール 1 通") || !strings.Contains(got, "仕事/見積 1") {
		t.Errorf("echo %q", got)
	}
	e.Until(l, "gone", func() bool { return !strings.Contains(e.Text(), "見積書") })

	// 規則が無いとき
	e.Env.Rules = func() (*rules.Rules, error) { return nil, nil }
	l.ApplyRules()
	e.Until(l, "none", func() bool { return strings.Contains(e.LastEcho(), "規則がありません") })
}

// 振り分けの結果の文は、エコー行の幅（40・80）を超えない。収まらなければ行き先を「ほか N か所」にまとめる。
func TestResultTextNarrow(t *testing.T) {
	p := autosort.Plan{Account: "work"}
	for i := 0; i < 20; i++ {
		p.Items = append(p.Items, autosort.Item{ID: mailcore.MessageID(fmt.Sprint(i))})
	}
	r := autosort.Result{Moved: map[string]int{"仕事/請求": 9, "ML/dev": 5, "取引先/株式会社サンプル商事/見積もり": 3, "個人": 3}, Changed: 9}
	for _, w := range []int{40, 52, 80} {
		leaftest.Setup(t, w, 12)
		got := ResultText("work", p, r, "新着")
		if ui.Width(got) > w-1 {
			t.Errorf("w=%d: %q (width %d)", w, got, ui.Width(got))
		}
		if !strings.Contains(got, "20 通") {
			t.Errorf("w=%d: count lost: %q", w, got)
		}
		if w == 80 && (!strings.Contains(got, "仕事/請求 9") || !strings.Contains(got, "ほか")) {
			t.Errorf("w=80: %q", got)
		}
		// 行き先が 1 つも入らないときは「ほか」ではなく「N か所へ」
		if w == 52 && (strings.Contains(got, "ほか") || !strings.Contains(got, "4 か所へ")) {
			t.Errorf("w=52: %q", got)
		}
	}
}
