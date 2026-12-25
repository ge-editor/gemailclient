package dedupe

import (
	"context"
	"io"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/core"
	"github.com/ge-editor/gemailclient/undo"
)

type env struct {
	t            *testing.T
	ctx          context.Context
	c            mailcore.Core
	inbox, trash mailcore.MailboxID
	n            int
}

// setup は一時ディレクトリの Maildir を使う本物の IMAP Provider につなぐ。
func setup(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	srv := imaptest.StartProvider(t, nil)
	quiet := log.New(io.Discard, "", 0)
	b, err := imapclient.New(imapclient.Config{Server: srv.Addr, Security: imapclient.SecurityNone, Username: srv.User,
		Password: func(context.Context) (string, error) { return srv.Password, nil }, Timeout: 5 * time.Second, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.New(core.Options{StateDir: t.TempDir(), NoWatch: true, Logger: quiet,
		Accounts: []core.AccountConfig{{ID: "home", Backend: b}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	e := &env{t: t, ctx: ctx, c: c}
	if e.inbox, err = c.SpecialMailbox(ctx, "home", mailcore.UseInbox); err != nil {
		t.Fatal(err)
	}
	if e.trash, err = c.SpecialMailbox(ctx, "home", mailcore.UseTrash); err != nil {
		if e.trash, err = c.CreateMailbox(ctx, "home", "", "Trash"); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// add は後のものほど新しく届いたメールとして足す。
func (e *env) add(box mailcore.MailboxID, raw string, flags ...mailcore.Flag) mailcore.MessageID {
	e.t.Helper()
	e.n++
	id, err := e.c.Append(e.ctx, box, strings.NewReader(raw), mailcore.AppendOptions{Flags: flags,
		Date: time.Date(2026, 12, 25, 11, e.n, 0, 0, time.UTC)})
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) list(box mailcore.MailboxID) []mailcore.Summary {
	e.t.Helper()
	p, err := e.c.List(e.ctx, box, mailcore.ListQuery{Limit: 500})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Items
}

func (e *env) find(box mailcore.MailboxID) Plan {
	e.t.Helper()
	mb, err := e.c.Mailbox(e.ctx, box)
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := Find(e.ctx, e.c, mb, e.list(box))
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func (e *env) flags(id mailcore.MessageID) []mailcore.Flag {
	e.t.Helper()
	l, err := e.c.Summaries(e.ctx, []mailcore.MessageID{id})
	if err != nil || len(l) != 1 {
		e.t.Fatalf("%s: %v %v", id, l, err)
	}
	f := slices.Clone(l[0].Flags)
	slices.Sort(f)
	return f
}

// eml はメールの原文。top は先頭に足すヘッダ。
func eml(top, id, body string) string {
	if id != "" {
		id = "Message-ID: <" + id + ">\r\n"
	}
	return top + "From: a@example.jp\r\nTo: b@example.jp\r\nSubject: test\r\n" +
		"Date: Fri, 25 Dec 2026 11:46:00 +0900\r\n" + id + "\r\n" + body + "\r\n"
}

func TestFind(t *testing.T) {
	const r1 = "Received: from x by mx1.example.jp;\r\n\tFri, 25 Dec 2026 11:46:00 +0900\r\n"
	const r2 = "Return-Path: <a@example.jp>\r\nReceived: from x by mx2.example.jp;\r\n\tFri, 25 Dec 2026 11:46:09 +0900\r\n"
	for _, tc := range []struct {
		name            string
		a, b            string
		inbox, variants int // 受信箱で見つかる数と、そのうち経路だけ違うもの
		trash           int
	}{
		{"全部同じ", eml(r1, "1@x", "hi"), eml(r1, "1@x", "hi"), 1, 0, 1},
		{"経路だけ違う", eml(r1, "1@x", "hi"), eml(r2, "1@x", "hi"), 1, 1, 0},
		{"本文が違う", eml(r1, "1@x", "hi"), eml(r1, "1@x", "hello"), 0, 0, 0},
		{"ほかのヘッダが違う", eml(r1, "1@x", "hi"), eml(r1+"List-Id: <ml.example.jp>\r\n", "1@x", "hi"), 0, 0, 0},
		{"Message-ID が違う", eml(r1, "1@x", "hi"), eml(r1, "2@x", "hi"), 0, 0, 0},
		{"Message-ID が無く全部同じ", eml(r1, "", "hi"), eml(r1, "", "hi"), 1, 0, 1},
		{"Message-ID が無く経路が違う", eml(r1, "", "hi"), eml(r2, "", "hi"), 0, 0, 0},
		// 本文の中の Received: はヘッダではない
		{"本文の Received が違う", eml(r1, "1@x", "Received: a"), eml(r1, "1@x", "Received: b"), 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			first := e.add(e.inbox, tc.a)
			e.add(e.inbox, tc.b)
			p := e.find(e.inbox)
			if p.Checked != 2 || p.Count() != tc.inbox || p.Variants() != tc.variants {
				t.Errorf("inbox: checked %d count %d variants %d", p.Checked, p.Count(), p.Variants())
			}
			if tc.inbox > 0 && p.Groups[0].Keep.ID != first {
				t.Error("kept the later one")
			}
			e.add(e.trash, tc.a)
			e.add(e.trash, tc.b)
			if p := e.find(e.trash); p.Count() != tc.trash {
				t.Errorf("trash: %d", p.Count())
			}
		})
	}
}

// 下書き・削除の印のあるもの・同じ 1 通が 2 回渡されたもの・別のメールボックスの写しは重複ではない。
func TestFindNot(t *testing.T) {
	e := setup(t)
	raw := eml("", "1@x", "hi")
	e.add(e.inbox, raw)
	e.add(e.inbox, raw, mailcore.FlagDeleted)
	e.add(e.inbox, raw, mailcore.FlagDraft)
	e.add(e.trash, raw)
	mb, _ := e.c.Mailbox(e.ctx, e.inbox)
	items := append(e.list(e.inbox), e.list(e.inbox)...)
	p, err := Find(e.ctx, e.c, mb, append(items, e.list(e.trash)...))
	if err != nil || p.Count() != 0 || p.Checked != 3 {
		t.Errorf("%+v %v", p, err)
	}
}

// 残した 1 通に既読・フラグ・キーワードを引き継ぎ、Undo で全部元に戻る。
func TestApplyUndo(t *testing.T) {
	e := setup(t)
	raw := eml("", "1@x", "hi")
	keep := e.add(e.inbox, raw, mailcore.KeywordAutoJunk)
	e.add(e.inbox, raw, mailcore.FlagSeen, "Work", mailcore.KeywordNotJunk)
	e.add(e.inbox, raw, mailcore.FlagFlagged, mailcore.KeywordMaybeJunk)
	other := e.add(e.inbox, eml("", "2@x", "hi"))
	h := undo.New()
	op := h.Begin("dedupe")
	res := Apply(e.ctx, op.Core(e.c), e.find(e.inbox))
	op.End()
	if res.Deleted != 2 || res.Gone != 0 || res.Failed != 0 || res.Skipped != 0 {
		t.Fatalf("%+v", res)
	}
	l := e.list(e.inbox)
	if len(l) != 2 || l[0].ID != keep || l[1].ID != other || len(e.list(e.trash)) != 2 {
		t.Fatalf("inbox %+v", l)
	}
	want := []mailcore.Flag{mailcore.KeywordNotJunk, "Work", mailcore.FlagFlagged, mailcore.FlagSeen}
	slices.Sort(want)
	if got := e.flags(keep); !slices.Equal(got, want) {
		t.Errorf("flags %v, want %v", got, want)
	}
	if e.find(e.inbox).Count() != 0 {
		t.Error("still duplicated")
	}

	r, err := h.Undo(e.ctx, e.c, nil)
	if err != nil || r.Failed != 0 || r.Missing != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if len(e.list(e.inbox)) != 4 || len(e.list(e.trash)) != 0 {
		t.Error("not restored")
	}
	if got := e.flags(keep); !slices.Equal(got, []mailcore.Flag{mailcore.KeywordAutoJunk}) {
		t.Errorf("flags after undo %v", got)
	}
}

// ゴミ箱の中では完全に消える（1 通は残る）。
func TestApplyTrash(t *testing.T) {
	e := setup(t)
	raw := eml("", "1@x", "hi")
	keep := e.add(e.trash, raw)
	e.add(e.trash, raw)
	e.add(e.trash, raw)
	res := Apply(e.ctx, e.c, e.find(e.trash))
	if l := e.list(e.trash); res.Deleted != 2 || res.Gone != 2 || len(l) != 1 || l[0].ID != keep {
		t.Errorf("%+v %+v", res, l)
	}
}

// 確かめている間に残すメールが無くなった組・削除の印の付いた組には触らない。
func TestApplyChanged(t *testing.T) {
	e := setup(t)
	a, b := eml("", "1@x", "hi"), eml("", "2@x", "hi")
	k1 := e.add(e.inbox, a)
	e.add(e.inbox, a)
	k2 := e.add(e.inbox, b)
	e.add(e.inbox, b)
	p := e.find(e.inbox)
	if p.Count() != 2 {
		t.Fatal(p.Count())
	}
	if _, err := e.c.Move(e.ctx, []mailcore.MessageID{k1}, e.trash); err != nil {
		t.Fatal(err)
	}
	if err := e.c.SetFlags(e.ctx, []mailcore.MessageID{k2}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}}); err != nil {
		t.Fatal(err)
	}
	if res := Apply(e.ctx, e.c, p); res.Deleted != 0 || res.Skipped != 2 {
		t.Errorf("%+v", res)
	}
	if n := len(e.list(e.inbox)); n != 3 {
		t.Errorf("inbox %d", n)
	}
}

// 引き継ぎに失敗した組は消さない。
type noFlags struct{ mailcore.Core }

func (noFlags) SetFlags(context.Context, []mailcore.MessageID, mailcore.FlagChange) error {
	return &mailcore.Error{Kind: mailcore.KindUnavailable}
}

func TestApplyFlagsFail(t *testing.T) {
	e := setup(t)
	raw := eml("", "1@x", "hi")
	e.add(e.inbox, raw)
	e.add(e.inbox, raw, mailcore.FlagSeen)
	res := Apply(e.ctx, noFlags{e.c}, e.find(e.inbox))
	if res.Deleted != 0 || res.Failed != 1 || res.Err == nil || len(e.list(e.inbox)) != 2 {
		t.Errorf("%+v", res)
	}
}
