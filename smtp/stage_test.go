package smtp

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/internal/testcert"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 失敗の文に、アカウント（ID と表示名）・サーバー・段階が入り、パスワードは入らない。
func TestErrorStages(t *testing.T) {
	cert := testcert.New(t)
	const secret = "s3cret-pass-XYZ"
	closed := func() string { // つながらないポート
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		a := l.Addr().String()
		l.Close()
		return a
	}
	for _, tc := range []struct {
		name  string
		srv   *mockSMTP
		addr  func(*mockSMTP) string
		mod   func(*Config)
		stage Stage
		state mailcore.SendState
	}{
		{"connect", &mockSMTP{}, func(*mockSMTP) string { return closed() }, nil, StageConnect, mailcore.SendFailed},
		{"tls", &mockSMTP{}, func(m *mockSMTP) string { return m.start(t, cert, "tls") }, // 信頼しない証明書
			func(c *Config) { c.Security = SecurityTLS }, StageTLS, mailcore.SendFailed},
		{"starttls", &mockSMTP{}, func(m *mockSMTP) string { return m.start(t, cert, "starttls") },
			func(c *Config) { c.Security = SecurityStartTLS }, StageStartTLS, mailcore.SendFailed},
		{"auth", &mockSMTP{user: "taro", pass: "pw"}, func(m *mockSMTP) string { return m.start(t, nil, "") },
			func(c *Config) { c.Password = func(context.Context) (string, error) { return secret, nil } }, StageAuth, mailcore.SendFailed},
		{"password", &mockSMTP{user: "taro", pass: "pw"}, func(m *mockSMTP) string { return m.start(t, nil, "") },
			func(c *Config) {
				c.Password = func(context.Context) (string, error) { return "", errors.New("keyring lookup failed") }
			}, StageAuth, mailcore.SendFailed},
		{"rcpt", &mockSMTP{rejectRcpt: "bob@example.com"}, func(m *mockSMTP) string { return m.start(t, nil, "") }, nil, StageRcpt, mailcore.SendFailed},
		{"data", &mockSMTP{dataMode: "reject"}, func(m *mockSMTP) string { return m.start(t, nil, "") }, nil, StageData, mailcore.SendFailed},
		{"data-unknown", &mockSMTP{dataMode: "drop"}, func(m *mockSMTP) string { return m.start(t, nil, "") }, nil, StageData, mailcore.SendUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := tc.addr(tc.srv)
			e := newSenderEnv(t, tc.srv, addr, func(c *Config) {
				c.AccountName = "自宅"
				if tc.mod != nil {
					tc.mod(c)
				}
			})
			s := e.open(t)
			defer s.Close()
			j, _ := s.Submit(context.Background(), draft(), "d")
			j = waitState(t, s, j.ID, mailcore.SendFailed, mailcore.SendUnknown, mailcore.SendSaved)
			if j.State != tc.state {
				t.Fatalf("state %v (%v)", j.State, j.LastError)
			}
			msg := j.LastError.Error()
			want := "アカウント home（自宅）、SMTP " + addr + "、" + tc.stage.String() + " で失敗: "
			if !strings.HasPrefix(msg, want) {
				t.Errorf("LastError %q\nwant prefix %q", msg, want)
			}
			if strings.Contains(msg, "mailcore:") {
				t.Errorf("internal prefix in the error: %q", msg)
			}
			if tc.name == "auth" && mailcore.KindOf(j.LastError) != mailcore.KindAuth && !strings.Contains(msg, "535") {
				t.Errorf("auth error: %q", msg)
			}
			if strings.Contains(msg, secret) {
				t.Errorf("password in the error: %q", msg)
			}
			if j.Server != addr || j.From != "taro@example.jp" {
				t.Errorf("job server %q from %q", j.Server, j.From)
			}
		})
	}
	// 送信済みへの保存の失敗
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	e.saver.fail = true
	s := e.open(t)
	defer s.Close()
	j, _ := s.Submit(context.Background(), draft(), "d")
	j = waitState(t, s, j.ID, mailcore.SendSaveFailed)
	if got := j.LastError.Error(); got != "アカウント home、送信済みへの保存（IMAP） で失敗: APPEND failed" {
		t.Errorf("save failed: %q", got)
	}
}

// Drain は送信中のものを最後まで送らせ、まだ取っていないジョブは queued のまま次の Sender に残す。
func TestDrain(t *testing.T) {
	srv := &mockSMTP{}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	s := e.open(t)
	j, _ := s.Submit(context.Background(), draft(), "d")
	waitState(t, s, j.ID, mailcore.SendSaved)
	if err := s.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	d2 := draft()
	d2.Subject = "after drain"
	j2, err := s.Submit(context.Background(), d2, "d2")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Job(context.Background(), j2.ID); got.State != mailcore.SendQueued {
		t.Errorf("drained sender sent: %v", got.State)
	}
	s.Close()
	s2 := e.open(t) // 同じ StateDir
	defer s2.Close()
	waitState(t, s2, j2.ID, mailcore.SendSaved)
	if n := len(srv.received()); n != 2 {
		t.Errorf("received %d", n)
	}
}

// 失敗の文は今の言語で出る（en）。段階の名前は全部カタログにある。
func TestErrorEnglish(t *testing.T) {
	i18n.SetLang(i18n.English)
	defer i18n.SetLang(i18n.Japanese)
	e := &Error{Account: "home", AccountName: "Home PC", Server: "smtp.home.arpa:587", Stage: StageAuth, Err: errors.New("535 denied")}
	if got, want := e.Error(), "account home (Home PC), SMTP smtp.home.arpa:587: failed at authentication: 535 denied"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	e = &Error{Account: "home", Stage: StageSave, Err: errors.New("APPEND failed")}
	if got, want := e.Error(), "account home: failed at saving to Sent (IMAP): APPEND failed"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	for _, l := range i18n.Langs {
		i18n.SetLang(l)
		for _, s := range Stages {
			if got := s.String(); got == "" || strings.HasPrefix(got, "smtp.stage.") {
				t.Errorf("%s: no name for stage %q (%q)", l, s, got)
			}
		}
	}
}
