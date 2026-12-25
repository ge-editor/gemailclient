package maildirleaf

import (
	"context"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

func TestKeyHints(t *testing.T) {
	e, _ := setup(t) // 50x12
	ui.SetKeyHints(true)
	l := newLeaf(t, e)
	if err := leaftest.CheckKeyDefs(l.defs, true); err != nil {
		t.Error(err)
	}
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "仕事") })
	l.Resize(screen.Rect{Width: 50, Height: 12})
	e.Screen.Clear()
	l.Draw(context.Background())
	if row := e.Row(11); !strings.HasPrefix(row, " Enter 開く  f 絞り込み  +/- 開閉") || !strings.HasSuffix(row, "? 全キー") {
		t.Errorf("hint row %q", row)
	}
	if !strings.HasPrefix(e.Row(0), "▾ 自宅") || !strings.HasPrefix(e.Row(10), " [メール]") || l.listHeight() != 9 {
		t.Errorf("row0 %q mode %q listHeight %d", e.Row(0), e.Row(10), l.listHeight())
	}
	l.DispatchKey(leaftest.Key("f"))
	l.Draw(context.Background())
	if row := e.Row(11); !strings.HasPrefix(row, " Enter/C-g 戻る") {
		t.Errorf("editing %q", row)
	}
	l.Filter.Stop()
	// 低い窓（4 行未満）では出さない
	l.Resize(screen.Rect{Width: 50, Height: 3})
	e.Screen.Clear()
	l.Draw(context.Background())
	if l.HintRows() != 0 || l.listHeight() != 1 {
		t.Errorf("low: rows %d listHeight %d", l.HintRows(), l.listHeight())
	}
}

// キーの変更（2026-12-21）：改名は F2 だけ（M-r は空ける）、購読の切り替えは S。
func TestMailboxKeys(t *testing.T) {
	l := &Leaf{}
	keys := map[string]string{}
	for _, d := range l.keyDefs() {
		for _, k := range d.Keys {
			keys[k] = d.Label
		}
	}
	if keys["F2"] != "dir.key.rename" || keys["Alt+r"] != "" || keys["S"] != "dir.key.subscribe" || keys["Alt+s"] != "" {
		t.Errorf("keys %v", keys)
	}
}
