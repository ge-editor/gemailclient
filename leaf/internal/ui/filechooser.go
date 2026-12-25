package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/gecore/manager"
	"github.com/ge-editor/gecore/popupmenu"
	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
)

// FileRequest はファイルを選ぶ入力の要求（ge の C-x C-f と同じ操作）。
type FileRequest struct {
	Prompt string
	// Initial は最初の入力（"~/doc/" のようなディレクトリ、保存なら "~/Downloads/a.pdf"）。
	Initial string
	// Save なら、まだ無いパスと、"/" で終わるディレクトリも選べる（保存先）。偽なら、ある
	// ファイルだけ（添付）。
	Save bool
	// Done は選んだパス（~ を展開した絶対パス）を受ける（UI ゴルーチン）。C-g では呼ばない。
	Done func(path string)
}

// AskFile はファイルを選ばせる。ge の C-x C-f（Find file）と同じく、ミニバッファにパスを打ち、
// そのディレクトリの中身を popupmenu に出して打った名前で絞り込む：
//
//	↑↓ C-n C-p   候補を選ぶ（ge の popupmenu）
//	Tab          選んだ候補で補完する（ディレクトリなら中に入る）
//	Enter        候補を選んでいればそれで補完し、打ったものと同じファイルなら決める。
//	             候補が無ければ打ったパスで決める（ディレクトリなら中に入る）
//	Alt+Enter    打ったパスで決める（候補があっても）
//	C-g          取り消す
//
// "~" はホームディレクトリ。ge の C-x C-f の部品は ge の main パッケージにあって使えないので、
// 同じ部品（editorleaf のミニバッファと gecore の popupmenu）で作る。テストなどで Prompt を
// 差し替えているときは Prompt.Ask を使う。
func AskFile(r FileRequest) {
	if _, ok := Prompt.(minibuffer); !ok {
		Prompt.Ask(r.Prompt, r.Initial, func(s string) {
			if s != "" {
				r.Done(AbsPath(s))
			}
		})
		return
	}
	mb := editorleaf.MinibufferManager()
	if mb.IsActive() {
		return
	}
	pm := manager.NewPopupmenuManager()
	var items []string
	last := "\x00"
	update := func() {
		b, _, _ := mb.GetBytes()
		text := string(b)
		if text == last {
			return // 文字が変わっていなければ（カーソルの移動など）一覧を出し直さない
		}
		last = text
		items = FileItems(text)
		pm.SetItems(items)
		pm.Active(len(items) > 0)
	}
	set := func(text string) {
		mb.SetString(text)
		mb.Editor().MoveCursorEndOfLine()
		update()
	}
	finish := func(path string) {
		pm.Close()
		mb.Close()
		r.Done(AbsPath(path))
	}
	typed := func() {
		b, _, _ := mb.GetBytes()
		text := strings.TrimSpace(string(b))
		if text == "" {
			return
		}
		st, err := os.Stat(AbsPath(text))
		switch {
		case err == nil && st.IsDir():
			if r.Save && strings.HasSuffix(text, "/") {
				finish(text) // 保存先のディレクトリ（呼び出し側が名前を足す）
				return
			}
			set(strings.TrimRight(text, "/") + "/")
		case err == nil:
			finish(text)
		case os.IsNotExist(err) && r.Save:
			finish(text)
		default:
			Echo(i18n.T("ui.file.missing", "path", text))
		}
	}
	accept := func(decide bool) {
		i, _ := pm.GetItem()
		if !pm.IsActive() || i < 0 || i >= len(items) {
			if decide {
				typed()
			}
			return
		}
		b, _, _ := mb.GetBytes()
		text := string(b)
		next := FileAccept(text, items[i])
		if next == text && decide {
			finish(text) // 選んだファイルが打ったものと同じ
			return
		}
		set(next)
	}
	pm.Start(popupmenu.NewSession([]string{}, nil))
	session := editorleaf.NewSession(r.Prompt, func(km *keychord.RootNode, e *editorleaf.Editorleaf) {
		BindLineEditing(km, e)
		km.Bind("Enter").Do(func() { accept(true) })
		km.Bind("Tab").Do(func() { accept(false) })
		km.Bind("Alt+Enter").Do(typed)
	})
	mb.Start(session, func(keychord.KeyDispatchTransition) { update() })
	set(r.Initial)
	Echo(i18n.T("ui.file.help"))
}

// AbsPath は打ったパスの "~" を展開して絶対パスにする。
func AbsPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		if strings.HasSuffix(p, "/") && abs != "/" {
			return abs + "/"
		}
		return abs
	}
	return p
}

// TildePath はホームの下のパスを "~/..." で書く（ミニバッファに出す形）。ディレクトリなら
// 末尾に "/" を付ける。
func TildePath(p string, dir bool) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			p = "~"
		} else if strings.HasPrefix(p, home+"/") {
			p = "~" + p[len(home):]
		}
	}
	if dir && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// splitTyped は打ったパスを、中身を出すディレクトリ（~ を展開）と、そこで打った名前に分ける。
func splitTyped(text string) (dir, name string) {
	d, n := filepath.Split(text)
	if text == "~" {
		d, n = "~/", ""
	}
	if d == "" {
		d = "."
	}
	return AbsPath(d), n
}

// FileItems は打ったパスの候補：そのディレクトリの中身のうち、打った名前で始まるもの、次に
// 名前を含むもの（大文字・小文字は区別しない）。ディレクトリは末尾に "/"。"." で始まるものは
// 名前を "." で始めたときだけ。候補が打った名前そのもの 1 つだけなら出さない。
func FileItems(text string) []string {
	dir, name := splitTyped(text)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	low := strings.ToLower(name)
	type cand struct {
		label string
		rank  int
		dir   bool
	}
	var cs []cand
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") && !strings.HasPrefix(name, ".") {
			continue
		}
		ln := strings.ToLower(n)
		rank := 0
		switch {
		case strings.HasPrefix(ln, low):
		case low != "" && !strings.HasPrefix(low, ".") && strings.Contains(ln, low):
			rank = 1
		default:
			continue
		}
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		label := n
		if isDir {
			label += "/"
		}
		cs = append(cs, cand{label, rank, isDir})
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].rank != cs[j].rank {
			return cs[i].rank < cs[j].rank
		}
		if cs[i].dir != cs[j].dir {
			return cs[i].dir
		}
		return cs[i].label < cs[j].label
	})
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.label
	}
	if len(out) == 1 && strings.TrimSuffix(out[0], "/") == name && !strings.HasSuffix(out[0], "/") {
		return nil
	}
	return out
}

// FileAccept は候補 item を選んだ後の入力：打ったパスのディレクトリの部分に item を付ける
// （ディレクトリなら "/" で終わり、その中身が次の候補になる）。
func FileAccept(text, item string) string {
	d, _ := filepath.Split(text)
	if text == "~" {
		d = "~/"
	}
	return d + item
}
