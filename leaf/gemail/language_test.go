package gemail

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

// [ui] language で画面の言語が決まる（読み直しでも）。
func TestUILanguage(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "accounts.toml")
	t.Setenv("GEMAIL_CONFIG", conf)
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("LANG", "ja_JP.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	defer i18n.SetLang(i18n.Japanese)
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2525", "\n[ui]\nlanguage = \"en\"\n")
	mailenv.SetLoader(DefaultLoader)
	defer mailenv.Shutdown()
	if _, err := mailenv.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if i18n.Current() != i18n.English {
		t.Errorf("lang %s", i18n.Current())
	}
	// 書かなければ LANG（ja_JP.UTF-8）から
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2525", "")
	if _, err := ReloadConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	if i18n.Current() != i18n.Japanese {
		t.Errorf("lang after reload %s", i18n.Current())
	}
	_ = os.Remove(conf)
}

// TestMain は、テストが見る文を日本語に揃える（設定の読み込みが LANG などから言語を決めるので、
// LANG=C の環境でも同じ結果になるように）。
func TestMain(m *testing.M) {
	os.Setenv("LANG", "ja_JP.UTF-8")
	os.Unsetenv("LC_ALL")
	os.Unsetenv("LC_MESSAGES")
	os.Exit(m.Run())
}
