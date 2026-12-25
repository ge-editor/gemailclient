package ui

import (
	"context"
	"errors"
	"unicode"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// LeafType は tree.LeafType の共通の実装。
type LeafType struct {
	name     string
	realName string
	ctx      tree.LeafContext
	// New は Leaf を作る。
	New func(t *LeafType) tree.Leaf
	// Handle は DispatchLeafRequest の要求を Leaf に渡す（UI ゴルーチン）。
	// 受け付けたら handled、送り先の窓を選ぶなら focus を true にする。
	Handle func(l tree.Leaf, behavior string, data any) (handled, focus bool)
	// Place は Find で見つからないとき、分割せずに使える Leaf を返す（同じ窓の Leaf を
	// 入れ替えるなど）。nil なら窓を分割して開く。stop が true なら開かない（理由は Place が
	// 表示する）。nil の Place は何もしない。
	Place func() (l tree.Leaf, stop bool)
}

// NewLeafType は LeafType を作る。name は登録名の既定値。
func NewLeafType(name, realName string, newLeaf func(t *LeafType) tree.Leaf,
	handle func(l tree.Leaf, behavior string, data any) (bool, bool)) *LeafType {
	return &LeafType{name: name, realName: realName, New: newLeaf, Handle: handle}
}

func (t *LeafType) NewLeaf() tree.Leaf                               { return t.New(t) }
func (t *LeafType) NewSiblingLeaf(string, tree.Leaf) tree.Leaf       { return t.New(t) }
func (t *LeafType) RealName() string                                 { return t.realName }
func (t *LeafType) Name() string                                     { return t.name }
func (t *LeafType) SetRegisteredName(n string)                       { t.name = n }
func (t *LeafType) SetCtx(c *tree.LeafContext)                       { t.ctx = *c }
func (t *LeafType) CancelManager() *gecore.EventCancelManager        { return t.ctx.CancelManager }
func (t *LeafType) owns(l tree.Leaf) bool                            { return l != nil && l.LeafType() == tree.LeafType(t) }
func (t *LeafType) String() string                                   { return t.name }
func (t *LeafType) handle(l tree.Leaf, b string, d any) (bool, bool) { return t.Handle(l, b, d) }

// Find はこの型の Leaf を探す。今の窓がそれならそれ、無ければ表示中の RootTree の最初のもの。
func (t *LeafType) Find() tree.Leaf {
	if a := tree.GetActiveTree(); a != nil && t.owns(a.GetLeaf()) {
		return a.GetLeaf()
	}
	var found tree.Leaf
	if root := tree.GetRootTree(); root != nil {
		root.ForEachLeaf(func(l tree.Leaf) bool {
			if t.owns(l) {
				found = l
				return false
			}
			return true
		})
	}
	return found
}

// FindLeaf は表示中の RootTree の、この型の Leaf のうち match に合う最初のもの。
// 見つかればその窓を選ぶ。
func (t *LeafType) FindLeaf(match func(tree.Leaf) bool) tree.Leaf {
	var found tree.Leaf
	if root := tree.GetRootTree(); root != nil {
		root.ForEachLeaf(func(l tree.Leaf) bool {
			if t.owns(l) && match(l) {
				found = l
				return false
			}
			return true
		})
	}
	if found != nil {
		if tr := tree.TreeOfLeaf(found); tr != nil {
			tree.SetActiveTree(tr)
		}
	}
	return found
}

// FindByName は表示中の RootTree で、登録名が name の Leaf のうち match に合う最初のもの
// （match が nil なら最初のもの）。
func FindByName(name string, match func(tree.Leaf) bool) tree.Leaf {
	var found tree.Leaf
	if root := tree.GetRootTree(); root != nil {
		root.ForEachLeaf(func(l tree.Leaf) bool {
			if lt := l.LeafType(); lt != nil && lt.Name() == name && (match == nil || match(l)) {
				found = l
				return false
			}
			return true
		})
	}
	return found
}

// Swap は l の窓の Leaf を登録名 name の新しい Leaf に入れ替える（l は閉じる）。
// 入れ替えた Leaf を返す。今の窓だった場合は新しい Leaf を今の窓にする。
func Swap(l tree.Leaf, name string) tree.Leaf {
	tr := tree.TreeOfLeaf(l)
	if tr == nil {
		return nil
	}
	if err := tr.SelectLeaf(name); err != nil {
		Echo(err.Error())
		return nil
	}
	Wake() // 入れ替えた窓を次の描画で描く
	return tr.GetLeaf()
}

// Open は今の窓を分割して、この型の Leaf を新しく開く。
func (t *LeafType) Open() tree.Leaf {
	a := tree.GetActiveTree()
	if a == nil {
		return nil
	}
	// 横に長ければ左右、そうでなければ上下に分ける
	if a.Width >= a.Height*3 {
		a.SplitHorizontally()
	} else {
		a.SplitVertically()
	}
	n := tree.GetActiveTree().Sibling()
	if n == nil {
		return nil
	}
	if err := n.SelectLeaf(t.name); err != nil {
		Echo(err.Error())
		return nil
	}
	return n.GetLeaf()
}

// DispatchLeafRequest は要求をこの型の Leaf に渡す。無ければ窓を分割して開く。
// tree.DispatchLeafRequest は f の結果を送り手に返さないので、エラーは受け手（Handle）が表示する。
func (t *LeafType) DispatchLeafRequest(destination, behavior string, flag tree.OpenerFlag, data any, f func(bool, error)) {
	l := t.Find()
	if l == nil && followOnly(data) {
		f(false, nil) // カーソルが当たっただけなら、窓を開いたり入れ替えたりしない
		return
	}
	if l == nil && t.Place != nil {
		var stop bool
		if l, stop = t.Place(); stop {
			f(false, nil)
			return
		}
	}
	if l == nil {
		l = t.Open()
	}
	if l == nil {
		Echo(i18n.T("ui.open.failed", "name", t.name))
		f(false, nil)
		return
	}
	handled, focus := t.handle(l, behavior, data)
	if focus {
		if tr := tree.TreeOfLeaf(l); tr != nil {
			tree.SetActiveTree(tr)
		}
	}
	f(handled, nil)
}

// Base は Leaf に共通の状態と tree.Leaf のメソッドの一部。
type Base struct {
	Type     tree.LeafType
	Run      Runner
	Keys     *keychord.RootNode
	Area     screen.Rect
	IsActive bool
	// OnText は割り当てのない文字キー（修飾キーなし）を受ける。nil なら捨てる。
	OnText func(s string)
	// Filter は絞り込みの入力。入力中はキーを窓の割り当てより先に受ける。
	Filter *FilterInput
	// Hints は窓の下端（モード行の下）のキー案内行に出す項目（nil なら案内行なし）。
	Hints func() []Hint
	// HintMinHeight は案内行を出す窓の最小の高さ（低い窓では出さない）。
	HintMinHeight int
	closed        bool
}

func (b *Base) LeafType() tree.LeafType            { return b.Type }
func (b *Base) Resize(r screen.Rect)               { b.Area = r }
func (b *Base) Kill(l tree.Leaf, _ bool) tree.Leaf { return l }
func (b *Base) Active(a bool) {
	b.IsActive = a
	if !a && b.Filter != nil {
		b.Filter.Stop() // ほかの窓に移ったら入力を抜ける
	}
}
func (b *Base) Init()        {}
func (b *Base) Closed() bool { return b.closed }

// Painter は案内行の上の、窓の中身（モード行まで）を描く領域。
func (b *Base) Painter() Painter { return Painter{S: Screen(), Area: b.Body()} }

// HintRows はキー案内行の行数（0 か 1）。
func (b *Base) HintRows() int {
	if b.Hints == nil || !KeyHintsShown() || b.Area.Height < b.HintMinHeight {
		return 0
	}
	return 1
}

// Body は案内行を除いた窓の領域。
func (b *Base) Body() screen.Rect {
	r := b.Area
	r.Height -= b.HintRows()
	return r
}

// DrawHints は案内行を描く（出さないときは何もしない）。
func (b *Base) DrawHints() {
	SweepTextViews() // 閉じた一覧のバッファを片付ける（メールの窓を描くたび）
	if b.HintRows() == 0 {
		return
	}
	Painter{S: Screen(), Area: b.Area}.HintRow(b.Area.Height-1, b.Hints())
}
func (b *Base) Go(work func(ctx context.Context) func()) { b.Run.Go(work) }

// WillClose は非同期の処理を取り消す。
func (b *Base) WillClose() {
	b.closed = true
	b.Run.Close()
}

// Drain は非同期処理の結果を反映する（UI ゴルーチン）。
func (b *Base) Drain() bool { return b.Run.Q.Drain() }

// DispatchKey はキーを Keys に渡す。先に非同期処理の結果を反映する。
func (b *Base) DispatchKey(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
	b.Drain()
	if b.Keys == nil {
		return "", keychord.DispatchNotFound
	}
	if b.Filter != nil && b.Filter.Editing && b.Filter.Dispatch(ev) {
		return "", keychord.DispatchExecuted
	}
	s, res := b.Keys.Dispatch(ev)
	if res == keychord.DispatchNotFound && b.OnText != nil &&
		ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt|tcell.ModMeta) == 0 {
		if str := ev.Str(); printable(str) {
			b.OnText(str)
			return s, keychord.DispatchExecuted
		}
	}
	return s, res
}

func printable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Subscribe は Core の変更通知を受け、on を UI ゴルーチンで呼ぶ。返す関数で止める
// （Leaf を閉じても止まる）。
func (b *Base) Subscribe(c mailcore.Core, f mailcore.EventFilter, on func(mailcore.Event)) (stop func()) {
	return b.Run.Subscribe(c, f, on)
}

// Subscribe は Core の変更通知を受け、on を UI ゴルーチンで呼ぶ。返す関数で止める
// （Close でも止まる）。
func (r *Runner) Subscribe(c mailcore.Core, f mailcore.EventFilter, on func(mailcore.Event)) (stop func()) {
	ch, cancel := c.Subscribe(f)
	ctx, done := context.WithCancel(r.Context())
	r.subs.Add(1)
	go func() {
		defer r.subs.Done()
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				r.Q.Run(func() {
					if ctx.Err() == nil {
						on(ev)
					}
				})
			}
		}
	}()
	return done
}

// OnEnv は mailenv の知らせ（設定の読み直し・案内）を受け、fn を UI ゴルーチンで呼ぶ
// （Leaf が閉じられたら外れる）。
func (r *Runner) OnEnv(fn func(mailenv.EnvEvent)) {
	ctx := r.Context()
	cancel := mailenv.Listen(func(ev mailenv.EnvEvent) {
		r.Q.Run(func() {
			if ctx.Err() == nil {
				fn(ev)
			}
		})
	})
	context.AfterFunc(ctx, cancel)
}

// Command は Ex コマンド（ESC x）1 つ。Run は UI ゴルーチンで呼ばれる。
type Command struct {
	N, D string
	Run  func(args []string) error
}

func (c Command) Name() string { return c.N }

// Description は説明（D がメッセージ ID ならその言語の文）。
func (c Command) Description() string { return i18n.T(c.D) }
func (c Command) Execute(_ context.Context, args []string) (bool, error) {
	return true, c.Run(args)
}

// Commands は []Command を []excommand.ExCommand にする。
func Commands(cs ...Command) []excommand.ExCommand {
	out := make([]excommand.ExCommand, len(cs))
	for i, c := range cs {
		out[i] = c
	}
	return out
}

// KeyErrors は割り当てに失敗したキー（テストで空であることを確かめる）。
var KeyErrors []error

// Bind は km.Bind(keys...).Do(fn) と同じ。失敗したら KeyErrors に入れる。
func Bind(km *keychord.RootNode, keys ...string) func(fn func()) {
	return func(fn func()) {
		if err := km.Bind(keys...).Do(fn); err != nil {
			KeyErrors = append(KeyErrors, err)
		}
	}
}

// EditorLeafName は ge の普通のエディタの LeafType の登録名。
const EditorLeafName = "editorleaf"

// OpenFileBeside は今の窓を分割して ge の普通のエディタ（editorleaf）の窓を作り、path を開いて
// 今の窓にする（line は 1 から数えた行。0 なら先頭）。閉じるのは ge と同じ C-x 0。
// readonly なら読み取り専用にする。
func OpenFileBeside(path string, line int, readonly bool) error {
	_, err := OpenFileBesideEditor(path, line, readonly)
	return err
}

// OpenFileBesideEditor は OpenFileBeside と同じで、開いた editorleaf を返す。
func OpenFileBesideEditor(path string, line int, readonly bool) (*editorleaf.Editorleaf, error) {
	a := tree.GetActiveTree()
	if a == nil {
		return nil, errors.New("there is no active window")
	}
	if a.Width >= a.Height*3 {
		a.SplitHorizontally()
	} else {
		a.SplitVertically()
	}
	n := tree.GetActiveTree().Sibling()
	if n == nil {
		return nil, errors.New("cannot split the window")
	}
	if err := n.SelectLeaf(EditorLeafName); err != nil {
		return nil, err
	}
	e, ok := n.GetLeaf().(*editorleaf.Editorleaf)
	if !ok {
		return nil, errors.New("the new window is not an editor")
	}
	if _, err := e.OpenFile(path); err != nil {
		return nil, err
	}
	if eb := e.EditBuffer(); eb != nil && readonly {
		eb.SetReadonly(true)
	}
	if line > 1 {
		e.SetRowsPos(editbuffer.RowsPos{RowIndex: line - 1})
	}
	tree.SetActiveTree(n)
	Wake()
	return e, nil
}
