package gemail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/permcheck"
)

func TestPermNotice(t *testing.T) {
	dir := t.TempDir()
	confDir := filepath.Join(dir, "conf")
	os.Mkdir(confDir, 0o700)
	conf := filepath.Join(confDir, "accounts.toml")
	t.Setenv("GEMAIL_CONFIG", conf)
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2525", "")
	os.Chmod(conf, 0o644)
	pass := filepath.Join(dir, "smtp.pass") // 設定のディレクトリの外の password_file
	os.WriteFile(pass, []byte("x\n"), 0o600)
	os.Chmod(pass, 0o640)
	b, _ := os.ReadFile(conf)
	os.WriteFile(conf, []byte(strings.Replace(string(b), "[account.smtp]\nserver = \"127.0.0.1:2525\"\nsecurity = \"none\"\nusername = \"me\"\npassword = \"x\"",
		"[account.smtp]\nserver = \"127.0.0.1:2525\"\nsecurity = \"none\"\nusername = \"me\"\npassword_file = \""+pass+"\"", 1)), 0o644)

	mailenv.SetLoader(DefaultLoader)
	defer mailenv.Shutdown()
	defer mailenv.SetNoticeFor(mailenv.NoticePerms, "")
	if _, err := mailenv.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := mailenv.NoticeOf(mailenv.NoticePerms); n != "権限が緩いファイル 2 件（ESC x mail-fix-permissions）" {
		t.Errorf("notice %q", n)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "st", "gemail.log"))
	if !strings.Contains(string(log), "注意: 権限が緩い 0644 "+conf) || !strings.Contains(string(log), "0640 "+pass) {
		t.Errorf("log:\n%s", log)
	}
	// 直すと案内が消える（ESC x mail-fix-permissions の中身）
	items := permcheck.Scan(permTargets())
	if n, errs := permcheck.Fix(items); n != 2 || len(errs) != 0 {
		t.Fatalf("fix %d %v", n, errs)
	}
	permNotice(permcheck.Scan(permTargets()))
	if n := mailenv.NoticeOf(mailenv.NoticePerms); n != "" {
		t.Errorf("notice after fix %q", n)
	}
	if st, _ := os.Stat(conf); st.Mode().Perm() != 0o600 {
		t.Errorf("conf %04o", st.Mode().Perm())
	}
}
