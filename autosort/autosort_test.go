package autosort

import (
	"context"
	"encoding/base64"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/core"
	"github.com/ge-editor/gemailclient/rules"
)

const testRules = `
[[rule]]
account = "*"
name = "請求"
stop = true
[rule.if]
subject = ["請求"]
[rule.then]
move = "仕事/請求"
seen = true
keywords = ["$billing"]

[[rule]]
account = "*"
name = "ML"
[[rule.if.header]]
name = "List-Id"
value = "*<dev.lists.home.arpa>"
[rule.then]
move = "ML"
flagged = true
`

type env struct {
	c   *core.Core
	dir string
}

func setup(t *testing.T, watch bool) *env {
	t.Helper()
	srv := imaptest.StartProvider(t, nil)
	b, err := imapclient.New(imapclient.Config{Server: srv.Addr, Security: imapclient.SecurityNone, Username: srv.User,
		Password:     func(context.Context) (string, error) { return srv.Password, nil },
		PollInterval: 200 * time.Millisecond, Timeout: 5 * time.Second, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c, err := core.New(core.Options{StateDir: dir, NoWatch: !watch, Logger: log.New(io.Discard, "", 0),
		MinBackoff: 50 * time.Millisecond, MaxBackoff: 200 * time.Millisecond,
		Accounts: []core.AccountConfig{{ID: "home", DisplayName: "Home", Backend: b}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &env{c: c, dir: dir}
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func raw(subject, hdr string) string {
	return "From: =?UTF-8?B?" + b64("山田") + "?= <yamada@home.arpa>\r\nTo: me@home.arpa\r\nSubject: =?UTF-8?B?" +
		b64(subject) + "?=\r\nDate: Tue, 22 Dec 2026 10:00:00 +0900\r\n" + hdr + "\r\nbody\r\n"
}

func (e *env) add(t *testing.T, subject, hdr string) {
	t.Helper()
	in, err := e.c.SpecialMailbox(ctxT(t), "home", mailcore.UseInbox)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.Append(ctxT(t), in, strings.NewReader(raw(subject, hdr)), mailcore.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) list(t *testing.T, path string) []mailcore.Summary {
	t.Helper()
	ctx := ctxT(t)
	var id mailcore.MailboxID
	if path == "INBOX" {
		id, _ = e.c.SpecialMailbox(ctx, "home", mailcore.UseInbox)
	} else {
		boxes, err := e.c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, mb := range boxes {
			if strings.Join(mb.Path, "/") == path {
				id = mb.ID
			}
		}
		if id == "" {
			return nil
		}
	}
	p, err := e.c.List(ctx, id, mailcore.ListQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return p.Items
}

func mustRules(t *testing.T) *rules.Rules {
	r, err := rules.Parse(testRules)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// 今あるメールに当てる：MakePlan で数と行き先を見て、Apply で動かす（無い行き先は階層ごと作って購読）。
func TestPlanAndApply(t *testing.T) {
	e := setup(t, false)
	e.add(t, "12 月の請求", "")
	e.add(t, "build", "List-Id: Dev <dev.lists.home.arpa>\r\n")
	e.add(t, "hello", "")
	ctx := ctxT(t)
	plan, err := MakePlan(ctx, e.c, mustRules(t), "home", e.list(t, "INBOX"))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Checked != 3 || len(plan.Items) != 2 {
		t.Fatalf("plan %+v", plan)
	}
	if got := strings.Join(plan.Summarize().MoveList(), ","); got != "ML 1,仕事/請求 1" {
		t.Errorf("summary %q", got)
	}
	res := Apply(ctx, e.c, plan)
	if res.Err != nil || res.Failed != 0 || res.Moved["仕事/請求"] != 1 || res.Moved["ML"] != 1 {
		t.Fatalf("result %+v", res)
	}
	if in := e.list(t, "INBOX"); len(in) != 1 || in[0].Envelope.Subject != "hello" {
		t.Errorf("INBOX %+v", in)
	}
	b := e.list(t, "仕事/請求")
	if len(b) != 1 || !b[0].Has(mailcore.FlagSeen) || !b[0].Has("$billing") {
		t.Errorf("billing %+v", b)
	}
	if ml := e.list(t, "ML"); len(ml) != 1 || !ml[0].Has(mailcore.FlagFlagged) {
		t.Errorf("ML %+v", ml)
	}
	boxes, _ := e.c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
	for _, mb := range boxes {
		if strings.Join(mb.Path, "/") == "仕事/請求" && !mb.Subscribed {
			t.Error("created mailbox is not subscribed")
		}
	}
	// もう一度当てても、もう動かすものは無い
	plan, _ = MakePlan(ctx, e.c, mustRules(t), "home", e.list(t, "INBOX"))
	if len(plan.Items) != 0 {
		t.Errorf("second plan %+v", plan.Items)
	}
	// もう行き先にあるものは動かさない（行き先のメールボックスで当てたとき）
	plan, _ = MakePlan(ctx, e.c, mustRules(t), "home", e.list(t, "仕事/請求"))
	if plan.Checked != 1 || len(plan.Items) != 0 {
		t.Errorf("already there %+v", plan)
	}
	// 既に既読・キーワード付きのものには、その動作を外す（移動だけ残る）
	in, _ := e.c.SpecialMailbox(ctx, "home", mailcore.UseInbox)
	if _, err := e.c.Move(ctx, []mailcore.MessageID{b[0].ID}, in); err != nil {
		t.Fatal(err)
	}
	plan, _ = MakePlan(ctx, e.c, mustRules(t), "home", e.list(t, "INBOX"))
	if len(plan.Items) != 1 || plan.Items[0].Actions.Move != "仕事/請求" || plan.Items[0].Actions.Seen != nil || len(plan.Items[0].Actions.Keywords) != 0 {
		t.Errorf("already applied %+v", plan.Items)
	}
}

// 迷惑メールの指定を解除したメール（$NotJunk）は、規則に合っても迷惑メールのメールボックスに戻さない。
func TestNotJunkStays(t *testing.T) {
	e := setup(t, false)
	e.add(t, "広告 1", "")
	e.add(t, "広告 2", "")
	ctx := ctxT(t)
	id, err := e.c.CreateMailbox(ctx, "home", "", "Junk")
	if err != nil {
		t.Fatal(err)
	}
	if j, err := e.c.SpecialMailbox(ctx, "home", mailcore.UseJunk); err != nil || j != id {
		t.Fatalf("junk mailbox %q %v", j, err)
	}
	for _, m := range e.list(t, "INBOX") {
		if m.Envelope.Subject == "広告 1" {
			if err := e.c.SetFlags(ctx, []mailcore.MessageID{m.ID}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.KeywordNotJunk}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"広告\"]\n[rule.then]\nmove = \"Junk\"\n")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := MakePlan(ctx, e.c, r, "home", e.list(t, "INBOX"))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 1 || plan.Items[0].Subject != "広告 2" {
		t.Errorf("plan %+v", plan.Items)
	}
}

// 新着に当てる：初めては今あるメールに当てず、その後に届いたものに当てる。止めている間に届いた分は
// 次に動かしたときに当てる。
func TestSorter(t *testing.T) {
	e := setup(t, true)
	e.add(t, "古い請求", "")
	var mu sync.Mutex
	var applied []string
	start := func() *Sorter {
		return Start(Options{Core: e.c, Rules: func() *rules.Rules { return mustRules(t) }, Accounts: []mailcore.AccountID{"home"},
			StateDir: e.dir, Logger: log.New(io.Discard, "", 0),
			OnApply: func(_ mailcore.AccountID, p Plan, _ Result) {
				mu.Lock()
				defer mu.Unlock()
				for _, it := range p.Items {
					applied = append(applied, it.Subject)
				}
			}})
	}
	s := start()
	waitFor(t, "mark", func() bool { m, _ := s.loadMark("home"); return m != nil })
	e.add(t, "新しい請求", "")
	waitFor(t, "sorted", func() bool { return len(e.list(t, "仕事/請求")) == 1 })
	s.Close()
	e.add(t, "止めている間の請求", "")
	e.add(t, "hello", "")
	s = start()
	defer s.Close()
	waitFor(t, "caught up", func() bool { return len(e.list(t, "仕事/請求")) == 2 })
	var subjects []string
	for _, it := range e.list(t, "INBOX") {
		subjects = append(subjects, it.Envelope.Subject)
	}
	if got := strings.Join(subjects, ","); got != "古い請求,hello" && got != "hello,古い請求" {
		t.Errorf("INBOX %v", subjects)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(applied, ",") != "新しい請求,止めている間の請求" {
		t.Errorf("applied %v", applied)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// 迷惑メールのフィルタ：規則が行き先を決めなかった新着だけに当てる。迷惑は迷惑メールへ印付きで移し、不明は
// 印だけ付けて受信箱に残す（知らせない）。
func TestSorterSpam(t *testing.T) {
	e := setup(t, true)
	add := func(raw string) {
		t.Helper()
		in, err := e.c.SpecialMailbox(ctxT(t), "home", mailcore.UseInbox)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.Append(ctxT(t), in, strings.NewReader(raw), mailcore.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"ruled\"]\n[rule.then]\nmove = \"Ruled\"\n")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	told := 0
	s := Start(Options{Core: e.c, Rules: func() *rules.Rules { return r }, Accounts: []mailcore.AccountID{"home"},
		Spam: spamtest.New(t, "mode = \"move\"\nmin_messages = 5\n", 5), StateDir: e.dir, Logger: log.New(io.Discard, "", 0),
		OnApply: func(_ mailcore.AccountID, p Plan, _ Result) { mu.Lock(); told += len(p.Items); mu.Unlock() }})
	defer s.Close()
	waitFor(t, "mark", func() bool { m, _ := s.loadMark("home"); return m != nil })
	add("From: q@home.arpa\r\nSubject: qqq\r\n\r\nzzz\r\n")
	waitFor(t, "unsure", func() bool {
		l := e.list(t, "INBOX")
		return len(l) == 1 && l[0].Has(mailcore.KeywordMaybeJunk)
	})
	mu.Lock()
	if told != 0 {
		t.Errorf("told %d", told)
	}
	mu.Unlock()
	add(spamtest.Ham(100))
	add(strings.Replace(spamtest.Spam(101), "winner", "ruled", 1))
	add(spamtest.Spam(100))
	waitFor(t, "moved", func() bool { return len(e.list(t, "Junk")) == 1 && len(e.list(t, "Ruled")) == 1 })
	if m := e.list(t, "Junk")[0]; m.Envelope.Subject != "winner 100" || !m.Has(mailcore.KeywordAutoJunk) {
		t.Errorf("junk %+v", m)
	}
	if l := e.list(t, "Ruled"); len(l) != 1 || l[0].Has(mailcore.KeywordAutoJunk) {
		t.Errorf("ruled %+v", l)
	}
	for _, m := range e.list(t, "INBOX") {
		if m.Envelope.Subject == "minutes 100" && (m.Has(mailcore.KeywordMaybeJunk) || m.Has(mailcore.KeywordAutoJunk)) {
			t.Errorf("ham %v", m.Flags)
		}
	}
}

type noRaw struct {
	mailcore.Core
	reads int
	err   error
}

func (n *noRaw) OpenRawPrefix(ctx context.Context, id mailcore.MessageID, max int64) (io.ReadCloser, error) {
	n.reads++
	if n.err != nil {
		return nil, n.err
	}
	return n.Core.OpenRawPrefix(ctx, id, max)
}

// 今あるメールへの本文の条件。件名で決まったものは本文を読まない。読めなければ、分からないまま動かさずに止める。
func TestPlanBody(t *testing.T) {
	e := setup(t, false)
	e.add(t, "news", "")
	e.add(t, "hello", "")
	items := e.list(t, "INBOX")
	plan := func(c mailcore.Core, match, body string) (Plan, error) {
		r, err := rules.Parse("[[rule]]\naccount = \"*\"\nmatch = \"" + match + "\"\n[rule.if]\nsubject = [\"news\"]\nbody = [\"" + body + "\"]\n[rule.then]\nmove = \"X\"\n")
		if err != nil {
			t.Fatal(err)
		}
		return MakePlan(ctxT(t), c, r, "home", items)
	}
	for _, tc := range []struct {
		match, body string
		moved       int
	}{{"all", "BODY", 1}, {"all", "other", 0}, {"any", "BODY", 2}, {"any", "other", 1}} {
		c := &noRaw{Core: e.c}
		p, err := plan(c, tc.match, tc.body)
		if err != nil || len(p.Items) != tc.moved || c.reads != 1 {
			t.Errorf("%+v: %d items, %d reads, %v", tc, len(p.Items), c.reads, err)
		}
	}
	if _, err := plan(&noRaw{Core: e.c, err: &mailcore.Error{Kind: mailcore.KindUnavailable}}, "any", "BODY"); err == nil {
		t.Error("moved without knowing the body")
	}
	if p, err := plan(&noRaw{Core: e.c, err: &mailcore.Error{Kind: mailcore.KindNotFound}}, "any", "BODY"); err != nil || len(p.Items) != 1 {
		t.Errorf("gone message: %+v %v", p, err)
	}
}
