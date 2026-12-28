package undo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/autosort"
	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/junk"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/core"
	"github.com/ge-editor/gemailclient/rules"
)

type env struct {
	t     *testing.T
	ctx   context.Context
	c     mailcore.Core
	h     *History
	dir   string
	inbox mailcore.MailboxID
}

// noIDs は新しい ID を返さない Core（UIDPLUS の無いサーバー）。
type noIDs struct{ mailcore.Core }

func (c noIDs) Move(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	_, err := c.Core.Move(ctx, ids, to)
	return make([]mailcore.MessageID, len(ids)), err
}

func (c noIDs) Delete(ctx context.Context, ids []mailcore.MessageID) ([]mailcore.Placement, error) {
	out, err := c.Core.Delete(ctx, ids)
	for i := range out {
		out[i].ID = ""
	}
	return out, err
}

// setup は本物の IMAP Provider につなぐ。
func setup(t *testing.T, ids, watch bool, policy mailcore.DeletePolicy) *env {
	t.Helper()
	srv := imaptest.StartProvider(t, nil)
	quiet := log.New(io.Discard, "", 0)
	b, err := imapclient.New(imapclient.Config{Server: srv.Addr, Security: imapclient.SecurityNone, Username: srv.User,
		Password:     func(context.Context) (string, error) { return srv.Password, nil },
		PollInterval: 100 * time.Millisecond, Timeout: 5 * time.Second, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c, err := core.New(core.Options{StateDir: dir, NoWatch: !watch, Logger: quiet,
		Accounts: []core.AccountConfig{{ID: "home", Backend: b, DeletePolicy: policy}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	e := &env{t: t, ctx: ctx, c: c, h: New(), dir: dir}
	if !ids {
		e.c = noIDs{c}
	}
	if e.inbox, err = c.SpecialMailbox(ctx, "home", mailcore.UseInbox); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) add(raw string, flags ...mailcore.Flag) {
	e.t.Helper()
	if _, err := e.c.Append(e.ctx, e.inbox, strings.NewReader(raw), mailcore.AppendOptions{Flags: flags}); err != nil {
		e.t.Fatal(err)
	}
}

func msg(subject string) string {
	return fmt.Sprintf("From: x@home.arpa\r\nSubject: %s\r\nMessage-ID: <%s@home.arpa>\r\n\r\nbody\r\n", subject, subject)
}

func (e *env) items(box mailcore.MailboxID) []mailcore.Summary {
	e.t.Helper()
	p, err := e.c.List(e.ctx, box, mailcore.ListQuery{})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Items
}

func (e *env) get(box mailcore.MailboxID, subjects ...string) []mailcore.MessageID {
	e.t.Helper()
	var out []mailcore.MessageID
	for _, s := range e.items(box) {
		if slices.Contains(subjects, s.Envelope.Subject) {
			out = append(out, s.ID)
		}
	}
	if len(out) != len(subjects) {
		e.t.Fatalf("%v: found %v", subjects, out)
	}
	return out
}

// state は全部のメールボックスの中身とフラグ（比べる用。\Recent は除く）。
func (e *env) state() string {
	e.t.Helper()
	boxes, err := e.c.Mailboxes(e.ctx, "home", mailcore.MailboxListOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, mb := range boxes {
		for _, s := range e.items(mb.ID) {
			var fl []string
			for _, f := range s.Flags {
				if f != `\Recent` {
					fl = append(fl, string(f))
				}
			}
			sort.Strings(fl)
			out = append(out, fmt.Sprintf("%s/%s%v", strings.Join(mb.Path, "/"), s.Envelope.Subject, fl))
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func (e *env) do(label string, f func(c mailcore.Core, op *Op) error) {
	e.t.Helper()
	op := e.h.Begin(label)
	err := f(op.Core(e.c), op)
	op.End()
	if err != nil {
		e.t.Fatalf("%s: %v", label, err)
	}
}

func (e *env) undo(label string, n int) Result {
	e.t.Helper()
	res, err := e.h.Undo(e.ctx, e.c, nil)
	if err != nil || res.Err != nil || res.LearnErr != nil || res.Label != label || res.Restored != n {
		e.t.Fatalf("undo %s: %+v %v", label, res, err)
	}
	return res
}

// 移動・削除・迷惑メールの指定と解除・振り分けを続けて行い、1 つずつ全部戻す。同じメールを何度も動かしても、
// 戻すたびに変わる ID を追う。新しい ID を返さないサーバーでも同じ。
func TestUndoAll(t *testing.T) {
	for _, ids := range []bool{true, false} {
		t.Run(fmt.Sprint("ids=", ids), func(t *testing.T) {
			e := setup(t, ids, false, mailcore.DeleteToTrash)
			e.add(msg("a"), mailcore.FlagSeen)
			e.add(msg("b"), mailcore.KeywordMaybeJunk)
			e.add(msg("c"))
			e.add("From: x@home.arpa\r\nSubject: noid\r\n\r\nbody\r\n")
			arch, err := e.c.CreateMailbox(e.ctx, "home", "", "Archive")
			if err != nil {
				t.Fatal(err)
			}
			states := []string{e.state()}
			step := func(label string, f func(c mailcore.Core, op *Op) error) {
				t.Helper()
				e.do(label, f)
				st := e.state()
				if st == states[len(states)-1] {
					t.Fatalf("%s changed nothing", label)
				}
				states = append(states, st)
			}
			step("move", func(c mailcore.Core, _ *Op) error {
				_, err := c.Move(e.ctx, e.get(e.inbox, "a", "b", "noid"), arch)
				return err
			})
			var jbox mailcore.MailboxID
			step("junk", func(c mailcore.Core, _ *Op) error { // 2 つのメールボックスから
				l, err := c.Summaries(e.ctx, append(e.get(arch, "b"), e.get(e.inbox, "c")...))
				if err != nil {
					return err
				}
				res, err := junk.Mark(e.ctx, c, l, true, nil)
				jbox = res.To
				return err
			})
			step("not junk", func(c mailcore.Core, _ *Op) error {
				_, err := junk.Mark(e.ctx, c, e.items(jbox)[:1], false, nil)
				return err
			})
			step("rules", func(c mailcore.Core, _ *Op) error {
				r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"a\"]\n[rule.then]\nmove = \"New/Box\"\nseen = false\nflagged = true\nkeywords = [\"$x\"]\n")
				if err != nil {
					return err
				}
				l, err := c.Summaries(e.ctx, e.get(arch, "a"))
				if err != nil {
					return err
				}
				p, err := autosort.MakePlan(e.ctx, c, r, "home", l)
				if err != nil {
					return err
				}
				return autosort.Apply(e.ctx, c, p).Err
			})
			step("delete", func(c mailcore.Core, _ *Op) error {
				_, err := c.Delete(e.ctx, e.get(jbox, e.items(jbox)[0].Envelope.Subject))
				return err
			})
			for i, u := range []struct {
				label string
				n     int
			}{{"delete", 1}, {"rules", 1}, {"not junk", 1}, {"junk", 2}, {"move", 3}} {
				res := e.undo(u.label, u.n)
				if want := states[len(states)-2-i]; e.state() != want {
					t.Fatalf("after undoing %s:\n%s\nwant\n%s", u.label, e.state(), want)
				}
				if u.label == "junk" && len(res.To) != 2 {
					t.Errorf("junk went back to %v", res.To)
				}
			}
			if _, err := e.h.Undo(e.ctx, e.c, nil); !errors.Is(err, ErrNothing) {
				t.Errorf("empty: %v", err)
			}
		})
	}
}

// 迷惑メールの指定で学んだことも取り消す。
func TestUndoLearning(t *testing.T) {
	e := setup(t, true, false, mailcore.DeleteToTrash)
	f := spamtest.New(t, "", 2)
	e.add(spamtest.Ham(0)) // もう正常として学んである
	e.add(spamtest.Spam(50))
	before := e.state()
	e.do("junk", func(c mailcore.Core, op *Op) error {
		res, err := junk.Mark(e.ctx, c, e.items(e.inbox), true, f)
		op.Learned(res.Lessons)
		return err
	})
	if s, h, _ := f.Learned(e.ctx); s != 4 || h != 1 {
		t.Fatalf("learned %d %d", s, h)
	}
	res, err := e.h.Undo(e.ctx, e.c, f)
	if err != nil || res.Restored != 2 || res.Unlearned != 2 || res.LearnErr != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if s, h, _ := f.Learned(e.ctx); s != 2 || h != 2 {
		t.Errorf("learned %d %d after undo", s, h)
	}
	if e.state() != before {
		t.Errorf("%s\nwant %s", e.state(), before)
	}
}

// 削除の方針ごと：\Deleted を付けるだけなら外す。完全に消したものは戻せないと知らせ、その前の操作は戻さない。
func TestUndoDeletePolicies(t *testing.T) {
	e := setup(t, true, false, mailcore.DeleteMark)
	e.add(msg("a"))
	before := e.state()
	del := func(c mailcore.Core, _ *Op) error {
		_, err := c.Delete(e.ctx, e.get(e.inbox, "a"))
		return err
	}
	e.do("delete", del)
	if e.state() == before {
		t.Fatal("not marked")
	}
	e.undo("delete", 1)
	if e.state() != before {
		t.Errorf("%s", e.state())
	}

	e = setup(t, true, false, mailcore.DeleteMarkAndExpunge)
	e.add(msg("a"))
	e.do("delete", del)
	if res := e.undo("delete", 0); res.Gone != 1 {
		t.Errorf("%+v", res)
	}
}

// 動かした後にほかで消えたメールは数だけ知らせ、残りを戻す。何もできなかった操作は覚えない。
func TestUndoMissing(t *testing.T) {
	e := setup(t, true, false, mailcore.DeleteToTrash)
	e.add(msg("a"))
	e.add(msg("b"))
	arch, _ := e.c.CreateMailbox(e.ctx, "home", "", "Archive")
	other, _ := e.c.CreateMailbox(e.ctx, "home", "", "Other")
	e.do("move", func(c mailcore.Core, _ *Op) error {
		_, err := c.Move(e.ctx, e.get(e.inbox, "a", "b"), arch)
		return err
	})
	if _, err := e.c.Move(e.ctx, e.get(arch, "a"), other); err != nil { // ほかの端末の操作
		t.Fatal(err)
	}
	op := e.h.Begin("failed")
	if _, err := op.Core(e.c).Move(e.ctx, e.get(arch, "b"), arch); err == nil {
		t.Fatal("moved to the same mailbox")
	}
	op.End()
	if res := e.undo("move", 1); res.Missing != 1 {
		t.Errorf("%+v", res)
	}
	if got := e.state(); got != "INBOX/b[] Other/a[]" {
		t.Error(got)
	}
}

// broken は 1 回だけ移動に失敗する（接続が切れた）。
type broken struct {
	mailcore.Core
	n *int
}

func (c broken) Move(ctx context.Context, ids []mailcore.MessageID, to mailcore.MailboxID) ([]mailcore.MessageID, error) {
	if *c.n++; *c.n == 1 {
		return nil, &mailcore.Error{Kind: mailcore.KindUnavailable, Partial: &mailcore.PartialResult{Failed: ids}}
	}
	return c.Core.Move(ctx, ids, to)
}

// 接続が切れて戻せなかった分は残り、もう一度の Undo で戻る。操作の途中で呼ばれたら終わるのを待つ。
func TestUndoAgainAndWait(t *testing.T) {
	e := setup(t, true, false, mailcore.DeleteToTrash)
	e.add(msg("a"))
	before := e.state()
	op := e.h.Begin("move")
	arch, _ := e.c.CreateMailbox(e.ctx, "home", "", "Archive")
	go func() {
		defer op.End()
		time.Sleep(50 * time.Millisecond)
		op.Core(e.c).Move(e.ctx, e.get(e.inbox, "a"), arch)
	}()
	c := broken{e.c, new(int)}
	res, err := e.h.Undo(e.ctx, c, nil)
	if err != nil || res.Failed != 1 || !res.Again || len(res.To) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if res, err = e.h.Undo(e.ctx, c, nil); err != nil || res.Restored != 1 || res.Failed != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if e.state() != before {
		t.Error(e.state())
	}
}

// 戻したメールを、新着の振り分けがまた動かさない。
func TestReturnedNotSorted(t *testing.T) {
	for _, ids := range []bool{true, false} {
		t.Run(fmt.Sprint("ids=", ids), func(t *testing.T) {
			e := setup(t, ids, true, mailcore.DeleteToTrash)
			r, err := rules.Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nsubject = [\"ad\"]\n[rule.then]\nmove = \"Ads\"\n")
			if err != nil {
				t.Fatal(err)
			}
			on := false
			ruled := make(chan struct{}, 100)
			s := autosort.Start(autosort.Options{Core: e.c, Skip: e.h.Returned, Accounts: []mailcore.AccountID{"home"},
				StateDir: e.dir, Logger: log.New(io.Discard, "", 0),
				Rules: func() *rules.Rules {
					select {
					case ruled <- struct{}{}:
					default:
					}
					if on {
						return r
					}
					return nil
				}})
			time.Sleep(300 * time.Millisecond) // 初めての印
			s.Close()
			on = true
			e.add(msg("ad"))
			arch, _ := e.c.CreateMailbox(e.ctx, "home", "", "Archive")
			e.do("move", func(c mailcore.Core, _ *Op) error {
				_, err := c.Move(e.ctx, e.get(e.inbox, "ad"), arch)
				return err
			})
			s = autosort.Start(autosort.Options{Core: e.c, Skip: e.h.Returned, Accounts: []mailcore.AccountID{"home"},
				StateDir: e.dir, Logger: log.New(io.Discard, "", 0),
				Rules: func() *rules.Rules { ruled <- struct{}{}; return r }})
			defer s.Close()
			for len(ruled) > 0 {
				<-ruled
			}
			e.undo("move", 1)
			select {
			case <-ruled: // 戻したメールを見つけた
			case <-time.After(5 * time.Second):
				t.Fatal("the sorter did not look")
			}
			e.add(msg("ad2")) // 新着は振り分ける
			for i := 0; ; i++ {
				if strings.Contains(e.state(), "Ads/ad2") {
					break
				}
				if i > 100 {
					t.Fatalf("not sorted: %s", e.state())
				}
				time.Sleep(50 * time.Millisecond)
			}
			if got := e.state(); got != "Ads/ad2[] INBOX/ad[]" {
				t.Error(got)
			}
		})
	}
}
