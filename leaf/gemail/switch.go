package gemail

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

// commandArg は ESC x の入力（「mail work」のように名前ごと来る）から引数を取り出す。
func commandArg(args []string, name string) string {
	q := strings.TrimSpace(strings.Join(args, " "))
	if rest, ok := strings.CutPrefix(q, name); ok && (rest == "" || rest[0] == ' ') {
		q = strings.TrimSpace(rest)
	}
	return q
}

// OpenMailNamed は ESC x mail [名前]。名前が無いか今の名前なら OpenMail。違う名前なら、今の名前の
// メールの画面を保存して閉じ、接続を切ってから、その名前のメールの画面を開く（確かめてから）。
func OpenMailNamed(n string) error {
	n, changed := NormalizeName(n)
	if changed && n != "" && ValidateName(n) == nil {
		ui.Echo(i18n.T("gemail.name.lower", "name", n))
	}
	if n == "" || n == Name() {
		return OpenMail()
	}
	if err := ValidateName(n); err != nil {
		return err
	}
	if openMailWorkspace() == nil && mailenv.Current() == nil {
		return switchName(n) // 今の名前は使っていない：聞かずに替える
	}
	ui.Prompt.Confirm(i18n.T("gemail.name.confirm", "from", Name(), "to", n), func() {
		if err := switchName(n); err != nil {
			ui.ShowError(i18n.T("gemail.name.op"), err)
		}
	})
	return nil
}

// AskMailName は ESC x mail-switch：メールの名前を聞いて（Tab で使ったことのある名前を補完）切り替える。
func AskMailName() {
	ui.AskChoice(i18n.T("gemail.name.prompt", "name", Name()), "", KnownNames(), false, func(s string) {
		if s = strings.TrimSpace(s); s == "" {
			return
		}
		if err := OpenMailNamed(s); err != nil {
			ui.ShowError(i18n.T("gemail.name.op"), err)
		}
	})
}

// openMailWorkspace は開いている今の名前のメールのワークスペース（無ければ nil）。
func openMailWorkspace() *workspace.Workspace {
	path, err := MailWorkspacePath()
	if err != nil {
		return nil
	}
	tmpDir := tmpWorkspaceDir(path)
	for _, w := range workspace.All() {
		if isMailWorkspace(w, path, tmpDir) {
			return w
		}
	}
	return nil
}

// switchName は名前を n に替えて、その名前のメールの画面を開く。前の名前の画面はファイルに書いてから
// 閉じる（最後のワークスペースは閉じられないので、新しい画面を開いた後で閉じる）。
func switchName(n string) error {
	old := openMailWorkspace()
	if old != nil && old.FilePath != "" {
		if err := workspace.SaveFile(old, old.FilePath); err != nil {
			return err
		}
	}
	prev := Name()
	if err := mailenv.Shutdown(); err != nil {
		mailLogf("switch %s -> %s: closing: %v", prev, n, err)
	}
	unlockMailWorkspace()
	if err := setName(n); err != nil {
		return err
	}
	if err := writeLastName(n); err != nil { // 次の起動はこの名前で
		mailLogf("switch %s -> %s: recording the name: %v", prev, n, err)
	}
	if err := OpenMail(); err != nil {
		return err
	}
	if old != nil && workspace.Of(tree.CurrentRootTree()) != old {
		if err := old.Close(); err != nil {
			mailLogf("switch %s -> %s: closing the workspace: %v", prev, n, err)
		}
	}
	ui.Echo(i18n.T("gemail.name.switched", "name", n))
	return nil
}

// mailLogf は今の名前の状態ディレクトリの gemail.log に 1 行書く（Env を作る前でも使える）。
func mailLogf(format string, a ...any) {
	dir, err := StateDir()
	if err != nil {
		return
	}
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "gemail.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	log.New(f, "gemail: ", log.LstdFlags).Output(2, fmt.Sprintf(format, a...))
}
