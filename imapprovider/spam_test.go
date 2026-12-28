package imapprovider

import (
	"bytes"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/ge-editor/gemailclient/internal/mockpop3"
	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/pop3"
	"github.com/ge-editor/gemailclient/spam"
)

// POP3 で取り込んだメールをフィルタで判定する：迷惑は Junk に印付きで、不明は印付きで INBOX に、正常は
// そのまま INBOX に置く。規則が行き先を決めたもの（move = "INBOX" も）は判定しない。
func TestPOP3Spam(t *testing.T) {
	srv := &mockpop3.Server{User: "alice", Pass: "pw"}
	exempt := strings.Replace(spamtest.Spam(101), "winner", "keepme", 1)
	unknown := "From: q@home.arpa\r\nTo: me@home.arpa\r\nSubject: qqq\r\n\r\nzzz\r\n"
	srv.Add(&mockpop3.Message{UID: "u1", Body: spamtest.Spam(100)}, &mockpop3.Message{UID: "u2", Body: exempt},
		&mockpop3.Message{UID: "u3", Body: spamtest.Ham(100)}, &mockpop3.Message{UID: "u4", Body: unknown})
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dir := t.TempDir()
	conf, db := spamtest.Write(t, dir, "mode = \"move\"\nmin_messages = 5\n")
	rulesPath := filepath.Join(dir, "rules.toml")
	if err := os.WriteFile(rulesPath, []byte("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"keepme\"]\n[rule.then]\nmove = \"INBOX\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 学ぶのは gemail（別のプロセス）
	f := spam.New(spam.Options{ConfigPath: conf, DB: db})
	defer f.Close()
	spamtest.Train(t, f, 5)

	cfg := &Config{
		Listen: "127.0.0.1:0", SyncInterval: Duration{time.Hour}, RulesFile: rulesPath, SpamFile: conf, SpamDB: db,
		Users: []User{{Name: testUser, PasswordHash: testHash, Maildir: filepath.Join(dir, "Maildir")}},
		POP3: []POP3{{User: testUser, Interval: Duration{time.Hour}, Account: pop3.Account{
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
	type got struct {
		flags []imap.Flag
		raw   []byte
	}
	read := func(box string) map[string]got {
		t.Helper()
		st, err := c.Select(box, nil).Wait()
		if err != nil {
			t.Fatalf("%s: %v (log: %s)", box, err, logBuf.String())
		}
		out := map[string]got{}
		if st.NumMessages == 0 {
			return out
		}
		all := imap.SeqSet{}
		all.AddRange(1, st.NumMessages)
		msgs, err := c.Fetch(all, &imap.FetchOptions{Envelope: true, Flags: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			out[m.Envelope.Subject] = got{m.Flags, m.BodySection[0].Bytes}
		}
		return out
	}
	in, jk := read("INBOX"), read("Junk")
	if len(in) != 3 || len(jk) != 1 {
		t.Fatalf("INBOX %d, Junk %d (log: %s)", len(in), len(jk), logBuf.String())
	}
	junked, ok := jk["winner 100"]
	if !ok || !slices.Contains(junked.flags, "$AutoJunk") {
		t.Errorf("Junk %v", jk)
	}
	if !slices.Contains(in["qqq"].flags, "$MaybeJunk") {
		t.Errorf("unknown: %v", in["qqq"].flags)
	}
	for _, s := range []string{"keepme 101", "minutes 100"} {
		if g, ok := in[s]; !ok || slices.Contains(g.flags, "$MaybeJunk") || slices.Contains(g.flags, "$AutoJunk") {
			t.Errorf("%s: %v %v", s, ok, g.flags)
		}
	}
	if s := logBuf.String(); !strings.Contains(s, "isp: spam filter 1.0000 spam: Junk") {
		t.Errorf("log: %s", s)
	}
	// POP3 の原文と IMAP で読んだものは、学習では同じメール
	for i, raw := range []io.Reader{strings.NewReader(spamtest.Spam(100)), bytes.NewReader(junked.raw)} {
		if ok, err := f.Learn(t.Context(), raw, true); err != nil || ok != (i == 0) {
			t.Errorf("learn %d: %v %v", i, ok, err)
		}
	}
}
