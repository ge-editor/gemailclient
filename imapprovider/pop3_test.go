package imapprovider

import (
	"bytes"
	"log"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/ge-editor/gemailclient/internal/mockpop3"
	"github.com/ge-editor/gemailclient/pop3"
)

// 模擬 POP3 サーバーから取得したメールが、Provider 経由の IMAP で見える（IDLE 中の接続に通知される）。
func TestPOP3ThroughProvider(t *testing.T) {
	srv := &mockpop3.Server{User: "alice", Pass: "pw"}
	srv.Add(&mockpop3.Message{UID: "u1", Body: testMail("first")})
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "Maildir")
	cfg := &Config{
		Listen:       "127.0.0.1:0",
		SyncInterval: Duration{time.Hour},
		Users:        []User{{Name: testUser, PasswordHash: testHash, Maildir: root}},
		POP3: []POP3{{User: testUser, Interval: Duration{time.Hour}, Account: pop3.Account{
			Name: "isp", Server: addr, Security: pop3.SecurityNone, Username: "alice", Password: "pw",
			Delete: pop3.DeleteImmediately,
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

	// 起動直後の取得を待つ（FetchNow は前の取得が終わってから動く）
	p.FetchNow()
	ev := newEvents()
	c := dial(t, l.Addr().String(), ev.handler())
	sel, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	if sel.NumMessages != 1 {
		t.Fatalf("INBOX has %d after the first fetch (log: %s)", sel.NumMessages, logBuf.String())
	}
	idle, err := c.Idle()
	if err != nil {
		t.Fatal(err)
	}
	// 新着（ISO-2022-JP）を手動取得 → IDLE 中の接続に EXISTS
	srv.Add(&mockpop3.Message{UID: "u2", Body: jpMail})
	p.FetchNow()
	ev.wait(t, "EXISTS 2 after POP3 fetch", func() bool { return len(ev.exists) > 0 && ev.exists[len(ev.exists)-1] == 2 })
	idle.Close()
	idle.Wait()
	msgs, err := c.Fetch(imap.SeqSetNum(1, 2), &imap.FetchOptions{UID: true, Envelope: true, Flags: true,
		BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Envelope.Subject != "first" || msgs[1].Envelope.Subject != "日本語のテスト" || msgs[1].UID != 2 {
		t.Fatalf("messages %+v", msgs)
	}
	if body := msgs[1].FindBodySection(&imap.FetchItemBodySection{}); string(body) != jpMail {
		t.Errorf("body via IMAP %q", body)
	}
	if len(msgs[1].Flags) != 0 {
		t.Errorf("flags of a new message %v", msgs[1].Flags)
	}
	// delete = immediately なのでサーバーからは消えている
	if got := srv.UIDs(); len(got) != 0 {
		t.Errorf("left on POP3 server: %v", got)
	}
	// もう一度取っても増えない
	p.FetchNow()
	if st, err := c.Status("INBOX", &imap.StatusOptions{NumMessages: true}).Wait(); err != nil || *st.NumMessages != 2 {
		t.Errorf("STATUS after refetch %+v %v", st, err)
	}
}

func TestPOP3Config(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.toml")
	os.WriteFile(path, []byte(`[[users]]
name = "me"
password_hash = "`+testHash+`"
maildir = "/tmp/x"

[[pop3]]
user = "me"
name = "isp"
server = "pop.example.com:995"
username = "alice"
password_env = "ISP_PASS"
delete = "after_days"
delete_after_days = 14
`), 0600)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.POP3[0]
	if a.Interval.Duration != DefaultPOP3Interval || a.Security != pop3.SecurityTLS || a.Name != "isp" || a.DeleteAfterDays != 14 {
		t.Errorf("%+v", a)
	}
	os.WriteFile(path, []byte(`[[users]]
name = "me"
password_hash = "`+testHash+`"
maildir = "/tmp/x"

[[pop3]]
user = "nobody"
name = "isp"
server = "pop.example.com:995"
username = "alice"
password = "x"
`), 0600)
	if _, err := LoadConfig(path); err == nil {
		t.Error("unknown user accepted")
	}
}
