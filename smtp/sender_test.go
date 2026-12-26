package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ge-editor/gemailclient/internal/testcert"
	"github.com/ge-editor/gemailclient/mailcore"
)

// ---- 模擬 SMTP サーバー（go-smtp の server、127.0.0.1 だけ） ----

type received struct {
	From string
	Rcpt []string
	Data string
	User string
}

type mockSMTP struct {
	user, pass string
	mechs      []string // 既定 PLAIN と LOGIN

	mu         sync.Mutex
	msgs       []received
	rejectRcpt string // この宛先を 550 で拒否する
	dataMode   string // "" 受理 / "reject" 554 / "drop" 受け取ってから応答せずに切る
}

func (m *mockSMTP) set(f func()) { m.mu.Lock(); f(); m.mu.Unlock() }

func (m *mockSMTP) received() []received {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]received(nil), m.msgs...)
}

func (m *mockSMTP) NewSession(c *gosmtp.Conn) (gosmtp.Session, error) {
	return &mockSession{m: m, c: c}, nil
}

type mockSession struct {
	m    *mockSMTP
	c    *gosmtp.Conn
	cur  received
	auth bool
}

func (s *mockSession) AuthMechanisms() []string {
	if s.m.mechs != nil {
		return s.m.mechs
	}
	return []string{sasl.Plain, sasl.Login}
}

func (s *mockSession) Auth(mech string) (sasl.Server, error) {
	check := func(u, p string) error {
		if u != s.m.user || p != s.m.pass {
			return gosmtp.ErrAuthFailed
		}
		s.auth, s.cur.User = true, u
		return nil
	}
	switch mech {
	case sasl.Plain:
		return sasl.NewPlainServer(func(_, u, p string) error { return check(u, p) }), nil
	case sasl.Login:
		return &loginServer{check: check}, nil
	}
	return nil, gosmtp.ErrAuthUnknownMechanism
}

// loginServer は AUTH LOGIN（go-sasl にはクライアントしか無い）。
type loginServer struct {
	check func(u, p string) error
	step  int
	user  string
}

func (l *loginServer) Next(resp []byte) ([]byte, bool, error) {
	switch l.step {
	case 0:
		l.step++
		if resp != nil {
			l.user = string(resp)
			l.step++
			return []byte("Password:"), false, nil
		}
		return []byte("Username:"), false, nil
	case 1:
		l.user = string(resp)
		l.step++
		return []byte("Password:"), false, nil
	default:
		return nil, true, l.check(l.user, string(resp))
	}
}

func (s *mockSession) Mail(from string, _ *gosmtp.MailOptions) error {
	if s.m.user != "" && !s.auth {
		return gosmtp.ErrAuthRequired
	}
	s.cur.From = from
	return nil
}

func (s *mockSession) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	s.m.mu.Lock()
	rej := s.m.rejectRcpt
	s.m.mu.Unlock()
	if to == rej {
		return &gosmtp.SMTPError{Code: 550, EnhancedCode: gosmtp.EnhancedCode{5, 1, 1}, Message: "no such user"}
	}
	s.cur.Rcpt = append(s.cur.Rcpt, to)
	return nil
}

func (s *mockSession) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.m.mu.Lock()
	mode := s.m.dataMode
	if mode != "reject" {
		cur := s.cur
		cur.Data = string(b)
		s.m.msgs = append(s.m.msgs, cur)
	}
	s.m.mu.Unlock()
	switch mode {
	case "reject":
		return &gosmtp.SMTPError{Code: 554, EnhancedCode: gosmtp.EnhancedCode{5, 6, 0}, Message: "rejected"}
	case "drop":
		s.c.Conn().Close() // 受け取ったが応答する前に切れた
	}
	return nil
}

func (s *mockSession) Reset()        { s.cur = received{User: s.cur.User} }
func (s *mockSession) Logout() error { return nil }

// start は模擬サーバーを起動してアドレスを返す。tlsMode は "" / "starttls" / "tls"。
func (m *mockSMTP) start(t *testing.T, cert *testcert.Cert, tlsMode string) string {
	t.Helper()
	srv := gosmtp.NewServer(m)
	srv.Domain = "mock.example"
	srv.AllowInsecureAuth = tlsMode == ""
	srv.ReadTimeout, srv.WriteTimeout = 10*time.Second, 10*time.Second
	srv.ErrorLog = log.New(io.Discard, "", 0)
	var l net.Listener
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	switch tlsMode {
	case "starttls":
		srv.TLSConfig = cert.Server
	case "tls":
		srv.TLSConfig = cert.Server
		l = tls.NewListener(l, cert.Server)
	}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return l.Addr().String()
}

// ---- 送信済み保存の模擬 ----

type memSaver struct {
	mu    sync.Mutex
	saved [][]byte
	fail  bool
}

func (s *memSaver) SaveSent(_ context.Context, _ mailcore.AccountID, raw []byte, _ time.Time) (mailcore.MessageID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return "", errors.New("APPEND failed")
	}
	s.saved = append(s.saved, append([]byte(nil), raw...))
	return mailcore.MessageID("sent-" + string(rune('0'+len(s.saved)))), nil
}

func (s *memSaver) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.saved) }

// ---- 共通 ----

func draft() mailcore.Draft {
	return mailcore.Draft{
		Account: "home",
		From:    mailcore.Address{Name: "山田 太郎", Address: "taro@example.jp"},
		To:      []mailcore.Address{{Name: "Alice", Address: "alice@example.com"}, {Address: "bob@example.com"}},
		Cc:      []mailcore.Address{{Name: "鈴木", Address: "suzuki@example.jp"}},
		Bcc:     []mailcore.Address{{Address: "secret@example.org"}, {Address: "Alice@example.com"}},
		ReplyTo: []mailcore.Address{{Address: "reply@example.jp"}},
		Subject: "日本語の件名とても長い件名がここに続きますので折り返しが必要になるはずです",
		Body:    "こんにちは。\n本文です。\n.\n終わり\n",
	}
}

type senderEnv struct {
	srv   *mockSMTP
	saver *memSaver
	cfg   Config
}

func newSenderEnv(t *testing.T, srv *mockSMTP, addr string, mod func(*Config)) *senderEnv {
	cfg := Config{
		Account: "home", Server: addr, Security: SecurityNone,
		StateDir: filepath.Join(t.TempDir(), "send"),
		Timeout:  5 * time.Second,
		Logger:   log.New(io.Discard, "", 0),
	}
	saver := &memSaver{}
	cfg.Saver = saver
	if srv.user != "" {
		cfg.Username = srv.user
		cfg.Password = func(context.Context) (string, error) { return srv.pass, nil }
	}
	if mod != nil {
		mod(&cfg)
	}
	return &senderEnv{srv: srv, saver: saver, cfg: cfg}
}

func (e *senderEnv) open(t *testing.T) *Sender {
	t.Helper()
	s, err := NewSender(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// waitState はジョブが want のどれかになるまで待つ。
func waitState(t *testing.T, s *Sender, id mailcore.SendJobID, want ...mailcore.SendState) mailcore.SendJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, err := s.Job(context.Background(), id)
		if err == nil {
			for _, w := range want {
				if j.State == w {
					return j
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s: state %v (err %v), want %v", id, j.State, j.LastError, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ---- テスト ----

func TestBuildMessage(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "report.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4 binary \x00\x01\x02"), 0600)
	txt := filepath.Join(dir, "a.txt")
	os.WriteFile(txt, []byte("テキスト添付"), 0600)
	d := draft()
	d.Attachments = []mailcore.DraftAttachment{{Path: pdf, Name: "報告書 2026年12月.pdf"}, {Path: txt}}
	b, err := BuildMessage(d, BuildOptions{MessageID: "abc.gemail@example.jp", InReplyTo: "orig@example.com",
		Date: time.Date(2026, 12, 17, 22, 0, 0, 0, time.FixedZone("JST", 9*3600))})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b.Raw)
	if want := []string{"taro@example.jp"}; b.From != want[0] {
		t.Errorf("envelope from %q", b.From)
	}
	if want := []string{"alice@example.com", "bob@example.com", "suzuki@example.jp", "secret@example.org"}; !reflect.DeepEqual(b.Rcpt, want) {
		t.Errorf("rcpt %q", b.Rcpt)
	}
	if strings.Contains(raw, "secret@example.org") || strings.Contains(strings.ToLower(raw), "\nbcc:") {
		t.Errorf("Bcc leaked into the message:\n%s", raw)
	}
	// Bcc は送信済みの写しのためにだけ、別に返る
	if b.Bcc != "Bcc: <secret@example.org>, <Alice@example.com>\r\n" {
		t.Errorf("Bcc header for the sent copy %q", b.Bcc)
	}
	// ヘッダは 7 ビット
	hdr, _, _ := strings.Cut(raw, "\r\n\r\n")
	for i := 0; i < len(hdr); i++ {
		if hdr[i] >= 0x80 {
			t.Fatalf("8-bit header:\n%s", hdr)
		}
	}
	for _, l := range strings.Split(hdr, "\r\n") {
		if len(l) > 78 {
			t.Errorf("header line too long (%d): %s", len(l), l)
		}
	}
	if !strings.Contains(raw, "\r\n") || strings.Contains(strings.ReplaceAll(raw, "\r\n", ""), "\n") {
		t.Error("line endings are not CRLF")
	}

	// 読み戻す
	mr, err := mail.CreateReader(bytes.NewReader(b.Raw))
	if err != nil {
		t.Fatal(err)
	}
	h := mr.Header
	if s, _ := h.Subject(); s != d.Subject {
		t.Errorf("Subject %q", s)
	}
	from, _ := h.AddressList("From")
	to, _ := h.AddressList("To")
	cc, _ := h.AddressList("Cc")
	rt, _ := h.AddressList("Reply-To")
	if from[0].Name != "山田 太郎" || len(to) != 2 || cc[0].Name != "鈴木" || rt[0].Address != "reply@example.jp" {
		t.Errorf("addresses %v %v %v %v", from, to, cc, rt)
	}
	if id, _ := h.MessageID(); id != "abc.gemail@example.jp" {
		t.Errorf("Message-ID %q", id)
	}
	if l, _ := h.MsgIDList("In-Reply-To"); !reflect.DeepEqual(l, []string{"orig@example.com"}) {
		t.Errorf("In-Reply-To %v", l)
	}
	var names []string
	var bodies []string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(p.Body)
		switch ph := p.Header.(type) {
		case *mail.InlineHeader:
			bodies = append(bodies, string(data))
		case *mail.AttachmentHeader:
			n, _ := ph.Filename()
			names = append(names, n)
			bodies = append(bodies, string(data))
		}
	}
	if !reflect.DeepEqual(names, []string{"報告書 2026年12月.pdf", "a.txt"}) {
		t.Errorf("attachment names %q", names)
	}
	if len(bodies) != 3 || bodies[0] != strings.ReplaceAll(d.Body, "\n", "\r\n") || bodies[1] != "%PDF-1.4 binary \x00\x01\x02" || bodies[2] != "テキスト添付" {
		t.Errorf("bodies %q", bodies)
	}
	if !strings.Contains(raw, "filename*=") || !strings.Contains(raw, `name="=?UTF-8?b?`) && !strings.Contains(raw, `name="=?UTF-8?B?`) {
		t.Errorf("attachment name not encoded with RFC 2231 and RFC 2047:\n%s", raw)
	}
	if !strings.Contains(raw, "Content-Type: application/pdf") || !strings.Contains(raw, "Content-Type: text/plain; charset=utf-8; name=a.txt") && !strings.Contains(raw, "a.txt") {
		t.Errorf("content types:\n%s", raw)
	}
}

func TestHeaderInjection(t *testing.T) {
	for name, mod := range map[string]func(*mailcore.Draft){
		"subject":    func(d *mailcore.Draft) { d.Subject = "hi\r\nBcc: evil@example.com" },
		"subject LF": func(d *mailcore.Draft) { d.Subject = "hi\nX-Evil: 1" },
		"to name":    func(d *mailcore.Draft) { d.To[0].Name = "Alice\r\nBcc: evil@example.com" },
		"to address": func(d *mailcore.Draft) { d.To[0].Address = "alice@example.com\r\nRCPT TO:<evil@example.com>" },
		"from name":  func(d *mailcore.Draft) { d.From.Name = "x\ny" },
		"reply-to":   func(d *mailcore.Draft) { d.ReplyTo[0].Address = "a@b\r\n" },
		"NUL":        func(d *mailcore.Draft) { d.Subject = "a\x00b" },
		"attachment": func(d *mailcore.Draft) {
			d.Attachments = []mailcore.DraftAttachment{{Path: "/dev/null", Name: "a\r\nContent-Type: text/html"}}
		},
	} {
		d := draft()
		mod(&d)
		_, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp"})
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !errors.Is(err, ErrHeaderInjection) && !strings.Contains(err.Error(), "invalid address") {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := draft()
	d.To = []mailcore.Address{{Address: "not an address"}}
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp"}); err == nil {
		t.Error("invalid address accepted")
	}
	d = draft()
	d.To, d.Cc, d.Bcc = nil, nil, nil
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp"}); err == nil {
		t.Error("no recipients accepted")
	}

	// Submit も拒否し、ジョブを作らない（何も送らない）
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	defer s.Close()
	d = draft()
	d.Subject = "x\r\nBcc: evil@example.com"
	_, err := s.Submit(context.Background(), d, "")
	var me *mailcore.Error
	if !errors.As(err, &me) || me.Kind != mailcore.KindInvalid {
		t.Errorf("Submit: %v", err)
	}
	if jobs, _ := s.Jobs(context.Background()); len(jobs) != 0 {
		t.Errorf("jobs %v", jobs)
	}
	time.Sleep(50 * time.Millisecond)
	if len(srv.received()) != 0 {
		t.Error("sent a message with a header injection")
	}
}

func TestSendAndSave(t *testing.T) {
	srv := &mockSMTP{user: "taro", pass: "pw"}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	deleted := ""
	e.cfg.DeleteDraft = func(_ context.Context, id mailcore.MessageID) error { deleted = string(id); return nil }
	s := e.open(t)
	defer s.Close()
	ch, cancel := s.Watch()
	defer cancel()

	j, err := s.Submit(context.Background(), draft(), "draft-1")
	if err != nil {
		t.Fatal(err)
	}
	j = waitState(t, s, j.ID, mailcore.SendSaved, mailcore.SendFailed, mailcore.SendUnknown)
	if j.State != mailcore.SendSaved || j.Sent != "sent-1" {
		t.Fatalf("job %+v", j)
	}
	got := srv.received()
	if len(got) != 1 {
		t.Fatalf("received %d", len(got))
	}
	r := got[0]
	if r.From != "taro@example.jp" || r.User != "taro" ||
		!reflect.DeepEqual(r.Rcpt, []string{"alice@example.com", "bob@example.com", "suzuki@example.jp", "secret@example.org"}) {
		t.Errorf("envelope %+v", r)
	}
	if strings.Contains(r.Data, "secret@example.org") {
		t.Error("Bcc in the sent data")
	}
	// 送信済みに保存したものは、Bcc ヘッダが付くことのほかは送ったものと同じ
	saved, ok := strings.CutPrefix(string(e.saver.saved[0]), "Bcc: <secret@example.org>, <Alice@example.com>\r\n")
	if !ok {
		t.Errorf("the saved copy lacks Bcc:\n%s", e.saver.saved[0])
	}
	if strings.ReplaceAll(saved, "\r\n", "\n") != strings.ReplaceAll(r.Data, "\r\n", "\n") {
		t.Errorf("saved message differs from the sent one:\n%q\n%q", saved, r.Data)
	}
	if deleted != "draft-1" {
		t.Errorf("draft not deleted: %q", deleted)
	}
	if jobs, _ := s.Jobs(context.Background()); len(jobs) != 0 {
		t.Errorf("unfinished jobs %v", jobs)
	}
	var states []mailcore.SendState
	for len(ch) > 0 {
		states = append(states, (<-ch).State)
	}
	if want := []mailcore.SendState{mailcore.SendQueued, mailcore.SendSending, mailcore.SendSent, mailcore.SendSaved}; !reflect.DeepEqual(states, want) {
		t.Errorf("watched states %v", states)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.StateDir, string(j.ID), "message.eml")); !os.IsNotExist(err) {
		t.Errorf("message.eml left: %v", err)
	}
}

func TestDoubleSendPrevention(t *testing.T) {
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	ctx := context.Background()
	j1, err := s.Submit(ctx, draft(), "draft-1")
	if err != nil {
		t.Fatal(err)
	}
	j2, _ := s.Submit(ctx, draft(), "draft-1") // 送信ボタンを 2 回押した
	if j1.ID != j2.ID {
		t.Errorf("different jobs %s %s", j1.ID, j2.ID)
	}
	waitState(t, s, j1.ID, mailcore.SendSaved)
	j3, _ := s.Submit(ctx, draft(), "draft-1") // 完了後にもう一度
	if j3.ID != j1.ID || j3.State != mailcore.SendSaved {
		t.Errorf("resubmit after saved: %+v", j3)
	}
	// 下書き ID が無くても、同じ内容なら同じジョブ
	j4, _ := s.Submit(ctx, draft(), "")
	j5, _ := s.Submit(ctx, draft(), "")
	if j4.ID != j5.ID || j4.ID == j1.ID {
		t.Errorf("content-based ids %s %s", j4.ID, j5.ID)
	}
	waitState(t, s, j4.ID, mailcore.SendSaved)
	s.Close()
	// 再起動しても送り直さない
	s = e.open(t)
	defer s.Close()
	j6, _ := s.Submit(ctx, draft(), "draft-1")
	if j6.State != mailcore.SendSaved {
		t.Errorf("after restart: %+v", j6)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(srv.received()); n != 2 {
		t.Errorf("server received %d messages, want 2", n)
	}
	// Message-ID はジョブ ID から作る（同じ下書きなら同じ）
	if !strings.Contains(srv.received()[0].Data, string(j1.ID)+".gemail@example.jp") {
		t.Errorf("Message-ID not derived from the job id")
	}
}

// saved を記録した後、本体（message.eml）を消す前に止まった場合：再起動で本体を消し、送り直さない。
func TestRestartRemovesLeftoverMessage(t *testing.T) {
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	j, err := s.Submit(context.Background(), draft(), "d")
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendSaved)
	s.Close()
	eml := filepath.Join(e.cfg.StateDir, string(j.ID), "message.eml")
	if err := os.WriteFile(eml, []byte("left over"), 0o600); err != nil {
		t.Fatal(err)
	}
	s = e.open(t)
	defer s.Close()
	if _, err := os.Stat(eml); !os.IsNotExist(err) {
		t.Errorf("message.eml of a saved job was not removed on start: %v", err)
	}
	if got, _ := s.Job(context.Background(), j.ID); got.State != mailcore.SendSaved {
		t.Errorf("state after restart %v", got.State)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(srv.received()); n != 1 {
		t.Errorf("server received %d messages, want 1", n)
	}
}

func TestSaveFailedDoesNotResend(t *testing.T) {
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	e.saver.fail = true
	s := e.open(t)
	defer s.Close()
	j, _ := s.Submit(context.Background(), draft(), "d")
	j = waitState(t, s, j.ID, mailcore.SendSaveFailed)
	if j.LastError == nil {
		t.Error("no LastError")
	}
	if jobs, _ := s.Jobs(context.Background()); len(jobs) != 1 {
		t.Errorf("Jobs %v", jobs)
	}
	e.saver.mu.Lock()
	e.saver.fail = false
	e.saver.mu.Unlock()
	if err := s.Retry(context.Background(), j.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendSaved)
	if n := len(srv.received()); n != 1 {
		t.Errorf("sent %d times", n)
	}
	if e.saver.count() != 1 {
		t.Errorf("saved %d", e.saver.count())
	}
}

func TestUnknownIsNotResent(t *testing.T) {
	srv := &mockSMTP{dataMode: "drop"}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	j, _ := s.Submit(context.Background(), draft(), "d")
	j = waitState(t, s, j.ID, mailcore.SendUnknown, mailcore.SendSaved, mailcore.SendFailed)
	if j.State != mailcore.SendUnknown {
		t.Fatalf("state %v (%v)", j.State, j.LastError)
	}
	s.Close()
	srv.set(func() { srv.dataMode = "" })
	s = e.open(t) // 再起動しても自動では送らない
	defer s.Close()
	time.Sleep(100 * time.Millisecond)
	if j, _ = s.Job(context.Background(), j.ID); j.State != mailcore.SendUnknown || len(srv.received()) != 1 {
		t.Fatalf("after restart: %v, received %d", j.State, len(srv.received()))
	}
	if err := s.Retry(context.Background(), j.ID, false); err == nil {
		t.Error("Retry without force accepted an unknown job")
	}
	if err := s.Retry(context.Background(), j.ID, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendSaved)
	if n := len(srv.received()); n != 2 {
		t.Errorf("received %d", n)
	}
}

func TestCrashWhileSendingBecomesUnknown(t *testing.T) {
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	j, _ := s.Submit(context.Background(), draft(), "d")
	waitState(t, s, j.ID, mailcore.SendSaved)
	s.Close()
	// sending のまま止まったことにする
	p := filepath.Join(e.cfg.StateDir, string(j.ID), "job.json")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, bytes.Replace(b, []byte(`"saved"`), []byte(`"sending"`), 1), 0600)
	s = e.open(t)
	defer s.Close()
	time.Sleep(100 * time.Millisecond)
	if j, _ = s.Job(context.Background(), j.ID); j.State != mailcore.SendUnknown {
		t.Errorf("state %v", j.State)
	}
	if n := len(srv.received()); n != 1 {
		t.Errorf("received %d", n)
	}
}

func TestRejectedAndRetry(t *testing.T) {
	srv := &mockSMTP{rejectRcpt: "bob@example.com"}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	defer s.Close()
	j, _ := s.Submit(context.Background(), draft(), "d")
	j = waitState(t, s, j.ID, mailcore.SendFailed)
	if !strings.Contains(j.LastError.Error(), "no such user") {
		t.Errorf("LastError %v", j.LastError)
	}
	srv.set(func() { srv.rejectRcpt = ""; srv.dataMode = "reject" })
	s.Retry(context.Background(), j.ID, false)
	waitState(t, s, j.ID, mailcore.SendFailed)
	srv.set(func() { srv.dataMode = "" })
	s.Retry(context.Background(), j.ID, false)
	waitState(t, s, j.ID, mailcore.SendSaved)
	if n := len(srv.received()); n != 1 {
		t.Errorf("received %d", n)
	}
	// Cancel：送っていないものだけ
	if err := s.Cancel(context.Background(), j.ID); err == nil {
		t.Error("cancelled a saved job")
	}
}

func TestTLSAndAuth(t *testing.T) {
	cert := testcert.New(t)
	for _, tc := range []struct {
		mode  string
		sec   Security
		auth  string
		mechs []string
	}{
		{"starttls", SecurityStartTLS, "", []string{sasl.Plain, sasl.Login}},
		{"tls", SecurityTLS, "", []string{sasl.Login}}, // PLAIN が無ければ LOGIN
		{"tls", SecurityTLS, "login", nil},
	} {
		t.Run(tc.mode+"-"+tc.auth, func(t *testing.T) {
			srv := &mockSMTP{user: "taro", pass: "pw", mechs: tc.mechs}
			e := newSenderEnv(t, srv, srv.start(t, cert, tc.mode), func(c *Config) {
				c.Security, c.RootCAs, c.Auth = tc.sec, cert.Pool, tc.auth
			})
			s := e.open(t)
			defer s.Close()
			j, _ := s.Submit(context.Background(), draft(), "d")
			if j = waitState(t, s, j.ID, mailcore.SendSaved, mailcore.SendFailed); j.State != mailcore.SendSaved {
				t.Errorf("%v %v", j.State, j.LastError)
			}
		})
	}
	// 信頼できない証明書なら送らない（failed）
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, cert, "tls"), func(c *Config) { c.Security = SecurityTLS })
	s := e.open(t)
	defer s.Close()
	j, _ := s.Submit(context.Background(), draft(), "d")
	if j = waitState(t, s, j.ID, mailcore.SendFailed, mailcore.SendSaved); j.State != mailcore.SendFailed {
		t.Errorf("untrusted certificate: %v", j.State)
	}
	// パスワード違い
	srv2 := &mockSMTP{user: "taro", pass: "pw"}
	e2 := newSenderEnv(t, srv2, srv2.start(t, nil, ""), func(c *Config) {
		c.Password = func(context.Context) (string, error) { return "wrong", nil }
	})
	s2 := e2.open(t)
	defer s2.Close()
	j, _ = s2.Submit(context.Background(), draft(), "d")
	if j = waitState(t, s2, j.ID, mailcore.SendFailed, mailcore.SendSaved); j.State != mailcore.SendFailed {
		t.Errorf("wrong password: %v", j.State)
	}
	// none は loopback のみ
	if _, err := NewSender(Config{Server: "192.0.2.1:25", Security: SecurityNone, StateDir: t.TempDir(), Saver: &memSaver{}}); err == nil {
		t.Error("security none to a non-loopback server accepted")
	}
}

func TestBuildDraftOptions(t *testing.T) {
	d := mailcore.Draft{From: mailcore.Address{Address: "a@example.com"}, Subject: "下書き",
		Bcc: []mailcore.Address{{Address: "hidden@example.com"}}}
	b, err := BuildMessage(d, BuildOptions{MessageID: "x@y", Draft: true, InReplyTo: "p@q", References: []string{"r@s", "p@q"},
		Extra: []mailcore.Header{{Name: "X-Gemail-Draft-Kind", Value: "reply"}}})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b.Raw)
	for _, want := range []string{"Bcc: <hidden@example.com>", "In-Reply-To: <p@q>", "References: <r@s> <p@q>", "X-Gemail-Draft-Kind: reply"} {
		if !strings.Contains(raw, want) {
			t.Errorf("draft lacks %q:\n%s", want, raw)
		}
	}
	if _, err := BuildMessage(mailcore.Draft{From: d.From}, BuildOptions{MessageID: "x@y"}); err == nil {
		t.Error("no recipients accepted outside drafts")
	}
	d.To = []mailcore.Address{{Address: "b@example.com"}}
	for _, name := range []string{"Subject", "X-Bad: y", "X-A\r\nB"} {
		if _, err := BuildMessage(d, BuildOptions{MessageID: "x@y", Extra: []mailcore.Header{{Name: name, Value: "v"}}}); err == nil {
			t.Errorf("extra header %q accepted", name)
		}
	}
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@y", Extra: []mailcore.Header{{Name: "X-Ok", Value: "a\r\nB: c"}}}); err == nil {
		t.Error("header injection in an extra header accepted")
	}
	// 送信するものには Bcc を書かない
	b, _ = BuildMessage(d, BuildOptions{MessageID: "x@y"})
	if strings.Contains(string(b.Raw), "hidden@") {
		t.Error("Bcc written in a message to send")
	}
}
