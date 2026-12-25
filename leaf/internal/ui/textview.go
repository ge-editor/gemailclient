package ui

import (
	"bytes"
	"errors"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/i18n"
)

// 一覧（全キー、権限、アドレス帳）はファイルを作らず、ge のエディタのメモリ上のバッファ（ge の
// unnamed・*stdin* と同じ、ファイルに結びつかないもの）に入れて読み取り専用で見せる。検索（C-s）・
// コピー（M-w）・スクロールは ge のまま。手を入れていない扱いなので終了のときに保存を聞かれず、
// 作業領域にはファイルとして記録されない（ge はファイルの無いバッファの窓を空の名前で保存する）。
//
// 同じ名前の一覧を出し直すと、それを見せている窓の中身を替える。どの窓も見せなくなった一覧の
// バッファ（C-x 0 で閉じた、C-x b でほかに替えた）は SweepTextViews で ge のバッファの一覧から外す。

// textViews は出している一覧のバッファ（名前 → バッファ）。UI ゴルーチンだけが触る。
var textViews = map[string]*editbuffer.EditBuffer{}

// TextViewName は一覧のバッファの名前（"*キー一覧: 一覧の窓*" のように * で囲む。ファイルの
// 名前と重ならない）。
func TextViewName(title string) string { return "*" + title + "*" }

// ShowTextBeside は text を名前 *title* のメモリ上のバッファに入れて、読み取り専用で見せる。
// 同じ名前の一覧を見せている窓が今の画面（RootTree）にあればその窓の中身を替え、無ければ今の窓を
// 分けて ge の普通のエディタの窓を作る。その窓を今の窓にする。
func ShowTextBeside(title, text string) error {
	if editorleaf.BufferSets == nil {
		return errors.New(i18n.T("ui.buffers.none"))
	}
	SweepTextViews() // どの窓も見せていない古いバッファは先に外す
	name := TextViewName(title)
	eb := textViews[name]
	if eb != nil {
		// 同じ名前の一覧は 1 つのバッファを使い回し、中身を替える（手を入れた扱いにはならない）
		rows, err := editorleaf.SplitRows([]byte(text))
		if err != nil {
			return err
		}
		eb.SetRows(rows)
		if e, t := shownIn(eb); e != nil {
			e.SetRowsPos(editbuffer.RowsPos{})
			tree.SetActiveTree(t)
			Wake()
			return nil
		}
	} else {
		var err error
		if eb, err = newTextBuffer(name, text); err != nil {
			return err
		}
		textViews[name] = eb
	}
	e, t, err := splitEditor()
	if err == nil {
		// 名前で開く（ファイルの無い名前なので、このバッファが見つかる）
		_, err = e.OpenFile(name)
		if err == nil && e.EditBuffer() != eb {
			err = errors.New(i18n.T("ui.textview.failed"))
		}
	}
	if err != nil {
		SweepTextViews()
		return err
	}
	e.SetRowsPos(editbuffer.RowsPos{})
	tree.SetActiveTree(t)
	Wake()
	return nil
}

// newTextBuffer はファイルに結びつかない読み取り専用のバッファを作り、ge のバッファの一覧に入れる。
func newTextBuffer(name, text string) (*editbuffer.EditBuffer, error) {
	eb, err := editorleaf.BufferSets.NewUnnamed()
	if err != nil {
		return nil, err
	}
	// LoadFrom は読み込みと同じで、手を入れた扱い（保存を聞く）にならない
	if err := eb.LoadFrom(bytes.NewReader([]byte(text))); err != nil {
		editorleaf.BufferSets.RemoveByBufferFile(eb)
		return nil, err
	}
	eb.SetPath(name)
	eb.SetReadonly(true)
	eb.SetDiskWatch(false)
	return eb, nil
}

// shownIn は今の画面（RootTree）で eb を見せているエディタとその窓（無ければ nil）。
func shownIn(eb *editbuffer.EditBuffer) (*editorleaf.Editorleaf, *tree.Tree) {
	if eb == nil {
		return nil, nil
	}
	cur := tree.CurrentRootTree()
	var e *editorleaf.Editorleaf
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		if x, ok := l.(*editorleaf.Editorleaf); ok && x.EditBuffer() == eb && tree.RootTreeOfLeaf(l) == cur {
			e = x
			return false
		}
		return true
	})
	if e == nil {
		return nil, nil
	}
	t := tree.TreeOfLeaf(e)
	if t == nil {
		return nil, nil
	}
	return e, t
}

// splitEditor は今の窓を分けて ge の普通のエディタの窓を作る（横長なら左右、ほかは上下）。
func splitEditor() (*editorleaf.Editorleaf, *tree.Tree, error) {
	a := tree.GetActiveTree()
	if a == nil {
		return nil, nil, errors.New("there is no active window")
	}
	if a.Width >= a.Height*3 {
		a.SplitHorizontally()
	} else {
		a.SplitVertically()
	}
	n := tree.GetActiveTree().Sibling()
	if n == nil {
		return nil, nil, errors.New("cannot split the window")
	}
	if err := n.SelectLeaf(EditorLeafName); err != nil {
		return nil, nil, err
	}
	e, ok := n.GetLeaf().(*editorleaf.Editorleaf)
	if !ok {
		return nil, nil, errors.New("the new window is not an editor")
	}
	return e, n, nil
}

// ActiveTextView は、今の窓が ShowTextBeside のバッファを見せていればその名前（*title*）。違えば "".
func ActiveTextView() string {
	a := tree.GetActiveTree()
	if a == nil {
		return ""
	}
	s, ok := a.GetLeaf().(interface {
		EditBuffer() *editbuffer.EditBuffer
	})
	if !ok {
		return ""
	}
	for name, eb := range textViews {
		if eb == s.EditBuffer() {
			return name
		}
	}
	return ""
}

// SweepTextViews は、どの窓も見せていない一覧のバッファを ge のバッファの一覧から外す（メールの
// 窓を描くたびに呼ぶ。一覧は数個なので軽い）。
func SweepTextViews() {
	if len(textViews) == 0 {
		return
	}
	shown := map[*editbuffer.EditBuffer]bool{}
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		if s, ok := l.(interface {
			EditBuffer() *editbuffer.EditBuffer
		}); ok {
			shown[s.EditBuffer()] = true
		}
		return true
	})
	for name, eb := range textViews {
		if !shown[eb] {
			release(eb)
			delete(textViews, name)
		}
	}
}

// release は eb を ge のバッファの一覧から外す（どの窓も見せていなければ）。一覧を空にはしない
// （editorleaf は新しい窓に一覧の最初のバッファを見せるので）。
func release(eb *editbuffer.EditBuffer) {
	bs := editorleaf.BufferSets
	if eb == nil || bs == nil || bs.BufferSet(eb) == nil {
		return
	}
	shown := false
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		if s, ok := l.(interface {
			EditBuffer() *editbuffer.EditBuffer
		}); ok && s.EditBuffer() == eb {
			shown = true
			return false
		}
		return true
	})
	if shown {
		return
	}
	bs.RemoveByBufferFile(eb)
	if len(*bs) == 0 {
		_, _ = bs.NewUnnamed()
	}
}
