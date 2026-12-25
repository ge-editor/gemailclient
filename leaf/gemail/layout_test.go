package gemail

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/gecore/overlay"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/maildirleaf"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
)

var wsSeq atomic.Int32

// noOverlay は ge のミニバッファの代わり（何も表示しない）。
type noOverlay struct{}

func (noOverlay) RequiredHeight() int       { return 0 }
func (noOverlay) Resize(screen.Rect)        {}
func (noOverlay) Draw(context.Context) bool { return false }
func (noOverlay) IsActive() bool            { return false }

// setupTree は本物の tree（LeafTypes・RootTree・ワークスペース）でメールの窓を動かす準備をする。
// ワークスペースには RootTree "main"（本文の窓 1 つ）があり、それを表示している。
func setupTree(t *testing.T) (*leaftest.Env, *workspace.Workspace, *tree.RootTreeStruct) {
	t.Helper()
	e := leaftest.Setup(t, 120, 40)
	// 本物の ~/.local/state などを使わない
	t.Setenv("GEMAIL_STATE_DIR", e.StateDir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(e.StateDir, "xdg-state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(e.StateDir, "xdg-config"))
	e.Core.AddAccount("home", "自宅", "me@example.jp")
	oldTypes, oldRoots, oldDispatch := tree.LeafTypes, tree.RootTrees, ui.Dispatch
	tree.LeafTypes = tree.NewLeafTypes()
	tree.RootTrees = nil
	mailmode.Register()
	registerTypes(Options{Priority: 100})
	ui.Dispatch = tree.DispatchLeafRequest
	if m := overlay.OverlayManager(); m.Minibuffer == nil {
		m.SetMinibuffer(noOverlay{})
		m.SetTree(tree.CurrentRootOverlay{})
	}
	w, err := workspace.New(fmt.Sprintf("gemailtest%d", wsSeq.Add(1)), nil)
	if err != nil {
		t.Fatal(err)
	}
	lt, _ := tree.LeafTypes.GetLeafTypeByReginsterName(mailpreviewleaf.Name)
	main, err := w.NewRootTree("main", lt)
	if err != nil {
		t.Fatal(err)
	}
	if err := workspace.Switch(workspace.Entry{Workspace: w, RootTree: main}); err != nil {
		t.Fatal(err)
	}
	main.Root.Resize(screen.Rect{Width: 120, Height: 40})
	t.Cleanup(func() {
		tree.ForEachLeafAll(func(l tree.Leaf) bool { l.WillClose(); return true })
		for _, x := range workspace.All() { // メールのワークスペース（mail.ge-workspace）も
			x.Close()
		}
		unlockMailWorkspace()
		ui.WaitAll()
		tree.LeafTypes, tree.RootTrees, ui.Dispatch = oldTypes, oldRoots, oldDispatch
	})
	return e, w, main
}

func leafNames(rt *tree.RootTreeStruct) []string {
	var names []string
	rt.Root.ForEachLeaf(func(l tree.Leaf) bool { names = append(names, l.LeafType().Name()); return true })
	return names
}

func findRoot(w *workspace.Workspace, name string) *tree.RootTreeStruct {
	for _, rt := range w.RootTrees {
		if rt.Name == name {
			return rt
		}
	}
	return nil
}

// mailWS は開いているメール専用のワークスペース（mail.ge-workspace）。
func mailWS(t *testing.T) (*workspace.Workspace, string) {
	t.Helper()
	path, err := MailWorkspacePath()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range workspace.All() {
		if w.FilePath == path {
			return w, path
		}
	}
	return nil, path
}

func TestOpenMailRootTree(t *testing.T) {
	e, w, main := setupTree(t)
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	mw, path := mailWS(t)
	if mw == nil || mw == w || filepath.Dir(path) != e.StateDir || mw.Name != "gemail" {
		t.Fatalf("mail workspace %v (%s)", mw, path)
	}
	mail := findRoot(mw, RootTreeName)
	if mail == nil || tree.CurrentRootTree() != mail {
		t.Fatalf("not switched to mail: %v", tree.CurrentRootTree())
	}
	// エディタとしての ge のワークスペースには足さない
	if len(w.RootTrees) != 1 || findRoot(w, RootTreeName) != nil {
		t.Errorf("editor workspace changed: %d root trees", len(w.RootTrees))
	}
	want := fmt.Sprint([]string{maildirleaf.Name, maillistleaf.Name, mailpreviewleaf.Name})
	if got := fmt.Sprint(leafNames(mail)); got != want {
		t.Errorf("mail layout %s, want %s", got, want)
	}
	if got := fmt.Sprint(leafNames(main)); got != fmt.Sprint([]string{mailpreviewleaf.Name}) {
		t.Errorf("main changed: %s", got)
	}
	// エディタの画面に戻ってから、もう一度 ESC x mail：作り直さずに切り替えるだけ
	if err := workspace.Switch(workspace.Entry{Workspace: w, RootTree: main}); err != nil {
		t.Fatal(err)
	}
	nws := len(workspace.All())
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	if tree.CurrentRootTree() != mail || len(mw.RootTrees) != 1 || len(workspace.All()) != nws || fmt.Sprint(leafNames(mail)) != want {
		t.Errorf("reuse: current %v roots %d workspaces %d layout %v", tree.CurrentRootTree().Name, len(mw.RootTrees), len(workspace.All()), leafNames(mail))
	}
	// 一覧の窓を閉じてしまったときは、今の窓に並べ直す
	var list tree.Leaf
	mail.Root.ForEachLeaf(func(l tree.Leaf) bool {
		if l.LeafType().Name() == maillistleaf.Name {
			list = l
			return false
		}
		return true
	})
	tr := tree.TreeOfLeaf(list)
	tree.SetActiveTree(tr)
	tr.DeleteWindow()
	if hasLeaf(mail, maillistleaf.Name) {
		t.Fatalf("list not deleted: %v", leafNames(mail))
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	if !hasLeaf(mail, maillistleaf.Name) {
		t.Errorf("not laid out again: %v", leafNames(mail))
	}
}

// mail.ge-workspace は ge の自動保存と同じ仕組みで書かれ、次の ESC x mail（別のプロセス）で読み直す。
func TestMailRootTreeRestored(t *testing.T) {
	_, _, _ = setupTree(t)
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	mw, path := mailWS(t)
	if err := workspace.SaveFile(mw, path); err != nil { // ge の自動保存が書くのと同じ
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("mail workspace file %v %v", st, err)
	}
	mw.Close() // 終えたのと同じ
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	mw2, _ := mailWS(t)
	if mw2 == nil || mw2 == mw {
		t.Fatalf("not loaded again")
	}
	mail := findRoot(mw2, RootTreeName)
	want := fmt.Sprint([]string{maildirleaf.Name, maillistleaf.Name, mailpreviewleaf.Name})
	if mail == nil || fmt.Sprint(leafNames(mail)) != want || tree.CurrentRootTree() != mail {
		t.Errorf("restored layout %v", mail)
	}
}

// ほかのプロセスが mail.ge-workspace のロックを持っていれば、そのファイルは使わず一時のファイルに書く。
func TestMailWorkspaceBusy(t *testing.T) {
	e, _, _ := setupTree(t)
	path := filepath.Join(e.StateDir, MailWorkspaceFile())
	os.WriteFile(path, []byte("{}"), 0o600)
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// 別のファイル記述（flock はファイル記述ごと）でロックしておく＝ほかのプロセス
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	cur := workspace.Of(tree.CurrentRootTree())
	if cur == nil || cur.Name != Name() || filepath.Base(filepath.Dir(filepath.Dir(cur.FilePath))) != "workspace-tmp" {
		t.Fatalf("workspace %+v", cur)
	}
	if !strings.Contains(e.LastEcho(), "保存しません") {
		t.Errorf("echo %q", e.LastEcho())
	}
	if b, _ := os.ReadFile(path); string(b) != "{}" {
		t.Errorf("mail.ge-workspace changed: %s", b)
	}
	// 2 回目は同じ一時のワークスペースに切り替えるだけ
	nws := len(workspace.All())
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	if len(workspace.All()) != nws {
		t.Errorf("workspaces %d", len(workspace.All()))
	}
}

// ワークスペースから戻したとき、メモリ上のバッファ（原文など）を見せていた窓は、本文の窓の古い
// ファイルを見せる ge のエディタとして戻る。本文の窓を最初に描くときに閉じる（後からは閉じない）。
func TestStrayEditorClosed(t *testing.T) {
	_, _, _ = setupTree(t)
	if err := tree.LeafTypes.Register(func() tree.LeafType { return editorleaf.NewLeafType(nil) }, 0, ui.EditorLeafName); err != nil {
		t.Fatal(err)
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	mail := tree.CurrentRootTree()
	var prev *mailpreviewleaf.Leaf
	mail.Root.ForEachLeaf(func(l tree.Leaf) bool {
		if p, ok := l.(*mailpreviewleaf.Leaf); ok {
			prev = p
		}
		return true
	})
	file := prev.EditBuffer().GetPath() // まだ描いていない（戻した直後と同じ）
	if file == "" {
		t.Fatal("no preview file")
	}
	var listLeaf tree.Leaf
	mail.Root.ForEachLeaf(func(l tree.Leaf) bool {
		if _, ok := l.(*maillistleaf.Leaf); ok {
			listLeaf = l
		}
		return true
	})
	tree.SetActiveTree(tree.TreeOfLeaf(listLeaf))
	stray := func(active bool) {
		t.Helper()
		ed, _, err := splitEditorForTest()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ed.OpenFile(file); err != nil {
			t.Fatal(err)
		}
		if !active {
			tree.SetActiveTree(tree.TreeOfLeaf(listLeaf))
		}
	}
	stray(true) // 終えたときの今の窓が原文の窓でも閉じる
	if n := len(leafNames(mail)); n != 4 {
		t.Fatalf("layout %v", leafNames(mail))
	}
	if !prev.Draw(context.Background()) {
		t.Error("draw not restarted")
	}
	if got := fmt.Sprint(leafNames(mail)); got != fmt.Sprint([]string{maildirleaf.Name, maillistleaf.Name, mailpreviewleaf.Name}) {
		t.Errorf("stray editor not closed: %s", got)
	}
	if _, ok := tree.GetActiveTree().GetLeaf().(*editorleaf.Editorleaf); ok {
		t.Errorf("active is the closed editor")
	}
	prev.Draw(context.Background())
	// 後から利用者が C-x b で本文のファイルを見ても閉じない
	stray(false)
	prev.Draw(context.Background())
	if n := len(leafNames(mail)); n != 4 {
		t.Errorf("active editor closed: %v", leafNames(mail))
	}
}

// splitEditorForTest は今の窓を分けて ge のエディタの窓を作る。
func splitEditorForTest() (*editorleaf.Editorleaf, *tree.Tree, error) {
	a := tree.GetActiveTree()
	a.SplitVertically()
	n := tree.GetActiveTree().Sibling()
	if err := n.SelectLeaf(ui.EditorLeafName); err != nil {
		return nil, nil, err
	}
	tree.SetActiveTree(n)
	return n.GetLeaf().(*editorleaf.Editorleaf), n, nil
}

// 初めてのメールの画面：メールボックス | 一覧 | 本文 の 3 列で、比率は gemail.ge-workspace に合わせたもの。
func TestOpenLayoutRatios(t *testing.T) {
	for _, width := range []int{120, 200, 80} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			setupTree(t)
			if err := OpenMail(); err != nil {
				t.Fatal(err)
			}
			rt := tree.CurrentRootTree()
			rt.Root.Resize(screen.Rect{Width: width, Height: 40})
			n, err := rt.Root.MarshalLayoutWithActive(tree.GetActiveTree())
			if err != nil {
				t.Fatal(err)
			}
			if n.Type != "split" || n.Direction != "horizontal" || len(n.Children) != 2 ||
				n.Children[0].LeafType != maildirleaf.Name || n.Children[1].Type != "split" || n.Children[1].Direction != "horizontal" {
				t.Fatalf("layout %+v", n)
			}
			r := n.Children[1]
			if r.Children[0].LeafType != maillistleaf.Name || !r.Children[0].Active || r.Children[1].LeafType != mailpreviewleaf.Name {
				t.Errorf("right %+v %+v", r.Children[0], r.Children[1])
			}
			// 比率は 1 桁の丸めの分だけずれてよい
			if d := float64(n.Ratio) - layoutDirsRatio; d > 0.02 || d < -0.02 {
				t.Errorf("dirs ratio %v", n.Ratio)
			}
			if d := float64(r.Ratio) - layoutListRatio; d > 0.02 || d < -0.02 {
				t.Errorf("list ratio %v", r.Ratio)
			}
		})
	}
}
