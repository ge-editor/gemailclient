package pop3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/internal/mockpop3"
	"github.com/ge-editor/gemailclient/internal/testcert"
	"github.com/ge-editor/gemailclient/maildir"
)

func mail(subject string) string {
	return "From: a@example.com\r\nTo: me@example.com\r\nSubject: " + subject +
		"\r\nMessage-ID: <" + subject + "@example.com>\r\n\r\nbody of " + subject + "\r\n.starts with a dot\r\n"
}

// jpMail は ISO-2022-JP のメール（件名「日本語のテスト」、本文「こんにちは」）。
const jpMail = "From: =?ISO-2022-JP?B?GyRCOzNFREJATzobKEI=?= <yamada@example.jp>\r\nTo: me@example.com\r\n" +
	"Subject: =?ISO-2022-JP?B?GyRCRnxLXDhsJE4lRiU5JUgbKEI=?=\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=ISO-2022-JP\r\n\r\n\x1b$B$3$s$K$A$O\x1b(B\r\n"

type env struct {
	srv   *mockpop3.Server
	store *maildir.Store
	f     *Fetcher
	acct  Account
}

func newEnv(t *testing.T, srv *mockpop3.Server, mod func(*Account)) *env {
	t.Helper()
	if srv.User == "" {
		srv.User, srv.Pass = "alice", "pw"
	}
	addr, err := srv.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	store, err := maildir.Open(filepath.Join(t.TempDir(), "Maildir"))
	if err != nil {
		t.Fatal(err)
	}
	acct := Account{Name: "test", Server: addr, Security: SecurityNone, Username: srv.User, Password: srv.Pass}
	if mod != nil {
		mod(&acct)
	}
	e := &env{srv: srv, store: store, acct: acct}
	e.f = e.newFetcher(t)
	return e
}

// newFetcher は同じ設定で Fetcher を作り直す（プロセスの再起動に相当）。
func (e *env) newFetcher(t *testing.T) *Fetcher {
	f, err := NewFetcher(e.acct, e.store, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// inbox は INBOX のメールの本文（LF）を UID 順に返す。
func (e *env) inbox(t *testing.T) []string {
	t.Helper()
	in, _ := e.store.Mailbox(maildir.Inbox)
	msgs, err := in.Sync()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range msgs {
		b, err := os.ReadFile(m.Path)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

func subjects(bodies []string) []string {
	var out []string
	for _, b := range bodies {
		for _, l := range strings.Split(b, "\n") {
			if strings.HasPrefix(l, "Subject: ") {
				out = append(out, strings.TrimPrefix(l, "Subject: "))
			}
		}
	}
	sort.Strings(out)
	return out
}

func lf(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func (e *env) loadState(t *testing.T) *state {
	t.Helper()
	st, err := loadState(statePath(e.store.Root, e.acct.Name), e.acct.Server, e.acct.Username)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestFetchNoDuplicates(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: jpMail})
	e := newEnv(t, srv, nil)
	delivered := 0
	e.f.OnDeliver = func([]string) { delivered++ }
	res, err := e.f.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Delivered != 2 || res.Deleted != 0 || delivered != 1 {
		t.Errorf("first fetch: %+v, OnDeliver %d", res, delivered)
	}
	got := e.inbox(t)
	if len(got) != 2 || got[0] != lf(mail("one")) || got[1] != lf(jpMail) {
		t.Errorf("INBOX = %q", got)
	}
	// ISO-2022-JP はバイト列のまま（ESC も含めて）保存され、W= は CRLF の大きさ
	in, _ := e.store.Mailbox(maildir.Inbox)
	msgs, _ := in.Sync()
	if w, _ := msgs[1].Name.VirtualSize(); w != int64(len(jpMail)) {
		t.Errorf("W= %d, want %d", w, len(jpMail))
	}
	if !msgs[1].New || msgs[1].UID != 2 {
		t.Errorf("delivered message %+v", msgs[1])
	}

	// もう一度：何も取らない
	res, err = e.f.Fetch(context.Background())
	if err != nil || res.Delivered != 0 || res.OnServer != 2 {
		t.Errorf("second fetch: %+v %v", res, err)
	}
	// 新着 1 通だけ取る。再起動した Fetcher（対応表はファイルから読む）でも同じ
	srv.Add(&mockpop3.Message{UID: "u3", Body: mail("three")})
	res, err = e.newFetcher(t).Fetch(context.Background())
	if err != nil || res.Delivered != 1 {
		t.Errorf("third fetch: %+v %v", res, err)
	}
	if got := subjects(e.inbox(t)); len(got) != 3 {
		t.Errorf("INBOX subjects %q", got)
	}
	// 対応表
	st := e.loadState(t)
	if len(st.Messages) != 3 {
		t.Fatalf("state %+v", st.Messages)
	}
	for u, se := range st.Messages {
		if se.State != entryDelivered {
			t.Errorf("%s: %+v", u, se)
		}
		if _, err := in.Find(se.Key); err != nil {
			t.Errorf("%s: key %s not in Maildir: %v", u, se.Key, err)
		}
	}
	// サーバーに残っている（delete = never）
	if got := srv.UIDs(); !reflect.DeepEqual(got, []string{"u1", "u2", "u3"}) {
		t.Errorf("server %v", got)
	}
	for _, c := range srv.Commands() {
		if strings.HasPrefix(c, "DELE") {
			t.Errorf("DELE with delete = never: %v", srv.Commands())
		}
	}
}

// DELE は、そのメールが Maildir に保存され対応表が delivered になった後にだけ送る。
// 前の設定（name だけ）の対応表は、同じ値の id を足して name を変えても、そのまま使う。
func TestIDKeepsState(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: "Subject: one\r\n\r\nx\r\n"})
	e := newEnv(t, srv, nil) // Name: "test" だけ
	ctx := context.Background()
	if r, err := e.f.Fetch(ctx); err != nil || r.Delivered != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(e.store.Root, StateDirName, "test.json")); err != nil {
		t.Fatal(err)
	}
	e.acct.ID, e.acct.Name = "test", "自宅のメール"
	f := e.newFetcher(t)
	if a := f.Account(); a.Label() != "test (自宅のメール)" {
		t.Errorf("label %q", a.Label())
	}
	if r, err := f.Fetch(ctx); err != nil || r.Delivered != 0 {
		t.Fatalf("after changing the name: %+v %v", r, err)
	}
	// 違う id を足したら、取り直さずに知らせる
	e.acct.ID, e.acct.Name = "other", "test"
	if r, err := e.newFetcher(t).Fetch(ctx); err == nil || !strings.Contains(err.Error(), `set id = "test"`) || r.Delivered != 0 {
		t.Fatalf("a different id: %+v %v", r, err)
	}
	if n := len(e.inbox(t)); n != 1 {
		t.Errorf("INBOX has %d", n)
	}
	// 対応表を新しい id の名前に変えれば続けられる
	dir := filepath.Join(e.store.Root, StateDirName)
	if err := os.Rename(filepath.Join(dir, "test.json"), filepath.Join(dir, "other.json")); err != nil {
		t.Fatal(err)
	}
	if r, err := e.newFetcher(t).Fetch(ctx); err != nil || r.Delivered != 0 {
		t.Fatalf("after renaming the record: %+v %v", r, err)
	}
}

func TestDeleteOrder(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: mail("two")})
	var e *env
	var checked []string
	srv.OnDele = func(uid string) {
		st, err := loadState(statePath(e.store.Root, "test"), e.acct.Server, e.acct.Username)
		if err != nil {
			t.Error(err)
			return
		}
		se := st.Messages[uid]
		in, _ := e.store.Mailbox(maildir.Inbox)
		if se == nil || se.State != entryDelivered {
			t.Errorf("DELE %s before the state was persisted: %+v", uid, se)
		} else if _, err := in.Find(se.Key); err != nil {
			t.Errorf("DELE %s before it was in the Maildir", uid)
		}
		checked = append(checked, uid)
	}
	e = newEnv(t, srv, func(a *Account) { a.Delete = DeleteImmediately })
	res, err := e.f.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Delivered != 2 || res.Deleted != 2 || len(checked) != 2 {
		t.Errorf("%+v, DELE checked %v", res, checked)
	}
	if got := srv.UIDs(); len(got) != 0 {
		t.Errorf("left on server: %v", got)
	}
	// 全部の RETR の後に DELE、最後に QUIT
	var order []string
	for _, c := range srv.Commands() {
		order = append(order, strings.Fields(c)[0])
	}
	if got := strings.Join(order, " "); !strings.HasSuffix(got, "UIDL RETR RETR DELE DELE QUIT") {
		t.Errorf("command order %s", got)
	}
	// 次の取得でサーバーから消えた UIDL は対応表から消える
	if _, err := e.f.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := e.loadState(t); len(st.Messages) != 0 {
		t.Errorf("state after server deletion: %+v", st.Messages)
	}
	if got := e.inbox(t); len(got) != 2 {
		t.Errorf("INBOX has %d", len(got))
	}
}

func TestDeleteAfterDays(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")})
	e := newEnv(t, srv, func(a *Account) { a.Delete = DeleteAfterDays; a.DeleteAfterDays = 3 })
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	e.f.Now = func() time.Time { return now }
	if res, err := e.f.Fetch(context.Background()); err != nil || res.Deleted != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	now = now.Add(2 * 24 * time.Hour)
	if res, _ := e.f.Fetch(context.Background()); res.Deleted != 0 {
		t.Errorf("deleted after 2 days: %+v", res)
	}
	now = now.Add(24 * time.Hour)
	if res, _ := e.f.Fetch(context.Background()); res.Deleted != 1 || res.Delivered != 0 {
		t.Errorf("after 3 days: %+v", res)
	}
	if len(srv.UIDs()) != 0 || len(e.inbox(t)) != 1 {
		t.Errorf("server %v inbox %d", srv.UIDs(), len(e.inbox(t)))
	}
}

// RETR の途中で切れたら、それまでの分は保存済み、切れたメールは保存も DELE もされず、
// 次の取得で 1 回だけ取れる。
func TestDisconnectDuringRetr(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: mail("two")},
		&mockpop3.Message{UID: "u3", Body: mail("three")})
	cut := true
	srv.CutRetr = func(uid string) bool { return uid == "u2" && cut }
	e := newEnv(t, srv, func(a *Account) { a.Delete = DeleteImmediately })
	if _, err := e.f.Fetch(context.Background()); err == nil {
		t.Fatal("fetch over a cut connection succeeded")
	}
	if got := subjects(e.inbox(t)); !reflect.DeepEqual(got, []string{"one"}) {
		t.Errorf("after cut: %q", got)
	}
	if got := srv.UIDs(); len(got) != 3 {
		t.Errorf("server lost messages (DELE without QUIT must not apply): %v", got)
	}
	in, _ := e.store.Mailbox(maildir.Inbox)
	if tmp, _ := os.ReadDir(filepath.Join(in.Dir, "tmp")); len(tmp) != 0 {
		t.Errorf("partial file left in tmp/: %v", tmp)
	}
	cut = false
	res, err := e.f.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Delivered != 2 || res.Deleted != 3 {
		t.Errorf("resume: %+v", res)
	}
	if got := subjects(e.inbox(t)); !reflect.DeepEqual(got, []string{"one", "three", "two"}) {
		t.Errorf("after resume: %q", got)
	}
}

// 配送の途中で止まった（クラッシュした）場合：次の取得で重複も消失もしない。
func TestCrashRecovery(t *testing.T) {
	crash := errors.New("simulated crash")
	for _, tc := range []struct {
		name  string
		setup func(f *Fetcher)
	}{
		{"before rename to new/", func(f *Fetcher) {
			f.hookBeforeCommit = func(uidl string) error {
				if uidl == "u2" {
					return crash
				}
				return nil
			}
		}},
		{"after rename, before state", func(f *Fetcher) {
			f.hookAfterCommit = func(uidl string) error {
				if uidl == "u2" {
					return crash
				}
				return nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := &mockpop3.Server{}
			srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: mail("two")},
				&mockpop3.Message{UID: "u3", Body: mail("three")})
			e := newEnv(t, srv, func(a *Account) { a.Delete = DeleteImmediately })
			tc.setup(e.f)
			if _, err := e.f.Fetch(context.Background()); !errors.Is(err, crash) {
				t.Fatalf("err = %v", err)
			}
			if st := e.loadState(t); st.Messages["u2"] == nil || st.Messages["u2"].State != entryDelivering {
				t.Fatalf("state after crash: %+v", st.Messages["u2"])
			}
			if len(srv.UIDs()) != 3 {
				t.Fatal("DELE happened before the crash")
			}
			// 再起動
			res, err := e.newFetcher(t).Fetch(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := subjects(e.inbox(t)); !reflect.DeepEqual(got, []string{"one", "three", "two"}) {
				t.Errorf("INBOX after recovery: %q (%+v)", got, res)
			}
			if len(srv.UIDs()) != 0 {
				t.Errorf("not deleted after recovery: %v", srv.UIDs())
			}
		})
	}
}

func TestNoUIDL(t *testing.T) {
	srv := &mockpop3.Server{NoUIDL: true}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: mail("two")})
	e := newEnv(t, srv, nil)
	if _, err := e.f.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "UIDL") {
		t.Errorf("delete = never with a UIDL-less server: %v", err)
	}
	if len(e.inbox(t)) != 0 {
		t.Error("fetched without UIDL and delete = never")
	}
	e.acct.Delete = DeleteImmediately
	res, err := e.newFetcher(t).Fetch(context.Background())
	if err != nil || res.Delivered != 2 || res.Deleted != 2 || len(srv.UIDs()) != 0 {
		t.Errorf("%+v %v server %v", res, err, srv.UIDs())
	}
}

func TestTLSAndAuth(t *testing.T) {
	cert := testcert.New(t)
	for _, tc := range []struct {
		name string
		srv  *mockpop3.Server
		sec  Security
		apop bool
	}{
		{"pop3s", &mockpop3.Server{TLS: cert.Server}, SecurityTLS, false},
		{"stls", &mockpop3.Server{STLS: cert.Server}, SecurityStartTLS, false},
		{"apop", &mockpop3.Server{STLS: cert.Server}, SecurityStartTLS, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")})
			e := newEnv(t, tc.srv, func(a *Account) { a.Security = tc.sec; a.CAFile = cert.CAFile; a.APOP = tc.apop })
			if res, err := e.f.Fetch(context.Background()); err != nil || res.Delivered != 1 {
				t.Errorf("%+v %v", res, err)
			}
			cmds := strings.Join(tc.srv.Commands(), "|")
			if tc.apop != strings.Contains(cmds, "APOP ***") {
				t.Errorf("commands %s", cmds)
			}
		})
	}
	// 証明書を検証する（CA を渡さなければ失敗する）
	srv := &mockpop3.Server{TLS: cert.Server}
	e := newEnv(t, srv, func(a *Account) { a.Security = SecurityTLS })
	if _, err := e.f.Fetch(context.Background()); err == nil {
		t.Error("connected to a server with an untrusted certificate")
	}
	// STLS の無いサーバーに starttls で接続したら、平文で認証せずに失敗する
	srv2 := &mockpop3.Server{}
	e2 := newEnv(t, srv2, func(a *Account) { a.Security = SecurityStartTLS; a.CAFile = cert.CAFile })
	if _, err := e2.f.Fetch(context.Background()); err == nil {
		t.Error("starttls without STLS succeeded")
	}
	for _, c := range srv2.Commands() {
		if strings.HasPrefix(c, "USER") || strings.HasPrefix(c, "PASS") {
			t.Errorf("sent credentials without TLS: %v", srv2.Commands())
		}
	}
	// パスワードが違う
	srv3 := &mockpop3.Server{}
	e3 := newEnv(t, srv3, func(a *Account) { a.Password = "wrong" })
	if _, err := e3.f.Fetch(context.Background()); err == nil || strings.Contains(err.Error(), "wrong") {
		t.Errorf("wrong password: %v", err)
	}
}

func TestPasswordSources(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")})
	t.Setenv("GEMAIL_TEST_POP3_PW", "pw")
	e := newEnv(t, srv, func(a *Account) { a.Password = ""; a.PasswordEnv = "GEMAIL_TEST_POP3_PW" })
	if _, err := e.f.Fetch(context.Background()); err != nil {
		t.Errorf("password_env: %v", err)
	}
	pf := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(pf, []byte("pw\n"), 0600)
	e.acct.PasswordEnv, e.acct.PasswordFile = "", pf
	if _, err := e.newFetcher(t).Fetch(context.Background()); err != nil {
		t.Errorf("password_file: %v", err)
	}
	bad := e.acct
	bad.Password = "x"
	if err := bad.Validate(); err == nil {
		t.Error("two password sources accepted")
	}
	bad = e.acct
	bad.Server = "192.0.2.1:110"
	bad.Security = SecurityNone
	if err := bad.Validate(); err == nil {
		t.Error("security = none to a non-loopback server accepted")
	}
}

// 対応表のサーバーや利用者が設定と違えば、取りこぼしや誤った DELE を避けて止まる。
func TestStateMismatch(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")})
	e := newEnv(t, srv, nil)
	if _, err := e.f.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.acct.Username = "bob"
	if _, err := e.newFetcher(t).Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "belongs to") {
		t.Errorf("err = %v", err)
	}
	b, _ := os.ReadFile(statePath(e.store.Root, "test"))
	if !bytes.Contains(b, []byte(`"u1"`)) {
		t.Errorf("state file: %s", b)
	}
}
