package maildirleaf

import (
	"context"
	"strings"
	"testing"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// typeText は f で入力に入ってから s を打つ（入力中ならそのまま打つ）。
func typeText(l *Leaf, s string) {
	if !l.Filter.Editing {
		l.DispatchKey(leaftest.Key("f"))
	}
	for _, r := range s {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
}

func typeTextRaw(l *Leaf, s string) {
	for _, r := range s {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
}

// フィルター行：モード行のすぐ上に「 絞り込み: 」と入力。テキストカーソルは入力の末尾
// （IME の変換中の文字がそこに出る）。モード行には件数だけを出す。
func TestFilterRow(t *testing.T) {
	e, _ := setup(t) // 50x12
	l := newLeaf(t, e)
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "仕事") })
	if got := l.listHeight(); got != 10 {
		t.Errorf("listHeight %d, want 10 (12 - mode line - filter row)", got)
	}
	// 入力中でなければ「f で入力」と出し、カーソルは出さない
	if row := e.Row(10); row != " 絞り込み: （f で入力）" {
		t.Errorf("filter row %q", row)
	}
	if e.Screen.CX != -1 {
		t.Errorf("cursor shown while not editing: %d", e.Screen.CX)
	}
	// f で入力に入る：カーソルはプロンプトの後ろ
	l.DispatchKey(leaftest.Key("f"))
	l.Draw(context.Background())
	pw := ui.Width(ui.FilterPrompt())
	if e.Screen.CX != pw || e.Screen.CY != 10 {
		t.Errorf("cursor %d,%d want %d,10", e.Screen.CX, e.Screen.CY, pw)
	}
	typeText(l, "仕事")
	if row := e.Row(10); !strings.HasPrefix(row, " 絞り込み: 仕事") {
		t.Errorf("filter row %q", row)
	}
	if e.Screen.CX != pw+4 || e.Screen.CY != 10 {
		t.Errorf("cursor %d,%d want %d,10", e.Screen.CX, e.Screen.CY, pw+4)
	}
	ml := e.Row(11)
	if strings.Contains(ml, "絞り込み") || !strings.Contains(ml, "(2/4)") {
		t.Errorf("mode line %q", ml)
	}
	// 色：入力中はプロンプトを強調（選択行の色）、入力はエディタの背景
	_, st, _ := e.Screen.Get(1, 10)
	_, st2, _ := e.Screen.Get(pw, 10)
	if st.GetBackground() != ui.StyleSelected.GetBackground() || st2.GetBackground() == st.GetBackground() ||
		st2.GetBackground() == ui.StyleNormal.GetBackground() {
		t.Errorf("styles prompt %v input %v", st.GetBackground(), st2.GetBackground())
	}
	// 入力中は + - も文字として入る
	typeText(l, "-")
	if l.filter != "仕事-" {
		t.Errorf("filter %q", l.filter)
	}
	l.DispatchKey(leaftest.Key("Backspace"))
	// C-g（ge の CancelManager から Cancel）で入力を抜ける：絞り込みはそのまま、カーソルは消える
	gecore.CancelManager().CancelAll()
	l.Draw(context.Background())
	if l.Filter.Editing || l.filter != "仕事" || e.Screen.CX != -1 || !strings.Contains(e.Row(10), "仕事") {
		t.Errorf("after C-g: editing %v filter %q cursor %d row %q", l.Filter.Editing, l.filter, e.Screen.CX, e.Row(10))
	}
	// 入力中でないので文字は絞り込みに入らない（- はたたむ）
	typeTextRaw(l, "x")
	if l.filter != "仕事" {
		t.Errorf("filter changed outside input: %q", l.filter)
	}
	// もう一度 f で入って消すと解除。Enter で抜ける
	l.DispatchKey(leaftest.Key("f"))
	l.DispatchKey(leaftest.Key("Ctrl+U"))
	l.DispatchKey(leaftest.Key("Enter"))
	l.Draw(context.Background())
	if l.Filter.Editing || l.filter != "" || !strings.Contains(e.Text(), "INBOX") {
		t.Errorf("after clear: editing %v filter %q", l.Filter.Editing, l.filter)
	}
	// 窓を離れたら入力を抜け、カーソルを置かない
	l.DispatchKey(leaftest.Key("f"))
	l.Active(false)
	if l.Filter.Editing {
		t.Error("still editing after leaving the pane")
	}
	e.Screen.ShowCursor(-1, -1)
	l.Draw(context.Background())
	if e.Screen.CX != -1 {
		t.Errorf("inactive cursor %d", e.Screen.CX)
	}
}

// 狭い窓：入力が収まらなければ先頭を削って末尾とカーソルを見せる（最後の 1 桁はカーソル用）。
// プロンプトが入らなければ行全体を入力にする。
func TestFilterRowNarrow(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	l.Resize(screen.Rect{Width: 20, Height: 12})
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "INBOX") })
	typeText(l, "abcdefghijklmnop") // 16 桁、入るのは 20-11-1=8 桁
	pw := ui.Width(ui.FilterPrompt())
	row := e.Row(10)
	if !strings.HasPrefix(row, " 絞り込み: ijklmnop") {
		t.Errorf("narrow row %q", row)
	}
	if e.Screen.CX != pw+8 || e.Screen.CX > 19 {
		t.Errorf("cursor %d", e.Screen.CX)
	}
	// プロンプトが入らない幅
	l.Resize(screen.Rect{Width: 8, Height: 12})
	e.Screen.Clear()
	l.Draw(context.Background())
	if row := e.Row(10); !strings.HasPrefix(row, "jklmnop") {
		t.Errorf("no-prompt row %q", row)
	}
	if e.Screen.CX != 7 {
		t.Errorf("cursor %d", e.Screen.CX)
	}
}

// 低い窓（3 行未満）：フィルター行を出さず、これまでどおりモード行に絞り込みを出す。
func TestFilterRowLow(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	l.Resize(screen.Rect{Width: 50, Height: 2})
	e.Until(l, "boxes", func() bool { return l.total > 0 && !l.loading })
	if l.hasFilterRow() || l.listHeight() != 1 {
		t.Errorf("low pane: filter row %v height %d", l.hasFilterRow(), l.listHeight())
	}
	typeText(l, "仕事")
	if ml := e.Row(1); !strings.Contains(ml, "絞り込み: 仕事") || !strings.Contains(ml, "(2/4)") {
		t.Errorf("mode line %q", ml)
	}
	// 低い窓でも入力中はモード行の絞り込みの末尾にカーソル
	if want := ui.Width(" [メール] 絞り込み: 仕事"); e.Screen.CX != want || e.Screen.CY != 1 {
		t.Errorf("cursor in a low pane: %d,%d want %d,1", e.Screen.CX, e.Screen.CY, want)
	}
	l.Filter.Stop()
	l.Draw(context.Background())
	if e.Screen.CX != -1 {
		t.Errorf("cursor shown in a low pane while not editing: %d", e.Screen.CX)
	}
	l.Resize(screen.Rect{Width: 50, Height: 3})
	if !l.hasFilterRow() || l.listHeight() != 1 {
		t.Errorf("height 3: filter row %v height %d", l.hasFilterRow(), l.listHeight())
	}
}

func TestTailFit(t *testing.T) {
	for _, tt := range []struct {
		s     string
		width int
		want  string
	}{
		{"abc", 10, "abc"}, {"abc", 3, "abc"}, {"abcdef", 3, "def"}, {"abc", 0, ""}, {"", 5, ""},
		{"あいう", 4, "いう"}, {"あいう", 5, "いう"}, {"aあい", 5, "aあい"}, {"abあ", 3, "bあ"},
	} {
		if got := ui.TailFit(tt.s, tt.width); got != tt.want {
			t.Errorf("TailFit(%q, %d) = %q, want %q", tt.s, tt.width, got, tt.want)
		}
	}
	if ui.Width("aあb") != 4 {
		t.Error("Width")
	}
}
