package ui

import (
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
