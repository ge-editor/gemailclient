package ui

import (
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/keychord"
)

// 1 行の入力欄では C-y と C-x i（クリップボードから貼り付け）の両方が使える。クリップボードは利用者のもの
// なので、C-x i が割り当てられていること（C-x が前置キーになること）だけを見る。
func TestLineEditingPasteKeys(t *testing.T) {
	km := keychord.NewRootNode()
	BindLineEditing(km, (*editorleaf.Editorleaf)(nil))
	if _, res := km.Dispatch(*tcell.NewEventKey(tcell.KeyCtrlX, "", tcell.ModCtrl)); res != keychord.DispatchPrefix {
		t.Errorf("C-x: %v", res)
	}
}

// 単語の移動は ge と同じ S-Left・S-Right（M-b は ge が Explorer に使い、入力欄に届かない）。
func TestLineEditingKeys(t *testing.T) {
	keys := LineEditingKeys()
	for k, want := range map[string]bool{"Shift+Left": true, "Shift+Right": true, "Alt+b": false, "Alt+f": false} {
		if slices.Contains(keys, k) != want {
			t.Errorf("%s bound: %v, want %v", k, !want, want)
		}
	}
	old := len(KeyErrors)
	BindLineEditing(keychord.NewRootNode(), nil)
	if errs := KeyErrors[old:]; len(errs) > 0 {
		t.Errorf("bind errors: %v", errs)
	}
}
