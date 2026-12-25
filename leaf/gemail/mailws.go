package gemail

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/utils"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

// メールの画面は、ge の既定のワークスペース（エディタとしての ge の default）には足さず、メールの
// 名前 N の状態ディレクトリの N.ge-workspace という専用のワークスペース（名前も N）に置く。ESC x mail
// はそれを開くか、開いていれば切り替える。ge の自動保存（5 秒ごと・終了のとき）がそのファイルに書く。
//
// 同じ名前の gemail（ge から ESC x mail したものを含む）が同時に 2 つ動いたときは、先に
// N.ge-workspace のロック（N.ge-workspace.lock の flock）を取った方だけがそのファイルを使う。
// もう一方のメールの画面は一時のファイル（状態ディレクトリの workspace-tmp/）に書き、
// N.ge-workspace は書き換えない。

// MailWorkspaceFile は今の名前のワークスペースのファイル名（状態ディレクトリに置く）。
func MailWorkspaceFile() string { return Name() + workspace.FileExt }

// MailWorkspacePath は今の名前のワークスペースのファイル。
func MailWorkspacePath() (string, error) {
	sd := StateDir
	if f := mailenvStateDir(); f != nil {
		sd = f // Register が入れる（テストでは一時ディレクトリ）
	}
	dir, err := sd()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, MailWorkspaceFile()), nil
}

// wsLock はこのプロセスが持っている mail.ge-workspace のロック（プロセスが終わるまで持つ）。
var wsLock struct {
	sync.Mutex
	path string
	f    *os.File
}

// lockMailWorkspace は path のロックを取る。このプロセスが既に持っていれば true。ほかのプロセスが
// 持っていれば false。
func lockMailWorkspace(path string) bool {
	wsLock.Lock()
	defer wsLock.Unlock()
	if wsLock.f != nil && wsLock.path == path {
		return true
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return false
	}
	if wsLock.f != nil {
		wsLock.f.Close() // 前の状態ディレクトリのもの（テストで変えたとき）
	}
	wsLock.path, wsLock.f = path, f
	return true
}

// unlockMailWorkspace はロックを放す（テスト用）。
func unlockMailWorkspace() {
	wsLock.Lock()
	defer wsLock.Unlock()
	if wsLock.f != nil {
		wsLock.f.Close()
		wsLock.path, wsLock.f = "", nil
	}
}

// tmpWorkspaceAge より前に変わったきりの一時のワークスペース（前に動いていたプロセスのもの）は消す。
const tmpWorkspaceAge = 12 * time.Hour

// mailWorkspace はメールの画面を置くワークスペースを返す。開いていればそれ、無ければ読むか作る。
func mailWorkspace() (*workspace.Workspace, error) {
	path, err := MailWorkspacePath()
	if err != nil {
		return nil, err
	}
	tmpDir := tmpWorkspaceDir(path)
	for _, w := range workspace.All() {
		if isMailWorkspace(w, path, tmpDir) {
			return w, nil
		}
	}
	if !lockMailWorkspace(path) {
		// ほかの gemail が使っている：保存しない（一時のファイルに書く）メールの画面
		sweepTmpWorkspaces(tmpDir)
		dir := filepath.Join(tmpDir, fmt.Sprintf("%d-%s", os.Getpid(), randomHex(4)))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		w, err := newMailWorkspace(filepath.Join(dir, MailWorkspaceFile()))
		if err == nil {
			ui.Echo(i18n.T("gemail.mailws.busy", "path", ui.TildePath(path, false)))
		}
		return w, err
	}
	if _, err := os.Stat(path); err == nil {
		w, err := workspace.LoadFile(path)
		if err == nil {
			workspace.MarkSaved(w) // 読んだばかり：変わるまで書かない
			return w, nil
		}
		// 壊れたファイルは脇に置いて作り直す（中身は消さない）
		aside := fmt.Sprintf("%s.broken-%s", path, time.Now().Format("20060102-150405"))
		gelog.Error("gemail: mail workspace", "path", path, "err", err)
		if rerr := os.Rename(path, aside); rerr != nil {
			return nil, err
		}
		ui.Echo(i18n.T("gemail.mailws.broken", "path", ui.TildePath(aside, false)))
	}
	return newMailWorkspace(path)
}

// tmpWorkspaceDir は、ほかのプロセスが path を使っているときの一時のワークスペースを置く場所。
func tmpWorkspaceDir(path string) string { return filepath.Join(filepath.Dir(path), "workspace-tmp") }

// isMailWorkspace は w が今の名前のメールのワークスペース（path か、このプロセスの一時のもの）なら true。
func isMailWorkspace(w *workspace.Workspace, path, tmpDir string) bool {
	if w.FilePath == "" {
		return false
	}
	if w.FilePath == path || utils.IsSameFile(w.FilePath, path) {
		return true
	}
	return filepath.Dir(filepath.Dir(w.FilePath)) == tmpDir && filepath.Base(w.FilePath) == filepath.Base(path)
}

// newMailWorkspace はファイル path のワークスペースを新しく作る（ファイルは次の自動保存で書く）。
func newMailWorkspace(path string) (*workspace.Workspace, error) {
	w, err := workspace.New(Name(), nil)
	if err != nil {
		// 同じ名前のワークスペースがある：仮の名前で作り、SetFile でファイルの名前にする
		if w, err = workspace.New(Name()+"-"+randomHex(3), nil); err != nil {
			return nil, err
		}
	}
	if err := w.SetFile(path); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// sweepTmpWorkspaces は古い一時のワークスペースを消す。
func sweepTmpWorkspaces(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > tmpWorkspaceAge {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// mailRootTree は w の RootTree "mail"（無ければ作る）。
func mailRootTree(w *workspace.Workspace, lt tree.LeafType) (*tree.RootTreeStruct, error) {
	for _, r := range w.RootTrees {
		if r.Name == RootTreeName {
			return r, nil
		}
	}
	return w.NewRootTree(RootTreeName, lt)
}

func mailenvStateDir() func() (string, error)     { return mailenv.StateDir }
func setMailenvStateDir(f func() (string, error)) { mailenv.StateDir = f }
