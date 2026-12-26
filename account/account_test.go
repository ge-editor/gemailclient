package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

func writeConfig(t *testing.T, s string) string {
	p := filepath.Join(t.TempDir(), "accounts.toml")
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadConfig(t *testing.T) {
	p := writeConfig(t, `
[[account]]
id = "home"
name = "自宅"
address = "taro@example.jp"
from_name = "山田 太郎"
mode = "provider"
watch = ["INBOX", "仕事"]
[account.imap]
server = "127.0.0.1:1143"
username = "me"
password_env = "GEMAIL_TEST_PASS"

[[account]]
id = "work"
address = "taro@example.com"
delete = "expunge"
[account.imap]
server = "imap.example.com:993"
username = "taro"
password_file = "~/.config/gemail/work.pass"
[account.smtp]
server = "smtp.example.com:587"
security = "starttls"
username = "taro"
keyring = true
`)
	c, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	h, w := c.Accounts[0], c.Accounts[1]
	if h.IMAP.Security != "none" || h.Delete != "trash" || len(h.Watch) != 2 || h.SMTP != nil {
		t.Errorf("home %+v", h)
	}
	if w.Mode != "external" || w.IMAP.Security != "tls" || strings.HasPrefix(w.IMAP.PasswordFile, "~") || w.SMTP.Security != "starttls" {
		t.Errorf("work %+v", w)
	}
	if pol, _ := w.DeletePolicy(); pol != mailcore.DeleteMarkAndExpunge {
		t.Errorf("policy %v", pol)
	}

	for name, s := range map[string]string{
		"unknown key":     "[[account]]\nid=\"a\"\nfoo=1\n[account.imap]\nserver=\"127.0.0.1:1\"\n",
		"bad id":          "[[account]]\nid=\"a:b\"\n[account.imap]\nserver=\"127.0.0.1:1\"\n",
		"plain to remote": "[[account]]\nid=\"a\"\n[account.imap]\nserver=\"imap.example.com:143\"\nsecurity=\"none\"\n",
		"provider remote": "[[account]]\nid=\"a\"\nmode=\"provider\"\n[account.imap]\nserver=\"192.0.2.1:143\"\nsecurity=\"tls\"\n",
		"two passwords":   "[[account]]\nid=\"a\"\n[account.imap]\nserver=\"127.0.0.1:1\"\nusername=\"u\"\npassword=\"x\"\npassword_env=\"Y\"\n",
		"no password":     "[[account]]\nid=\"a\"\n[account.imap]\nserver=\"127.0.0.1:1\"\nusername=\"u\"\n",
		"bad delete":      "[[account]]\nid=\"a\"\ndelete=\"shred\"\n[account.imap]\nserver=\"127.0.0.1:1\"\n",
		"smtp no address": "[[account]]\nid=\"a\"\n[account.imap]\nserver=\"127.0.0.1:1\"\n[account.smtp]\nserver=\"127.0.0.1:25\"\nsecurity=\"none\"\n",
		"duplicate":       "[[account]]\nid=\"a\"\n[account.imap]\nserver=\"127.0.0.1:1\"\n[[account]]\nid=\"a\"\n[account.imap]\nserver=\"127.0.0.1:1\"\n",
	} {
		if _, err := LoadConfig(writeConfig(t, s)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPasswordSources(t *testing.T) {
	ctx := context.Background()
	t.Setenv("GEMAIL_TEST_PASS", "from-env")
	s := Server{PasswordEnv: "GEMAIL_TEST_PASS"}
	if p, err := s.passwordFunc("a", "imap")(ctx); p != "from-env" || err != nil {
		t.Errorf("env %q %v", p, err)
	}
	f := filepath.Join(t.TempDir(), "pass")
	os.WriteFile(f, []byte("from-file\nignored\n"), 0600)
	s = Server{PasswordFile: f}
	if p, err := s.passwordFunc("a", "imap")(ctx); p != "from-file" || err != nil {
		t.Errorf("file %q %v", p, err)
	}
	s = Server{PasswordEnv: "GEMAIL_TEST_UNSET"}
	if _, err := s.passwordFunc("a", "imap")(ctx); err == nil {
		t.Error("unset env accepted")
	}
	// キーリング：secret-tool の代わりのスクリプト（引数を確かめて値を返す）
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-secret-tool")
	os.WriteFile(script, []byte("#!/bin/sh\n[ \"$*\" = \"lookup service gemailclient account home protocol smtp\" ] && echo from-keyring && exit 0\nexit 1\n"), 0700)
	old := KeyringCommand
	KeyringCommand = script
	defer func() { KeyringCommand = old }()
	s = Server{Keyring: true}
	if p, err := s.passwordFunc("home", "smtp")(ctx); p != "from-keyring" || err != nil {
		t.Errorf("keyring %q %v", p, err)
	}
	if _, err := s.passwordFunc("other", "smtp")(ctx); err == nil {
		t.Error("keyring miss accepted")
	}
	KeyringCommand = filepath.Join(dir, "missing")
	if _, err := s.passwordFunc("home", "smtp")(ctx); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("missing keyring tool: %v", err)
	}
}

// 最小の模擬 SMTP サーバー（127.0.0.1、認証なし）。
type smtpBackend struct {
	mu   sync.Mutex
	msgs []string
}

func (b *smtpBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &smtpSession{b: b}, nil
}

type smtpSession struct{ b *smtpBackend }

func (s *smtpSession) Mail(string, *gosmtp.MailOptions) error { return nil }
func (s *smtpSession) Rcpt(string, *gosmtp.RcptOptions) error { return nil }
func (s *smtpSession) Data(r io.Reader) error {
	d, _ := io.ReadAll(r)
	s.b.mu.Lock()
	s.b.msgs = append(s.b.msgs, string(d))
	s.b.mu.Unlock()
	return nil
}
func (s *smtpSession) Reset()        {}
func (s *smtpSession) Logout() error { return nil }

func TestBuildSendAndSave(t *testing.T) {
	prov := imaptest.StartProvider(t, nil)
	sb := &smtpBackend{}
	srv := gosmtp.NewServer(sb)
	srv.Domain = "mock.example"
	srv.ErrorLog = log.New(io.Discard, "", 0)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(l)
	defer srv.Close()

	t.Setenv("GEMAIL_TEST_IMAP", prov.Password)
	cfg, err := LoadConfig(writeConfig(t, `
[[account]]
id = "home"
address = "taro@example.jp"
from_name = "山田 太郎"
mode = "provider"
[account.imap]
server = "`+prov.Addr+`"
username = "`+prov.User+`"
password_env = "GEMAIL_TEST_IMAP"
[account.smtp]
server = "`+l.Addr().String()+`"
security = "none"
`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(cfg, BuildOptions{StateDir: t.TempDir(), Logger: log.New(io.Discard, "", 0), NoWatch: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	accts, _ := b.Core.Accounts(ctx)
	if len(accts) != 1 || accts[0].Address.Address != "taro@example.jp" {
		t.Fatalf("accounts %+v", accts)
	}
	// 下書きを置いておき、送信後に消えることを確かめる
	drafts, err := b.Core.CreateMailbox(ctx, "home", "", "Drafts")
	if err != nil {
		t.Fatal(err)
	}
	draftID, err := b.Core.Append(ctx, drafts, strings.NewReader("From: taro@example.jp\r\nSubject: draft\r\n\r\nbody\r\n"), mailcore.AppendOptions{Flags: []mailcore.Flag{mailcore.FlagDraft}})
	if err != nil {
		t.Fatal(err)
	}
	s := b.Senders["home"]
	job, err := s.Submit(ctx, mailcore.Draft{Account: "home", From: accts[0].Address,
		To: []mailcore.Address{{Address: "alice@example.com"}}, Cc: []mailcore.Address{{Address: "carol@example.com"}},
		Bcc: []mailcore.Address{{Name: "秘密", Address: "hidden@example.org"}}, Subject: "送信テスト", Body: "本文\n"}, draftID)
	if err != nil {
		t.Fatal(err)
	}
	for {
		j, _ := s.Job(ctx, job.ID)
		if j.State == mailcore.SendSaved {
			job = j
			break
		}
		if j.State == mailcore.SendFailed || j.State == mailcore.SendSaveFailed || j.State == mailcore.SendUnknown {
			t.Fatalf("job %+v", j)
		}
		if ctx.Err() != nil {
			t.Fatal("timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	sb.mu.Lock()
	msgs := sb.msgs
	sb.mu.Unlock()
	if len(msgs) != 1 {
		t.Fatalf("smtp got %d", len(msgs))
	}
	if l := strings.ToLower(msgs[0]); strings.Contains(l, "bcc:") || strings.Contains(l, "hidden@") {
		t.Errorf("Bcc in the sent message:\n%s", msgs[0])
	}
	// 送信済み（無かったので Sent を作った）に \Seen で保存され、その ID が job.Sent
	sum, err := b.Core.Summaries(ctx, []mailcore.MessageID{job.Sent})
	if err != nil || len(sum) != 1 || sum[0].Envelope.Subject != "送信テスト" || !sum[0].Has(mailcore.FlagSeen) {
		t.Fatalf("sent %+v %v", sum, err)
	}
	// 送信済みの写しには Cc と Bcc の宛先が残る
	env := sum[0].Envelope
	if len(env.Cc) != 1 || env.Cc[0].Address != "carol@example.com" ||
		len(env.Bcc) != 1 || env.Bcc[0] != (mailcore.Address{Name: "秘密", Address: "hidden@example.org"}) {
		t.Errorf("sent copy: Cc %+v Bcc %+v", env.Cc, env.Bcc)
	}
	// 送信済みのメールからの返信・全員に返信・転送に、Bcc の宛先は入らない（宛先にも本文にも）
	cp := compose.New(compose.Options{Core: b.Core, TempDir: t.TempDir()})
	reply, err1 := cp.ReplyDraft(ctx, job.Sent, false)
	all, err2 := cp.ReplyDraft(ctx, job.Sent, true)
	fwd, err3 := cp.ForwardDraft(ctx, job.Sent)
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}
	if len(all.Cc) != 1 || all.Cc[0].Address != "carol@example.com" {
		t.Errorf("reply all Cc %+v", all.Cc)
	}
	for _, d := range []mailcore.Draft{reply, all, fwd} {
		if s := fmt.Sprintf("%+v", d); strings.Contains(s, "hidden@") || strings.Contains(s, "秘密") {
			t.Errorf("Bcc in the draft %s", s)
		}
	}
	sent, _ := b.Core.SpecialMailbox(ctx, "home", mailcore.UseSent)
	if sum[0].Mailbox != sent {
		t.Errorf("saved to %s, want %s", sum[0].Mailbox, sent)
	}
	// 下書きは消えた（ゴミ箱にも入らない）
	if d, _ := b.Core.Summaries(ctx, []mailcore.MessageID{draftID}); len(d) != 0 {
		t.Errorf("draft remains %+v", d)
	}
	if _, err := b.Core.SpecialMailbox(ctx, "home", mailcore.UseTrash); err == nil {
		t.Error("draft went to the trash")
	}
}

func TestAddressBookPath(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	c := &Config{AddressBook: AddressBook{Path: "~/contacts"}}
	if err := c.Normalize(); err != nil || c.AddressBook.Path != "/home/u/contacts" {
		t.Errorf("%v %q", err, c.AddressBook.Path)
	}
	c = &Config{AddressBook: AddressBook{Path: "contacts"}}
	if err := c.Normalize(); err == nil {
		t.Error("relative path accepted")
	}
}

func TestKeyHintsSetting(t *testing.T) {
	var c Config
	if !c.UI.ShowKeyHints() {
		t.Error("key hints should be shown by default")
	}
	if _, err := toml.Decode("[ui]\nkey_hints = false\n", &c); err != nil || c.UI.ShowKeyHints() {
		t.Errorf("key_hints = false: %v %v", err, c.UI.ShowKeyHints())
	}
}

func TestParseSizeAndLimits(t *testing.T) {
	for s, want := range map[string]int64{"1MiB": 1 << 20, "512KiB": 512 << 10, "2M": 2 << 20, "1048576": 1 << 20, " 3 mb ": 3 << 20} {
		if n, err := ParseSize(s); err != nil || n != want {
			t.Errorf("%q = %d %v", s, n, err)
		}
	}
	for _, s := range []string{"", "x", "-1", "0", "1TB"} {
		if _, err := ParseSize(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	b, h, r := UI{HTMLLimit: "4MiB"}.Limits()
	if b != DefaultBodyLimit || h != 4<<20 || r != DefaultRawLimit {
		t.Errorf("limits %d %d %d", b, h, r)
	}
	c := Config{UI: UI{BodyLimit: "lots"}}
	if err := c.Normalize(); err == nil || !strings.Contains(err.Error(), "body_limit") {
		t.Errorf("normalize %v", err)
	}
}

// 1 つの Maildir を共通に使う 2 つのアカウント：片方で保存した送信済み・下書きが、もう片方から見える
// （メールボックスの窓に出さないアカウント hide_mailboxes で送っても、残したアカウントで読める）。
func TestSharedMaildir(t *testing.T) {
	prov := imaptest.StartProvider(t, nil)
	t.Setenv("GEMAIL_TEST_IMAP", prov.Password)
	conf := ""
	for _, id := range []string{"shown", "hidden"} {
		conf += "[[account]]\nid = \"" + id + "\"\naddress = \"" + id + "@example.jp\"\nmode = \"provider\"\n"
		if id == "hidden" {
			conf += "hide_mailboxes = true\n"
		}
		conf += "[account.imap]\nserver = \"" + prov.Addr + "\"\nusername = \"" + prov.User + "\"\npassword_env = \"GEMAIL_TEST_IMAP\"\n"
	}
	cfg, err := LoadConfig(writeConfig(t, conf))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(cfg, BuildOptions{StateDir: t.TempDir(), Logger: log.New(io.Discard, "", 0), NoWatch: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if a, _ := b.Core.Accounts(ctx); len(a) != 2 { // Core からは隠さない
		t.Fatalf("accounts %+v", a)
	}
	subjects := func(use mailcore.SpecialUse) []string {
		t.Helper()
		id, err := b.Core.SpecialMailbox(ctx, "shown", use)
		if err != nil {
			t.Fatal(err)
		}
		page, err := b.Core.List(ctx, id, mailcore.ListQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range page.Items {
			out = append(out, m.Envelope.Subject)
		}
		return out
	}
	if _, err := b.Core.CreateMailbox(ctx, "shown", "", "Sent"); err != nil {
		t.Fatal(err)
	}
	if s := subjects(mailcore.UseSent); len(s) != 0 {
		t.Fatalf("sent before: %q", s)
	}
	saver := &SentSaver{Core: b.Core, Name: "Sent"}
	if _, err := saver.SaveSent(ctx, "hidden", []byte("From: hidden@example.jp\r\nSubject: sent\r\n\r\nx\r\n"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if s := subjects(mailcore.UseSent); len(s) != 1 || s[0] != "sent" {
		t.Errorf("sent: %q", s)
	}
	if _, err := b.Composer.Save(ctx, mailcore.Draft{Account: "hidden", Subject: "draft", Body: "x\n",
		From: mailcore.Address{Address: "hidden@example.jp"}}, ""); err != nil {
		t.Fatal(err)
	}
	// 初めての下書きで Drafts ができた：窓は EventMailboxesChanged で全部のアカウントを取り直す
	if _, err := b.Core.Mailboxes(ctx, "shown", mailcore.MailboxListOptions{WithStatus: true}); err != nil {
		t.Fatal(err)
	}
	if s := subjects(mailcore.UseDrafts); len(s) != 1 || s[0] != "draft" {
		t.Errorf("drafts: %q", s)
	}
}
