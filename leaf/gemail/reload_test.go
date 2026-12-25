package gemail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/leaf/mailenv"
)

const reloadConf = `
[[account]]
id = "home"
name = "自宅"
address = "ADDR"
mode = "provider"
[account.imap]
server = "127.0.0.1:1"
username = "me"
password = "x"
[account.smtp]
server = "SMTP"
security = "none"
username = "me"
password = "x"
`

func writeConf(t *testing.T, path, addr, smtp, extra string) {
	t.Helper()
	s := strings.NewReplacer("ADDR", addr, "SMTP", smtp).Replace(reloadConf) + extra
	// 時刻と大きさが同じでも中身で比べるが、見張りの間隔を短くしたので確実に変わるよう時刻もずらす
	if err := os.WriteFile(path, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Duration(len(s)) * time.Millisecond)
	os.Chtimes(path, future, future)
}

type serverOf interface{ Server() string }

func smtpServer(t *testing.T) string {
	t.Helper()
	e := mailenv.Current()
	if e == nil {
		t.Fatal("no env")
	}
	return e.Senders["home"].(serverOf).Server()
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReloadConfig(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "accounts.toml")
	t.Setenv("GEMAIL_CONFIG", conf)
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	defer func(d time.Duration) { WatchInterval = d }(WatchInterval)
	WatchInterval = 20 * time.Millisecond
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2525", "")

	mailenv.SetLoader(DefaultLoader)
	defer mailenv.Shutdown()
	defer mailenv.SetNotice("")
	var mu sync.Mutex
	var events []mailenv.EnvEvent
	defer mailenv.Listen(func(ev mailenv.EnvEvent) { mu.Lock(); events = append(events, ev); mu.Unlock() })()
	lastReload := func() (mailenv.EnvEvent, bool) {
		mu.Lock()
		defer mu.Unlock()
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Reloaded {
				return events[i], true
			}
		}
		return mailenv.EnvEvent{}, false
	}
	env0, err := mailenv.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s := smtpServer(t); s != "127.0.0.1:2525" || len(env0.Warnings) != 0 {
		t.Fatalf("server %s warnings %v", s, env0.Warnings)
	}
	// 何も変えずに読み直す
	if msg, err := ReloadConfig(context.Background()); err != nil || msg != "設定に変わったところはありません" {
		t.Errorf("unchanged: %q %v", msg, err)
	}

	// 1. SMTP だけを変える：案内が出て、読み直すと Sender だけが変わる（Core はそのまま）
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2526", "")
	waitFor(t, "notice", func() bool { return mailenv.Notice() == ChangedNotice() })
	msg, err := ReloadConfig(context.Background())
	if err != nil || msg != "設定を読み直しました（送信を作り直したアカウント: home（127.0.0.1:2526））" {
		t.Errorf("smtp: %q %v", msg, err)
	}
	env1 := mailenv.Current()
	if smtpServer(t) != "127.0.0.1:2526" || env1.Core != env0.Core {
		t.Errorf("smtp reload: server %s, core replaced %v", smtpServer(t), env1.Core != env0.Core)
	}
	if mailenv.Notice() != "" {
		t.Errorf("notice remains: %q", mailenv.Notice())
	}
	if ev, ok := lastReload(); !ok || ev.CoreChanged {
		t.Errorf("event %+v %v", ev, ok)
	}
	time.Sleep(3 * WatchInterval) // 読み直した後は、同じ中身なので案内を出さない
	if mailenv.Notice() != "" {
		t.Errorf("notice after reload: %q", mailenv.Notice())
	}

	// 2. 誤った設定：今の設定のまま使い続けてエラーを返す
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2599", "\nunknown_key = 1\n")
	if _, err := ReloadConfig(context.Background()); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Errorf("bad config: %v", err)
	}
	if smtpServer(t) != "127.0.0.1:2526" || mailenv.Current().Core != env0.Core {
		t.Errorf("bad config changed the env: %s", smtpServer(t))
	}
	writeConf(t, conf, "me@home.arpa", "smtp.example.jp:587", "") // security none は loopback のみ
	if _, err := ReloadConfig(context.Background()); err == nil {
		t.Error("security none to a non-loopback server accepted")
	}
	if smtpServer(t) != "127.0.0.1:2526" {
		t.Errorf("after a rejected config: %s", smtpServer(t))
	}

	// 3. address を変える（見本のドメイン）：Core から作り直し、注意が付く
	writeConf(t, conf, "me@example.jp", "127.0.0.1:2526", "")
	msg, err = ReloadConfig(context.Background())
	if err != nil || !strings.HasPrefix(msg, "設定を読み直しました（作り直したアカウント: home。") || !strings.HasSuffix(msg, "注意 1 件（メールボックスの窓のアカウントの行）") {
		t.Errorf("core: %q %v", msg, err)
	}
	env2 := mailenv.Current()
	if env2.Core == env0.Core {
		t.Error("core not rebuilt")
	}
	if w := env2.Warnings["home"]; len(w) != 1 || w[0] != "address が見本のまま（me@example.jp）" {
		t.Errorf("warnings %q", w)
	}
	if ev, ok := lastReload(); !ok || !ev.CoreChanged {
		t.Errorf("event %+v", ev)
	}
	accts, err := env2.Core.Accounts(context.Background())
	if err != nil || len(accts) != 1 || accts[0].Address.Address != "me@example.jp" {
		t.Errorf("accounts %+v %v", accts, err)
	}
	if smtpServer(t) != "127.0.0.1:2526" {
		t.Errorf("sender after core reload: %s", smtpServer(t))
	}
	b, _ := os.ReadFile(filepath.Join(dir, "st", "gemail.log"))
	if !strings.Contains(string(b), "home: 注意: address が見本のまま（me@example.jp）") || strings.Contains(string(b), `password = "x"`) {
		t.Errorf("log:\n%s", b)
	}
}

// hide_mailboxes を足して読み直す：Core・Sender はそのままで、窓に渡す隠すアカウントだけが変わる。
func TestReloadHideMailboxes(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "accounts.toml")
	t.Setenv("GEMAIL_CONFIG", conf)
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	writeConf(t, conf, "me@home.arpa", "127.0.0.1:2525", "")
	mailenv.SetLoader(DefaultLoader)
	defer mailenv.Shutdown()
	defer mailenv.SetNotice("")
	env0, err := mailenv.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(env0.HiddenAccounts) != 0 {
		t.Errorf("hidden by default: %v", env0.HiddenAccounts)
	}
	writeConf(t, conf, "me@home.arpa\"\nhide_mailboxes = true\nfrom_name = \"", "127.0.0.1:2525", "")
	if msg, err := ReloadConfig(context.Background()); err != nil || msg != "設定を読み直しました" {
		t.Errorf("reload: %q %v", msg, err)
	}
	env1 := mailenv.Current()
	if !env1.HiddenAccounts["home"] || env1.Core != env0.Core || env1.Senders["home"] != env0.Senders["home"] {
		t.Errorf("hidden %v, core replaced %v", env1.HiddenAccounts, env1.Core != env0.Core)
	}
}
