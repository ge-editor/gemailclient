package ui

import (
	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/gecore/manager"
	"github.com/ge-editor/gecore/popupmenu"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
)

// PickItem は選ぶポップアップの 1 行。
type PickItem struct {
	Label string
	// Disabled は選べない行の理由（空なら選べる）。Enter でエコー行に出し、ポップアップは閉じない。
	Disabled string
	Value    any
}

// PickRequest は選ぶポップアップの要求。
type PickRequest struct {
	// Prompt はミニバッファの頭（入力が絞り込みの文字）。
	Prompt string
	// Items は絞り込みの文字に合う行（文字が変わるたびに呼ぶ）。
	Items func(filter string) []PickItem
	// Done は Enter で選んだとき（UI ゴルーチン）。C-g で取り消したときは呼ばない。
	Done func(PickItem)
	// Keys は打つとポップアップを閉じて呼ぶキー（"y" など。絞り込みの文字にはしない）。nil でもよい。
	Keys map[string]func()
}

// Picker は行を絞り込んで選ばせる。
type Picker interface {
	Pick(PickRequest)
}

// Pick は使う Picker（ge の popupmenu とミニバッファ。テストで差し替える）。
var Pick Picker = popupPicker{}

// popupPicker は ge の popupmenu（gecore/popupmenu）に行を出し、ミニバッファの入力で絞り込む
// （ge の C-x C-b などの一覧と同じ作り）。↑↓ C-n C-p PgUp PgDn などは ge の popupmenu の段が、
// C-g は ge の取り消しがポップアップとミニバッファを閉じる。
type popupPicker struct{}

func (popupPicker) Pick(req PickRequest) {
	mb := editorleaf.MinibufferManager()
	if mb.IsActive() {
		return
	}
	pm := manager.NewPopupmenuManager()
	var shown []PickItem
	echoed := false
	update := func() {
		if !mb.IsActive() {
			return
		}
		b, _, _ := mb.GetBytes()
		shown = req.Items(string(b))
		labels := make([]string, len(shown))
		for i, it := range shown {
			labels[i] = it.Label
		}
		pm.SetItems(labels)
		if i, _ := pm.GetItem(); i >= 0 && i < len(shown) && shown[i].Disabled != "" {
			if j := FirstEnabled(shown, i); j >= 0 {
				pm.Popupmenu().SetItems(labels, j)
			}
		}
		if !echoed { // 操作の案内は開いたときに 1 度だけ（打つたびに出すとエコー行に溜まる）
			echoed = true
			Echo(i18n.T("ui.pick.help", "count", Enabled(shown)))
		}
	}
	pm.Start(popupmenu.NewSession([]string{}, nil))
	session := editorleaf.NewSession(req.Prompt, func(km *keychord.RootNode, e *editorleaf.Editorleaf) {
		BindLineEditing(km, e)
		for k, f := range req.Keys {
			f := f
			km.Bind(k).Do(func() {
				pm.Close()
				mb.Close()
				f()
			})
		}
		km.Bind("Enter").Do(func() {
			i, _ := pm.GetItem()
			if i < 0 || i >= len(shown) {
				return
			}
			it := shown[i]
			if it.Disabled != "" {
				Echo(it.Disabled)
				return
			}
			pm.Close()
			mb.Close()
			req.Done(it)
		})
	})
	mb.Start(session, func(keychord.KeyDispatchTransition) { update() })
	update()
}

// FirstEnabled は from から後ろ、無ければ前で、最初の選べる行の番号（無ければ -1）。
func FirstEnabled(items []PickItem, from int) int {
	for i := max(from, 0); i < len(items); i++ {
		if items[i].Disabled == "" {
			return i
		}
	}
	for i := min(from, len(items)) - 1; i >= 0; i-- {
		if items[i].Disabled == "" {
			return i
		}
	}
	return -1
}

// Enabled は選べる行の数。
func Enabled(items []PickItem) int {
	n := 0
	for _, it := range items {
		if it.Disabled == "" {
			n++
		}
	}
	return n
}
