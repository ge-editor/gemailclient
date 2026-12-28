package imapprovider

import (
	"bytes"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/ge-editor/gemailclient/internal/mockpop3"
	"github.com/ge-editor/gemailclient/pop3"
)

// POP3 で取り込んだメールを rules.toml で振り分け、IMAP で振り分け先に見える。規則のファイルを
// 書き換えると次の取得から新しい規則を使い、壊すと前の規則のまま使う。
func TestPOP3Rules(t *testing.T) {
	srv := &mockpop3.Server{User: "alice", Pass: "pw"}
	srv.Add(&mockpop3.Message{UID: "u1", Body: testMail("invoice 1")}, &mockpop3.Message{UID: "u2", Body: testMail("hello")})
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dir := t.TempDir()
	rulesPath := filepath.Join(dir, "rules.toml")
	write := func(s string) {
		if err := os.WriteFile(rulesPath, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		// mtime の粒度が粗くても変わったと分かるように大きさも変える
	}
	write("[[rule]]\naccount = \"home\"\n[rule.if]\nsubject = [\"invoice\"]\n[rule.then]\nmove = \"Billing\"\nseen = true\n")
	root := filepath.Join(dir, "Maildir")
	cfg := &Config{
		Listen:       "127.0.0.1:0",
		SyncInterval: Duration{time.Hour},
		RulesFile:    rulesPath,
		Users:        []User{{Name: testUser, PasswordHash: testHash, Maildir: root}},
		POP3: []POP3{{User: testUser, Interval: Duration{time.Hour}, RulesAccount: "home", Account: pop3.Account{
			Name: "isp", Server: addr, Security: pop3.SecurityNone, Username: "alice", Password: "pw",
		}}},
	}
	var logBuf bytes.Buffer
	p, err := New(cfg, log.New(&syncWriter{w: &logBuf}, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go p.Serve(l)
	defer p.Close()
	p.FetchNow()
	c := dial(t, l.Addr().String(), nil)
	count := func(name string) (uint32, uint32) {
		t.Helper()
		st, err := c.Status(name, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
		if err != nil {
			t.Fatalf("STATUS %s: %v (log: %s)", name, err, logBuf.String())
		}
		return *st.NumMessages, *st.NumUnseen
	}
	if n, u := count("Billing"); n != 1 || u != 0 {
		t.Errorf("Billing %d/%d unseen", n, u)
	}
	if n, _ := count("INBOX"); n != 1 {
		t.Errorf("INBOX %d", n)
	}
	// 規則を変える：hello は Misc へ
	write("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"hello\"]\n[rule.then]\nmove = \"Misc\"\n# changed\n")
	srv.Add(&mockpop3.Message{UID: "u3", Body: testMail("hello again")})
	p.FetchNow()
	if n, u := count("Misc"); n != 1 || u != 1 {
		t.Errorf("Misc %d/%d (log: %s)", n, u, logBuf.String())
	}
	// 壊す：前の規則（Misc）のまま
	write("[[rule]]\nbroken = \n")
	srv.Add(&mockpop3.Message{UID: "u4", Body: testMail("hello 3")})
	p.FetchNow()
	if n, _ := count("Misc"); n != 2 {
		t.Errorf("Misc after broken rules %d", n)
	}
	if !strings.Contains(logBuf.String(), "keeping the previous rules") {
		t.Errorf("log: %s", logBuf.String())
	}
}
