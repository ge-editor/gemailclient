// Package mailedit は本文の窓・作成の窓に共通の部品：editorleaf を包んだ窓。
//
// 窓（Pane）は *editorleaf.Editorleaf を埋め込み、ge の editorleaf と同じ表示・編集・
// キー割り当て（ge から EditorKeys で受け取ったもの）に、メール用のキーを足したもの。
// 埋め込んでいるだけで *editorleaf.Editorleaf そのものではないので、ge のエクスプローラー
// などの「ファイルを開く」要求（editorleaf の DispatchLeafRequest）はこの窓には届かない。
//
// 非同期の処理（Core の呼び出し）は ui.Runner で行い、結果は Draw と DispatchKey の頭で
// 反映する。表示するファイルは状態ディレクトリの下に置く（本文は 0444、作成中は 0600）。
package mailedit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/ge-editor/gecore/screen"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

// EditorKeys は ge の editorleaf のキー割り当て（ge の KeysetEditorleaf）。gemail.Register が
// 設定する。nil ならメール用のキーだけになる（テスト）。
var EditorKeys editorleaf.EditorKeymapBinder

var (
	innerMu   sync.Mutex
	innerType *editorleaf.LeafType
	innerBind func(km *keychord.RootNode, e *editorleaf.Editorleaf)
)

// newEditor は ge のキー割り当てに bind のキーを足した editorleaf を作る（UI ゴルーチン）。
func newEditor(bind func(km *keychord.RootNode, e *editorleaf.Editorleaf)) *editorleaf.Editorleaf {
	innerMu.Lock()
	defer innerMu.Unlock()
	if innerType == nil {
		innerType = editorleaf.NewLeafType(func(km *keychord.RootNode, e *editorleaf.Editorleaf) {
			if EditorKeys != nil {
				EditorKeys(km, e)
			}
			if innerBind != nil {
				innerBind(km, e) // 後から割り当てたキーが勝つ
			}
		})
		innerType.SetRegisteredName("editorleaf")
	}
	ensureBuffer()
	innerBind = bind
	defer func() { innerBind = nil }()
	return innerType.NewLeaf().(*editorleaf.Editorleaf)
}

// Pane は editorleaf を包んだ窓。
type Pane struct {
	*editorleaf.Editorleaf
	Type tree.LeafType
	Run  ui.Runner
	// BeforeDraw は描く前に呼ぶ（UI ゴルーチン、非同期の結果を反映した後）。
	BeforeDraw func()
	// Extra は Leaf の Ex コマンド（editorleaf のものに足す）。
	Extra func() []excommand.ExCommand
	// Ext は ShowText が作るファイルの拡張子（既定 ".txt"）。拡張子で ge の言語モードが決まる。
	Ext string
	// Hints は窓の下端（editorleaf のモード行の下）のキー案内行の項目（nil なら案内行なし）。
	Hints func() []ui.Hint

	area   screen.Rect // ge が渡した窓の領域（案内行を含む）
	hinted bool        // 案内行を出している（editorleaf には 1 行低い領域を渡している）

	dir    string // この窓のファイルを置くディレクトリ
	seq    int
	closed bool
	drawn  bool // 一度描いたら true（戻した直後の窓の片付けは最初の描画だけ）
}

// NewPane は窓を作る。sub は状態ディレクトリの下の、窓ごとのディレクトリを作る場所
// （"preview" など）。bind はメール用のキーを割り当てる。
func NewPane(t tree.LeafType, sub string, bind func(km *keychord.RootNode)) *Pane {
	p := &Pane{Type: t}
	p.Editorleaf = newEditor(func(km *keychord.RootNode, _ *editorleaf.Editorleaf) {
		if bind != nil {
			bind(km)
		}
	})
	if base, err := mailenv.Dir(sub); err == nil {
		cleanStale(base)
		p.dir = filepath.Join(base, fmt.Sprintf("%d-%s", os.Getpid(), randomHex(4)))
	}
	return p
}

// staleAge より前に変わったきりの窓のディレクトリ（前に動いていた gemail のもの）は消す。
const staleAge = 12 * time.Hour

var cleaned sync.Map

func cleanStale(base string) {
	if _, done := cleaned.LoadOrStore(base, true); done {
		return
	}
	mine := fmt.Sprintf("%d-", os.Getpid())
	ents, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), mine) || !strings.Contains(e.Name(), "-") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleAge {
			removeAll(filepath.Join(base, e.Name()))
		}
	}
}

// removeAll は読み取り専用のファイルを含むディレクトリを消す。
func removeAll(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- tree.Leaf（editorleaf のものを包む） ----

func (p *Pane) LeafType() tree.LeafType { return p.Type }

// hintMinHeight は案内行を出す窓の最小の高さ（案内行・本文 2 行・モード行）。
const hintMinHeight = 4

func (p *Pane) wantHints() bool {
	return p.Hints != nil && ui.KeyHintsShown() && p.area.Height >= hintMinHeight
}

// Resize は案内行の分を除いた領域を editorleaf に渡す。
func (p *Pane) Resize(r screen.Rect) {
	p.area = r
	p.hinted = p.wantHints()
	if p.hinted {
		r.Height--
	}
	p.Editorleaf.Resize(r)
}

// Draw は非同期処理の結果を反映してから、案内行と editorleaf を描く。
func (p *Pane) Draw(ctx context.Context) bool {
	first := !p.drawn
	p.drawn = true
	if first && p.dropStrayEditors() {
		// 窓の木を変えたので、この描画はやめて描き直す（木をたどっている途中なので、true を返せば
		// ge の Tree.Draw は残りの窓をたどらずに戻る）
		ui.Wake()
		return true
	}
	p.Run.Q.Drain()
	ui.SweepTextViews() // 閉じた一覧のバッファを片付ける
	if p.BeforeDraw != nil {
		p.BeforeDraw()
	}
	if p.wantHints() != p.hinted { // ESC x mail-key-hints で切り替えた
		p.Resize(p.area)
	}
	if p.hinted {
		ui.Painter{S: ui.Screen(), Area: p.area}.HintRow(p.area.Height-1, p.Hints())
	}
	return p.Editorleaf.Draw(ctx)
}

// dropStrayEditors は、この窓のファイル（p.dir の下）を見せている ge の普通のエディタの窓を閉じる。
// ワークスペースから戻すと、メモリ上のバッファ（原文 *原文: …* など）を見せていた窓は、ge の
// editorleaf がパスを保存しないので、バッファの一覧の最初のもの、つまり本文の窓の古いファイルを
// 見せる窓として戻り、「読み込み中…」の本文の窓のように見える。戻した直後（この窓の最初の描画）
// だけ見るので、後で利用者が C-x b で選んだものは閉じない。閉じたら true。
func (p *Pane) dropStrayEditors() bool {
	if p.dir == "" {
		return false
	}
	rt := tree.CurrentRootTree() // 描いているのは今の画面
	if rt == nil || rt.Root == nil {
		return false
	}
	prefix := p.dir + string(filepath.Separator)
	var stray []*editorleaf.Editorleaf
	rt.Root.ForEachLeaf(func(l tree.Leaf) bool {
		if e, ok := l.(*editorleaf.Editorleaf); ok && e.EditBuffer() != nil && strings.HasPrefix(e.EditBuffer().GetPath(), prefix) {
			stray = append(stray, e)
		}
		return true
	})
	if len(stray) == 0 {
		return false
	}
	active := tree.GetActiveTree()
	var activeLeaf tree.Leaf
	if active != nil {
		activeLeaf = active.GetLeaf()
	}
	closed := false
	for _, e := range stray {
		t := tree.TreeOfLeaf(e)
		if t == nil {
			continue
		}
		tree.SetActiveTree(t)
		t.DeleteWindow()
		closed = true
	}
	if closed && activeLeaf != nil { // 今の窓が残っていればそこに戻す（閉じたなら DeleteWindow が選んだ窓）
		if t := tree.TreeOfLeaf(activeLeaf); t != nil {
			tree.SetActiveTree(t)
		}
	}
	return closed
}

// DispatchKey は非同期処理の結果を反映してからキーを渡す。
func (p *Pane) DispatchKey(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
	p.Run.Q.Drain()
	return p.Editorleaf.DispatchKey(ev)
}

// WillClose は非同期の処理を取り消し、この窓のファイルを消す。
func (p *Pane) WillClose() {
	p.closed = true
	p.Run.Close()
	p.Editorleaf.WillClose()
}

// Closed は WillClose の後なら true。
func (p *Pane) Closed() bool { return p.closed }

// Commands は editorleaf の Ex コマンドに Extra を足す。
func (p *Pane) Commands() []excommand.ExCommand {
	cs := p.Editorleaf.Commands()
	if p.Extra != nil {
		cs = append(cs, p.Extra()...)
	}
	return cs
}

// Go は work を別のゴルーチンで実行し、返した関数を UI ゴルーチンで実行する。
func (p *Pane) Go(work func(ctx context.Context) func()) { p.Run.Go(work) }

// ---- ファイル ----

// Dir はこの窓のファイルを置くディレクトリ（作れなかったら空）。
func (p *Pane) Dir() string { return p.dir }

// ShowText は text を読み取り専用のファイル（0444）にして表示する。name はファイル名の
// 元（モード行に出る）。前に ShowText で表示したファイルとそのバッファは片付ける。
func (p *Pane) ShowText(name, text string) error {
	if p.dir == "" {
		return fmt.Errorf("gemail: no state directory for the pane")
	}
	p.seq++
	dir := filepath.Join(p.dir, fmt.Sprint(p.seq))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ext := p.Ext
	if ext == "" {
		ext = ".txt"
	}
	path := filepath.Join(dir, FileName(name, ext))
	if err := writeFile(path, []byte(text), 0o444); err != nil {
		return err
	}
	old := p.EditBuffer()
	oldPath := ""
	if old != nil {
		oldPath = old.GetPath()
	}
	if _, err := p.OpenFile(path); err != nil {
		return err
	}
	if eb := p.EditBuffer(); eb != nil {
		eb.SetReadonly(true)
		eb.SetDiskWatch(false)
	}
	if oldPath != "" && strings.HasPrefix(oldPath, p.dir+string(filepath.Separator)) {
		Release(old)
		removeAll(filepath.Dir(oldPath))
	}
	return nil
}

// Cleanup は窓のディレクトリを消し、そこにあるファイルのバッファを片付ける（窓を閉じるとき）。
func (p *Pane) Cleanup() {
	if p.dir == "" {
		return
	}
	if eb := p.EditBuffer(); eb != nil && strings.HasPrefix(eb.GetPath(), p.dir+string(filepath.Separator)) {
		Release(eb)
	}
	removeAll(p.dir)
}

// Release はバッファを ge のバッファの一覧から外す。他の窓が表示していれば外さない。
func Release(eb *editbuffer.EditBuffer) {
	if eb == nil || editorleaf.BufferSets == nil {
		return
	}
	type shower interface {
		EditBuffer() *editbuffer.EditBuffer
	}
	shown := false
	tree.ForEachLeafAll(func(l tree.Leaf) bool {
		if s, ok := l.(shower); ok && s.EditBuffer() == eb {
			shown = true
			return false
		}
		return true
	})
	if !shown {
		editorleaf.BufferSets.RemoveByBufferFile(eb)
		ensureBuffer()
	}
}

// ensureBuffer は ge のバッファの一覧を空にしない（editorleaf は新しい窓に一覧の最初の
// バッファを表示するので、空だと作れない）。
func ensureBuffer() {
	if bs := editorleaf.BufferSets; bs != nil && len(*bs) == 0 {
		_, _ = bs.NewUnnamed()
	}
}

// writeFile は一時ファイルに書いてから名前を変える（perm は最後に付ける）。
func writeFile(path string, b []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".gemail-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// WriteFile は path に書く（一時ファイルから名前を変える）。
func WriteFile(path string, b []byte, perm os.FileMode) error { return writeFile(path, b, perm) }

// FileName は name をファイル名に使える形にして ext を付ける（長ければ切る）。
func FileName(name, ext string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f:
			return -1
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimLeft(name, ".")
	const maxRunes = 40
	if utf8.RuneCountInString(name) > maxRunes {
		name = string([]rune(name)[:maxRunes])
	}
	if name == "" {
		name = "mail"
	}
	return name + ext
}

// Lines は今のバッファの行（改行を除く）。
func (p *Pane) Lines() []string {
	b, _, err := p.GetBytes()
	if err != nil {
		return nil
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// Text は今のバッファの中身。
func (p *Pane) Text() string {
	b, _, err := p.GetBytes()
	if err != nil {
		return ""
	}
	return string(b)
}

// GotoLine はカーソルを row 行目（0 から）の col バイト目に移す。
func (p *Pane) GotoLine(row, col int) {
	p.SetRowsPos(editbuffer.RowsPos{RowIndex: row, ColIndex: col})
}
