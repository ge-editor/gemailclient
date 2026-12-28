package pop3

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/internal/mockpop3"
	"github.com/ge-editor/gemailclient/maildir"
	"github.com/ge-editor/gemailclient/rules"
)

const testRules = `
[[rule]]
name = "請求"
account = "test"
stop = true
[rule.if]
subject = ["請求", "invoice"]
[rule.then]
move = "仕事/請求"
seen = true
flagged = true
keywords = ["$billing"]

[[rule]]
account = "*"
name = "日本語"
[rule.if]
from = ["山田"]
[rule.then]
keywords = ["$jp"]

[[rule]]
name = "他のアカウント"
account = "other"
[rule.if]
subject = ["one"]
[rule.then]
move = "Other"
`

func mustRules(t *testing.T, s string) func() *rules.Rules {
	r, err := rules.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return func() *rules.Rules { return r }
}

// 規則に合ったメールは移動先（無ければ作って購読）にフラグ・キーワード付きで置き、合わないものは INBOX。
func TestFetchRules(t *testing.T) {
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: mail("one")}, &mockpop3.Message{UID: "u2", Body: mail("invoice 12")},
		&mockpop3.Message{UID: "u3", Body: jpMail})
	e := newEnv(t, srv, nil)
	e.f.Rules = mustRules(t, testRules)
	var touched []string
	e.f.OnDeliver = func(l []string) { touched = l }
	if _, err := e.f.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := subjects(e.inbox(t)); len(got) != 2 || got[1] != "one" {
		t.Errorf("INBOX %q", got)
	}
	if !reflect.DeepEqual(touched, []string{"INBOX", "仕事.請求"}) {
		t.Errorf("OnDeliver %q", touched)
	}
	billing, err := e.store.Mailbox("仕事.請求")
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ := billing.Sync()
	if len(msgs) != 1 || msgs[0].Name.Flags() != "FS" || msgs[0].New {
		t.Fatalf("billing %+v", msgs)
	}
	kw, _ := maildir.ReadKeywords(billing.Dir)
	if l := msgs[0].Name.KeywordLetters(); len(l) != 1 || kw[l[0]-'a'] != "$billing" {
		t.Errorf("keywords %q %v", l, kw)
	}
	subs, _ := maildir.ReadSubscriptions(e.store.Root)
	if !strings.Contains(strings.Join(subs, ","), "仕事.請求") {
		t.Errorf("not subscribed: %v", subs)
	}
	// ISO-2022-JP の差出人の表示名（山田）にも合い、INBOX でキーワードだけ付く
	in, _ := e.store.Mailbox(maildir.Inbox)
	ims, _ := in.Sync()
	ikw, _ := maildir.ReadKeywords(in.Dir)
	found := false
	for _, m := range ims {
		if l := m.Name.KeywordLetters(); len(l) == 1 && ikw[l[0]-'a'] == "$jp" {
			found = true
		}
	}
	if !found {
		t.Errorf("no $jp keyword in INBOX: %v", ikw)
	}
	if _, err := e.store.Mailbox("Other"); err == nil {
		t.Error("rule of another account was applied")
	}
	// 対応表に配送先が残る
	if st := e.loadState(t); st.Messages["u2"].Mailbox != "仕事.請求" {
		t.Errorf("state %+v", st.Messages["u2"])
	}
}

// 移動先に置いた後・キーワードの前で止まっても、次の取得で同じところに 1 通だけ、キーワード付きで仕上がる。
func TestFetchRulesRecover(t *testing.T) {
	crash := errors.New("crash")
	for _, before := range []bool{true, false} {
		srv := &mockpop3.Server{}
		srv.Add(&mockpop3.Message{UID: "u1", Body: mail("invoice 1")})
		e := newEnv(t, srv, nil)
		e.f.Rules = mustRules(t, testRules)
		if before {
			e.f.hookBeforeCommit = func(string) error { return crash }
		} else {
			e.f.hookAfterCommit = func(string) error { return crash }
		}
		if _, err := e.f.Fetch(context.Background()); !errors.Is(err, crash) {
			t.Fatalf("err %v", err)
		}
		f := e.newFetcher(t) // 再起動。規則が無くなっても記録した配送先に仕上げる
		if _, err := f.Fetch(context.Background()); err != nil {
			t.Fatal(err)
		}
		b, err := e.store.Mailbox("仕事.請求")
		if err != nil {
			t.Fatal(err)
		}
		msgs, _ := b.Sync()
		kw, _ := maildir.ReadKeywords(b.Dir)
		if len(msgs) != 1 || msgs[0].Name.Flags() != "FS" || len(msgs[0].Name.KeywordLetters()) != 1 || kw[0] != "$billing" {
			t.Errorf("before=%v: %+v %v", before, msgs, kw)
		}
		if got := e.inbox(t); len(got) != 0 {
			t.Errorf("before=%v: INBOX %d", before, len(got))
		}
	}
}

// 本文の条件：all は件名と本文の両方、any はどちらか。迷惑メールの判定は、行き先の決まらなかったものだけ。
func TestFetchRulesBody(t *testing.T) {
	withBody := func(subject, body string) string {
		return "From: a@home.arpa\r\nSubject: " + subject + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n"
	}
	srv := &mockpop3.Server{}
	srv.Add(&mockpop3.Message{UID: "u1", Body: withBody("news 1", "配信停止はこちら")}, &mockpop3.Message{UID: "u2", Body: withBody("news 2", "こんにちは")},
		&mockpop3.Message{UID: "u3", Body: withBody("hello 3", "配信停止はこちら")}, &mockpop3.Message{UID: "u4", Body: withBody("hello 4", "合計 100 円")})
	e := newEnv(t, srv, nil)
	e.f.Rules = mustRules(t, `
[[rule]]
account = "*"
[rule.if]
subject = ["news"]
body = ["配信停止"]
[rule.then]
move = "Both"
[[rule]]
account = "*"
match = "any"
[rule.if]
subject = ["none"]
body = ["re:合計\\s*[0-9]+"]
[rule.then]
move = "Any"
`)
	judged := 0
	e.f.Judge = func(io.Reader) (string, []string, string) { judged++; return "", nil, "" }
	if _, err := e.f.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := e.loadState(t)
	for uid, want := range map[string]string{"u1": "Both", "u2": "", "u3": "", "u4": "Any"} {
		if got := st.Messages[uid].Mailbox; got != want {
			t.Errorf("%s: %q, want %q", uid, got, want)
		}
	}
	if judged != 2 {
		t.Errorf("judged %d", judged)
	}
}
