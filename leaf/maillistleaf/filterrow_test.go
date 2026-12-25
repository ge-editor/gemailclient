package maillistleaf

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

// typeText は f で入力に入ってから s を打つ（入力中ならそのまま）。
func typeText(l *Leaf, s string) {
	if !l.Filter.Editing {
		l.DispatchKey(leaftest.Key("f"))
	}
	for _, r := range s {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
}

// フィルター行：モード行のすぐ上。カーソルは入力の末尾。モード行には件数とソートなど。
func TestFilterRow(t *testing.T) {
	e, inbox, _ := setup(t) // 80x12
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	if got := l.listHeight(); got != 9 {
		t.Errorf("listHeight %d, want 9 (12 - header - mode line - filter row)", got)
	}
	pw := ui.Width(ui.FilterPrompt())
	if row := e.Row(10); row != " 絞り込み: （f で入力）" || e.Screen.CX != -1 {
		t.Errorf("empty filter row %q cursor %d,%d", row, e.Screen.CX, e.Screen.CY)
	}
	l.DispatchKey(leaftest.Key("f"))
	l.Draw(context.Background())
	if row := e.Row(10); row != " 絞り込み:" || e.Screen.CX != pw || e.Screen.CY != 10 {
		t.Errorf("editing empty row %q cursor %d,%d", row, e.Screen.CX, e.Screen.CY)
	}
	typeText(l, "見積")
	if row := e.Row(10); !strings.HasPrefix(row, " 絞り込み: 見積") {
		t.Errorf("filter row %q", row)
	}
	if e.Screen.CX != pw+4 || e.Screen.CY != 10 {
		t.Errorf("cursor %d,%d want %d,10", e.Screen.CX, e.Screen.CY, pw+4)
	}
	ml := e.Row(11)
	if strings.Contains(ml, "絞り込み") || !strings.Contains(ml, "(1/3)") || !strings.Contains(ml, "[一覧] 到着順") {
		t.Errorf("mode line %q", ml)
	}
	if strings.Contains(e.Text(), "会議") {
		t.Errorf("not filtered:\n%s", e.Text())
	}
	l.Active(false)
	e.Screen.ShowCursor(-1, -1)
	l.Draw(context.Background())
	if e.Screen.CX != -1 {
		t.Errorf("inactive cursor %d", e.Screen.CX)
	}
}

func TestFilterRowNarrowAndLow(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	l.Resize(screen.Rect{Width: 24, Height: 12})
	typeText(l, "あいうえおかきくけこ") // 20 桁、入るのは 24-11-1=12 桁（6 文字）
	pw := ui.Width(ui.FilterPrompt())
	if row := e.Row(10); !strings.HasPrefix(row, " 絞り込み: おかきくけこ") || strings.Contains(row, "え") {
		t.Errorf("narrow row %q", row)
	}
	if e.Screen.CX != pw+12 || e.Screen.CX != 23 { // 最後の 1 桁（23）はカーソル用に空けてある
		t.Errorf("cursor %d", e.Screen.CX)
	}
	l.Resize(screen.Rect{Width: 8, Height: 12})
	e.Screen.Clear()
	l.Draw(context.Background())
	if row := e.Row(10); row != "くけこ" || e.Screen.CX != 6 {
		t.Errorf("no-prompt row %q cursor %d", row, e.Screen.CX)
	}
	// 低い窓（4 行未満）：フィルター行を出さずモード行に
	l.Resize(screen.Rect{Width: 80, Height: 3})
	e.Screen.Clear()
	l.Draw(context.Background())
	if l.hasFilterRow() || l.listHeight() != 1 {
		t.Errorf("low: %v %d", l.hasFilterRow(), l.listHeight())
	}
	if ml := e.Row(2); !strings.Contains(ml, "絞り込み: あいうえおかきくけこ") || e.Screen.CX != ui.Width(ml[:strings.Index(ml, "こ")+len("こ")]) || e.Screen.CY != 2 { // 入力中はカーソルを絞り込みの末尾に
		t.Errorf("low mode line %q cursor %d", ml, e.Screen.CX)
	}
	l.Resize(screen.Rect{Width: 80, Height: 4})
	if !l.hasFilterRow() || l.listHeight() != 1 {
		t.Errorf("height 4: %v %d", l.hasFilterRow(), l.listHeight())
	}
}

// ページ送り：1 ページはフィルター行の分だけ少ない。
func TestFilterRowPaging(t *testing.T) {
	e, inbox, _ := setup(t) // 3 通ある
	for i := 0; i < 27; i++ {
		e.Core.AddMail(inbox, mail(fmt.Sprintf("追加 %02d", i), "鈴木", 1+i%9, mailcore.FlagSeen))
	}
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 30 })
	h := l.listHeight() // 9（フィルター行が無ければ 10）
	l.Page(1)           // 1 行重ねて送り、選択行の上に 2 行残す
	l.Draw(context.Background())
	if h != 9 || l.cur.Sel != h-1 || l.cur.Top != h-3 {
		t.Errorf("after a page: height %d sel %d top %d, want 9 8 6", h, l.cur.Sel, l.cur.Top)
	}
	// 描いた一覧の行がフィルター行に重ならない
	if row := e.Row(10); !strings.HasPrefix(row, " 絞り込み:") {
		t.Errorf("row 10 %q", row)
	}
}
