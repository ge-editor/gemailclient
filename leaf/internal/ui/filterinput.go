package ui

import (
	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/keychord"
)

// FilterInput は一覧の窓の絞り込みの入力（フィルター行）。
//
// 既定では文字キーは窓の操作（m で移動など）に使い、絞り込みには入らない。f などで Start すると
// 入力中になり、文字がフィルターに入る（その場で絞り込む）。Enter か C-g で入力を抜けて一覧の操作に
// 戻る（絞り込みはそのまま）。絞り込みをやめるには、もう一度入力に入って消す（Backspace・C-u）。
//
// ge の C-g は窓より前の段で処理される（窓には届かない）ので、入力中は ge の CancelManager に登録し、
// C-g で Cancel が呼ばれるようにする。
type FilterInput struct {
	Editing bool

	// Insert・Backspace・Clear はフィルターの文字を変える（窓が絞り込み直す）。
	Insert    func(s string)
	Backspace func()
	Clear     func()

	keys *keychord.RootNode
}

// Start は入力を始める。
func (f *FilterInput) Start() {
	f.Editing = true
	gecore.CancelManager().Register(f)
	Wake()
}

// Stop は入力を抜ける（絞り込みはそのまま）。
func (f *FilterInput) Stop() {
	if !f.Editing {
		return
	}
	f.Editing = false
	Wake()
}

// Cancel は gecore.Cancelable（C-g）。
func (f *FilterInput) Cancel() { f.Stop() }

// IsActive は gecore.Cancelable：入力中なら C-g の対象。
func (f *FilterInput) IsActive() bool { return f.Editing }

// Priority は gecore.Cancelable。ミニバッファなど（0 に近いもの）の後。
func (f *FilterInput) Priority() int { return 100 }

// Dispatch は入力中のキーを処理する。処理したら true。入力の外のキー（↑↓、Alt+… など）は false
// を返し、窓のキーとして扱わせる。
func (f *FilterInput) Dispatch(ev tcell.EventKey) bool {
	if f.keys == nil {
		km := keychord.NewRootNode()
		call := func(fn *func()) func() {
			return func() {
				if *fn != nil {
					(*fn)()
				}
			}
		}
		km.Bind("Backspace").Do(call(&f.Backspace))
		km.Bind("Ctrl+H").Do(call(&f.Backspace))
		km.Bind("Ctrl+U").Do(call(&f.Clear))
		km.Bind("Enter").Do(f.Stop)
		f.keys = km
	}
	if _, res := f.keys.Dispatch(ev); res == keychord.DispatchExecuted {
		return true
	}
	if ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt|tcell.ModMeta) == 0 {
		if s := ev.Str(); printable(s) && f.Insert != nil {
			f.Insert(s)
			return true
		}
	}
	return false
}
