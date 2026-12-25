package gemail

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gecore/workspace"
)

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"gemail", "work", "a-b_c", "mail2"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "ge", "GE", "default", "Default", "Mail2", "a/b", "a.b", "..", "メール", "a b"} {
		if ValidateName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if n, ch := NormalizeName(" Work "); n != "work" || !ch {
		t.Errorf("normalize %q %v", n, ch)
	}
	if n, ch := NormalizeName("work"); n != "work" || ch {
		t.Errorf("normalize %q %v", n, ch)
	}
	// GEMAIL_NAME も小文字にそろえる
	t.Setenv(NameEnv, "Work")
	curName.Lock()
	curName.name = ""
	curName.Unlock()
	t.Cleanup(func() { setName(DefaultName) })
	if Name() != "work" {
		t.Errorf("env name %q", Name())
	}
}

// 名前で設定・状態・アドレス帳・画面の場所が決まる（実行ファイル名に依らない）。
func TestPathsByName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEMAIL_CONFIG", "")
	t.Setenv("GEMAIL_STATE_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Cleanup(func() { setName(DefaultName) })
	for _, n := range []string{"gemail", "work"} {
		if err := setName(n); err != nil {
			t.Fatal(err)
		}
		if got := ConfigPath(); got != filepath.Join(dir, "config", n, "accounts.toml") {
			t.Errorf("%s: config %s", n, got)
		}
		if got, _ := StateDir(); got != filepath.Join(dir, "state", n) {
			t.Errorf("%s: state %s", n, got)
		}
		if got, _ := ContactsDefault(); got != filepath.Join(dir, "data", n, "contacts") {
			t.Errorf("%s: contacts %s", n, got)
		}
		old := mailenvStateDirForTest(t)
		if got, _ := MailWorkspacePath(); got != filepath.Join(dir, "state", n, n+".ge-workspace") {
			t.Errorf("%s: workspace %s", n, got)
		}
		old()
	}
	// 上書き
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	if got, _ := StateDir(); got != filepath.Join(dir, "st") {
		t.Errorf("override %s", got)
	}
	// 使ったことのある名前
	os.MkdirAll(filepath.Join(dir, "config", "home2"), 0o700)
	os.WriteFile(filepath.Join(dir, "config", "home2", "accounts.toml"), nil, 0o600)
	os.MkdirAll(filepath.Join(dir, "state", "old"), 0o700)
	os.WriteFile(filepath.Join(dir, "state", "old", "old.ge-workspace"), nil, 0o600)
	os.MkdirAll(filepath.Join(dir, "config", "ge"), 0o700) // ge 本体のもの
	os.WriteFile(filepath.Join(dir, "config", "ge", "accounts.toml"), nil, 0o600)
	if got := fmt.Sprint(KnownNames()); got != "[home2 old work]" {
		t.Errorf("known %s", got)
	}
}

// ESC x mail 名前：今の名前の画面を保存して閉じ、その名前の画面を開く。
func TestOpenMailNamed(t *testing.T) {
	e, w, _ := setupTree(t)
	t.Cleanup(func() { setName(DefaultName) })
	if err := OpenMailNamed(""); err != nil {
		t.Fatal(err)
	}
	gw := workspace.Of(tree.CurrentRootTree())
	gpath := gw.FilePath
	if gw.Name != "gemail" {
		t.Fatalf("workspace %s", gw.Name)
	}
	if err := OpenMailNamed("ge"); err == nil {
		t.Error("ge accepted")
	}
	e.Prompt.Yes = false
	if err := OpenMailNamed("work"); err != nil {
		t.Fatal(err)
	}
	if Name() != "gemail" || !strings.Contains(e.Prompt.Asked[len(e.Prompt.Asked)-1], "gemail から work に替えますか") {
		t.Fatalf("name %s asked %v", Name(), e.Prompt.Asked)
	}
	e.Prompt.Yes = true
	if err := OpenMailNamed("Work"); err != nil { // 小文字にそろえる
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.Echoes(), "\n"), "小文字にそろえて work として扱います") {
		t.Errorf("echoes %q", e.Echoes())
	}
	if err := OpenMailNamed("work"); err != nil {
		t.Fatal(err)
	}
	cur := workspace.Of(tree.CurrentRootTree())
	if Name() != "work" || cur == nil || cur.Name != "work" || filepath.Base(cur.FilePath) != "work.ge-workspace" {
		t.Fatalf("name %s workspace %+v", Name(), cur)
	}
	for _, x := range workspace.All() {
		if x == gw {
			t.Error("old workspace still open")
		}
	}
	if _, err := os.Stat(gpath); err != nil {
		t.Errorf("old workspace not saved: %v", err)
	}
	if !strings.Contains(e.LastEcho(), "work にしました") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// 戻す：gemail の画面はファイルから戻る
	if err := OpenMailNamed("gemail"); err != nil {
		t.Fatal(err)
	}
	if cur := workspace.Of(tree.CurrentRootTree()); cur.Name != "gemail" || cur.FilePath != gpath {
		t.Errorf("back %+v", cur)
	}
	if len(w.RootTrees) != 1 {
		t.Errorf("editor workspace changed")
	}
}

func mailenvStateDirForTest(t *testing.T) func() {
	t.Helper()
	old := mailenvStateDir()
	setMailenvStateDir(nil)
	return func() { setMailenvStateDir(old) }
}

// 最後に使った名前：切り替えたら記録し、次に決めるときに使う。GEMAIL_NAME が先。壊れていれば gemail。
func TestLastName(t *testing.T) {
	e, _, _ := setupTree(t)
	t.Setenv(NameEnv, "")
	reset := func() {
		curName.Lock()
		curName.name, nameNotice = "", ""
		curName.Unlock()
	}
	t.Cleanup(func() { reset(); setName(DefaultName) })
	path, _ := LastNameFile()
	if !strings.HasPrefix(path, os.Getenv("XDG_STATE_HOME")) || filepath.Base(path) != "last-name" {
		t.Fatalf("last-name at %s", path)
	}
	reset()
	if Name() != DefaultName {
		t.Errorf("no record: %s", Name())
	}
	e.Prompt.Yes = true
	if err := OpenMailNamed("work"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "work\n" {
		t.Errorf("recorded %q", b)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	reset()
	if Name() != "work" {
		t.Errorf("last name %s", Name())
	}
	t.Setenv(NameEnv, "home")
	reset()
	if Name() != "home" {
		t.Errorf("env first: %s", Name())
	}
	t.Setenv(NameEnv, "")
	os.WriteFile(path, []byte("ge\n"), 0o600)
	reset()
	if Name() != DefaultName || !strings.Contains(nameNotice, "読めないので gemail で開きます") {
		t.Errorf("broken: %s %q", Name(), nameNotice)
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(e.Echoes(), "\n"), "読めないので gemail で開きます") {
		t.Errorf("not told: %q", e.Echoes())
	}
}
