// Package dovecottest は Dovecot との結合テストのために、verify/dovecot のテンプレートから
// 一時ディレクトリにユーザー権限の Dovecot（127.0.0.1:10143）を作って動かす。
//
// GEMAIL_DOVECOT_IT=1 のときだけ使う（Setup がそれ以外ではテストを Skip する）。
// システムの dovecot や /etc/dovecot には触れない。テスト終了時に必ず止める。
package dovecottest

import (
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// Addr は専用 Dovecot の待受アドレス。
	Addr = "127.0.0.1:10143"
	// User と Password は専用 Dovecot の利用者（users.passwd.in と同じ）。
	User     = "testuser"
	Password = "testpass"

	dovecotBin = "/usr/sbin/dovecot"
	doveadmBin = "/usr/bin/doveadm"
	envVar     = "GEMAIL_DOVECOT_IT"
)

// Env は 1 つの専用 Dovecot。
type Env struct {
	Dir     string // 一時ディレクトリ
	Conf    string // dovecot.conf
	Maildir string // 利用者の Maildir（Dir/Maildir）
}

// Setup は GEMAIL_DOVECOT_IT=1 でなければ t.Skip し、そうなら専用 Dovecot の設定を作る
// （まだ起動しない）。
func Setup(t *testing.T) *Env {
	t.Helper()
	if os.Getenv(envVar) != "1" {
		t.Skip(envVar + "=1 のときだけ実行する")
	}
	if _, err := os.Stat(dovecotBin); err != nil {
		t.Fatalf("dovecot not found: %v", err)
	}
	// go test ./... はパッケージを並行に走らせるので、10143 番を使うテストをプロセスをまたいで直列にする
	lockf, err := os.OpenFile(filepath.Join(os.TempDir(), "gemail-dovecottest.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lockf.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lockf.Close() }) // 停止（Start が登録する Cleanup）の後に離す
	if l, err := net.Listen("tcp", Addr); err != nil {
		t.Fatalf("%s is in use (verify/dovecot のインスタンスが動いていないか確認): %v", Addr, err)
	} else {
		l.Close()
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	g, err := user.LookupGroupId(u.Gid)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	repl := strings.NewReplacer("@DIR@", dir, "@USER@", u.Username, "@GROUP@", g.Name, "@UID@", u.Uid, "@GID@", u.Gid)
	_, self, _, _ := runtime.Caller(0)
	tmpl := filepath.Join(filepath.Dir(self), "..", "..", "verify", "dovecot")
	for _, f := range []string{"dovecot.conf", "users.passwd"} {
		b, err := os.ReadFile(filepath.Join(tmpl, f+".in"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(repl.Replace(string(b))), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"state", "log", "Maildir"} {
		os.MkdirAll(filepath.Join(dir, d), 0700)
	}
	// base_dir は Dovecot が world-readable を求める（0700 だと Warning を出して直す）
	os.MkdirAll(filepath.Join(dir, "run"), 0755)
	os.Chmod(dir, 0755)
	return &Env{Dir: dir, Conf: filepath.Join(dir, "dovecot.conf"), Maildir: filepath.Join(dir, "Maildir")}
}

// Start は Dovecot を起動し、待受を始めるまで待つ。終了時の停止を t.Cleanup に登録する。
func (e *Env) Start(t *testing.T) {
	t.Helper()
	// デーモンになった子が標準出力を持ち続けるので、パイプではなくファイルに出す
	logf, err := os.Create(filepath.Join(e.Dir, "log", "start.out"))
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	cmd := exec.Command(dovecotBin, "-c", e.Conf)
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Run(); err != nil {
		out, _ := os.ReadFile(logf.Name())
		t.Fatalf("dovecot start: %v\n%s", err, out)
	}
	t.Cleanup(func() { e.Stop(t) })
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", Addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("dovecot did not start listening")
}

// Stop は Dovecot を止める（止まっていれば何もしない）。
func (e *Env) Stop(t *testing.T) {
	if _, err := os.Stat(filepath.Join(e.Dir, "run", "master.pid")); err != nil {
		return
	}
	exec.Command(dovecotBin, "-c", e.Conf, "stop").Run()
	for i := 0; i < 50; i++ {
		c, err := net.Dial("tcp", Addr)
		if err != nil {
			return
		}
		c.Close()
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("dovecot did not stop")
}

// CheckLog は Dovecot のログに Error / Warning などが無いか確かめる
// （停止時の "Killed with signal 15" は除く）。
func (e *Env) CheckLog(t *testing.T) {
	b, _ := os.ReadFile(filepath.Join(e.Dir, "log", "dovecot.log"))
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "Killed with signal 15") {
			continue
		}
		for _, w := range []string{"Error", "Panic", "Fatal", "Warning"} {
			if strings.Contains(line, w) {
				t.Errorf("dovecot log: %s", line)
				break
			}
		}
	}
}

// MailboxGUIDs は doveadm mailbox status で各メールボックスの GUID を得る（キーは UTF-8 の名前）。
func (e *Env) MailboxGUIDs(t *testing.T) map[string]string {
	t.Helper()
	out, err := exec.Command(doveadmBin, "-c", e.Conf, "mailbox", "status", "-u", User, "guid", "*").CombinedOutput()
	if err != nil {
		t.Fatalf("doveadm mailbox status: %v\n%s", err, out)
	}
	m := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		i := strings.LastIndex(line, " guid=")
		if i < 0 {
			continue
		}
		m[line[:i]] = line[i+len(" guid="):]
	}
	return m
}
