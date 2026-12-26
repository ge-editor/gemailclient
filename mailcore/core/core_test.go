package core

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/textenc"
)

// テストは自前の IMAP Provider（OBJECTID あり／DisableCaps で無し）と、
// GEMAIL_DOVECOT_IT=1 のときは専用 Dovecot（OBJECTID 無し → ID 対応表の経路）で行う。

type env struct {
	s        *imaptest.Server
	disable  []string
	stateDir string
}

func servers(t *testing.T, f func(t *testing.T, e *env)) {
	t.Run("provider", func(t *testing.T) { f(t, &env{s: imaptest.StartProvider(t, nil), stateDir: t.TempDir()}) })
	t.Run("provider-noobjectid", func(t *testing.T) {
		f(t, &env{s: imaptest.StartProvider(t, nil), disable: []string{"OBJECTID"}, stateDir: t.TempDir()})
	})
	t.Run("dovecot", func(t *testing.T) { f(t, &env{s: imaptest.StartDovecot(t), stateDir: t.TempDir()}) })
}

func (e *env) objectID() bool { return e.s.ObjectID && !containsStr(e.disable, "OBJECTID") }

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (e *env) backend(t *testing.T, addr string, disable []string) *imapclient.Backend {
	if addr == "" {
		addr = e.s.Addr
	}
	b, err := imapclient.New(imapclient.Config{Server: addr, Security: imapclient.SecurityNone, Username: e.s.User,
		Password:     func(context.Context) (string, error) { return e.s.Password, nil },
		DisableCaps:  disable,
		PollInterval: 200 * time.Millisecond, Timeout: 5 * time.Second, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func (e *env) core(t *testing.T, mod func(*Options, *AccountConfig)) *Core {
	t.Helper()
	ac := AccountConfig{ID: "home", DisplayName: "Home", Backend: e.backend(t, "", e.disable)}
	opt := Options{StateDir: e.stateDir, NoWatch: true, Logger: log.New(io.Discard, "", 0),
		MinBackoff: 50 * time.Millisecond, MaxBackoff: 200 * time.Millisecond}
	if mod != nil {
		mod(&opt, &ac)
	}
	opt.Accounts = []AccountConfig{ac}
	c, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func tctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func iso2022(s string) string { b, _ := japanese.ISO2022JP.NewEncoder().String(s); return b }
func sjis(s string) string    { b, _ := japanese.ShiftJIS.NewEncoder().String(s); return b }
func eucjp(s string) string   { b, _ := japanese.EUCJP.NewEncoder().String(s); return b }
func b64(s string) string     { return base64.StdEncoding.EncodeToString([]byte(s)) }

// メールの見本。
func isoMail(subject string) string {
	return "From: =?ISO-2022-JP?B?" + b64(iso2022("山田")) + "?= <yamada@example.jp>\r\n" +
		"To: alice@example.com\r\nSubject: =?ISO-2022-JP?B?" + b64(iso2022(subject)) + "?=\r\n" +
		"Date: Thu, 17 Dec 2026 22:00:00 +0900\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"XX\"\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain; charset=ISO-2022-JP\r\nContent-Transfer-Encoding: 7bit\r\n\r\n" +
		iso2022("こんにちは。①と髙も含む本文です。") + "\r\n" +
		"--XX\r\nContent-Type: application/octet-stream; name=\"=?ISO-2022-JP?B?" + b64(iso2022("資料")) + "?=.bin\"\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''%E8%B3%87%E6%96%99.bin\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + b64("\x00\x01binary\xff") + "\r\n--XX--\r\n"
}

func sjisMail() string {
	// 件名は符号化せずに Shift_JIS のまま（古いメーラー）、本文は charset=Shift_JIS で QP
	return "From: old@example.jp\r\nTo: alice@example.com\r\nSubject: " + sjis("古いメーラーの件名") + "\r\n" +
		"Date: Wed, 16 Dec 2026 09:00:00 +0900\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=Shift_JIS\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
		b64(sjis("シフトJISの本文です。")) + "\r\n"
}

func eucMail() string {
	// charset の指定が無い EUC-JP（推測で読む）
	return "From: euc@example.jp\r\nTo: alice@example.com\r\nSubject: =?EUC-JP?B?" + b64(eucjp("EUCの件名")) + "?=\r\n" +
		"Date: Tue, 15 Dec 2026 09:00:00 +0900\r\nMIME-Version: 1.0\r\nContent-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\n" + eucjp("日本語EUCの本文") + "\r\n"
}

func plainMail(subject string, date string) string {
	return "From: bob@example.com\r\nTo: alice@example.com\r\nSubject: " + subject +
		"\r\nDate: " + date + "\r\n\r\nhello\r\n"
}

func appendTo(t *testing.T, c *Core, mbox mailcore.MailboxID, raw string, flags ...mailcore.Flag) mailcore.MessageID {
	t.Helper()
	id, err := c.Append(tctx(t), mbox, strings.NewReader(raw), mailcore.AppendOptions{Flags: flags})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func inbox(t *testing.T, c *Core) mailcore.MailboxID {
	t.Helper()
	id, err := c.SpecialMailbox(tctx(t), "home", mailcore.UseInbox)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func kindIs(t *testing.T, err error, k mailcore.ErrorKind) {
	t.Helper()
	if err == nil || mailcore.KindOf(err) != k {
		t.Fatalf("error %v (kind %v), want %v", err, mailcore.KindOf(err), k)
	}
}

func TestMailboxIDs(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		l, err := c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{WithStatus: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(l) == 0 || l[0].Path[0] != "INBOX" || l[0].Status == nil {
			t.Fatalf("mailboxes %+v", l)
		}
		work, err := c.CreateMailbox(ctx, "home", "", "仕事")
		if err != nil {
			t.Fatal(err)
		}
		child, err := c.CreateMailbox(ctx, "home", work, "2026年")
		if err != nil {
			t.Fatal(err)
		}
		// 設定に無いアカウントの ID（id を変えた後の古い記録）は ErrNoAccount、あるアカウントなら違う
		_, err = c.List(ctx, "gone:x1", mailcore.ListQuery{})
		kindIs(t, err, mailcore.KindNotFound)
		_, merr := c.Message(ctx, "gone:x1#1.12")
		if !errors.Is(err, mailcore.ErrNoAccount) || !errors.Is(merr, mailcore.ErrNoAccount) {
			t.Errorf("missing account: %v / %v", err, merr)
		}
		if _, err = c.List(ctx, "home:x1", mailcore.ListQuery{}); err == nil || errors.Is(err, mailcore.ErrNoAccount) {
			t.Errorf("missing mailbox: %v", err)
		}
		_, err = c.CreateMailbox(ctx, "home", "", "仕事")
		kindIs(t, err, mailcore.KindExists)
		_, err = c.CreateMailbox(ctx, "home", "", "a\r\nb")
		kindIs(t, err, mailcore.KindInvalid)
		prefix := "home:t"
		if e.objectID() {
			prefix = "home:x"
		}
		if !strings.HasPrefix(string(work), prefix) {
			t.Errorf("id %s, want prefix %s", work, prefix)
		}
		msg := appendTo(t, c, child, plainMail("in child", "Thu, 17 Dec 2026 10:00:00 +0000"))

		// 改名しても ID は変わらない（子も、子のメールも）
		if err := c.RenameMailbox(ctx, work, "業務"); err != nil {
			t.Fatal(err)
		}
		m, err := c.Mailbox(ctx, work)
		if err != nil || m.Name() != "業務" {
			t.Fatalf("renamed %+v %v", m, err)
		}
		cm, err := c.Mailbox(ctx, child)
		if err != nil || strings.Join(cm.Path, "/") != "業務/2026年" {
			t.Fatalf("child %+v %v", cm, err)
		}
		if s, err := c.Summaries(ctx, []mailcore.MessageID{msg}); err != nil || len(s) != 1 || s[0].Envelope.Subject != "in child" {
			t.Errorf("message after rename %+v %v", s, err)
		}
		// 対応表の永続化：作り直した Core でも同じ ID
		if !e.objectID() {
			if _, err := os.Stat(filepath.Join(e.stateDir, "home", "mailboxes.json")); err != nil {
				t.Errorf("table not saved: %v", err)
			}
		}
		c.Close()
		c2 := e.core(t, nil)
		if m, err := c2.Mailbox(ctx, work); err != nil || m.Name() != "業務" {
			t.Errorf("after restart %+v %v", m, err)
		}
		if err := c2.DeleteMailbox(ctx, child); err != nil {
			t.Fatal(err)
		}
		_, err = c2.Mailbox(ctx, child)
		kindIs(t, err, mailcore.KindNotFound)
		_, err = c2.Summaries(ctx, []mailcore.MessageID{msg})
		if err != nil {
			t.Errorf("summaries of deleted mailbox should be empty, got %v", err)
		}
	})
}

func TestMessagesAndCharsets(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		in := inbox(t, c)
		iso := appendTo(t, c, in, isoMail("日本語の件名"))
		sj := appendTo(t, c, in, sjisMail(), mailcore.FlagSeen)
		eu := appendTo(t, c, in, eucMail())
		if iso == "" || sj == "" || eu == "" {
			t.Fatal("no APPENDUID")
		}

		m, err := c.Message(ctx, iso)
		if err != nil {
			t.Fatal(err)
		}
		if m.Summary.Envelope.Subject != "日本語の件名" || m.Summary.Envelope.From[0].Name != "山田" || !m.Summary.HasAttachments {
			t.Errorf("summary %+v", m.Summary)
		}
		if m.TextPart != "1" || len(m.Attachments) != 1 || m.Attachments[0].Filename != "資料.bin" {
			t.Errorf("parts text=%q attachments=%+v", m.TextPart, m.Attachments)
		}
		var subj string
		for _, h := range m.Headers {
			if h.Name == "Subject" {
				subj = h.Value
			}
		}
		if subj != "日本語の件名" {
			t.Errorf("Subject header %q", subj)
		}
		tb, err := c.Text(ctx, iso, "")
		if err != nil {
			t.Fatal(err)
		}
		if tb.Text != "こんにちは。①と髙も含む本文です。" || tb.Charset != "iso-2022-jp" || tb.Lossy {
			t.Errorf("text %+v", tb)
		}
		r, err := c.OpenPart(ctx, iso, m.Attachments[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := io.ReadAll(r); string(b) != "\x00\x01binary\xff" {
			t.Errorf("attachment %q", b)
		}
		r, _ = c.OpenRaw(ctx, iso)
		if b, _ := io.ReadAll(r); string(b) != isoMail("日本語の件名") {
			t.Errorf("raw differs")
		}

		s, err := c.Summaries(ctx, []mailcore.MessageID{sj, eu})
		if err != nil || len(s) != 2 {
			t.Fatal(s, err)
		}
		if s[0].Envelope.Subject != "古いメーラーの件名" || s[1].Envelope.Subject != "EUCの件名" {
			t.Errorf("subjects %q %q", s[0].Envelope.Subject, s[1].Envelope.Subject)
		}
		if tb, _ := c.Text(ctx, sj, ""); tb.Text != "シフトJISの本文です。" || tb.Charset != "Shift_JIS" && tb.Charset != "shift_jis" {
			t.Errorf("sjis %+v", tb)
		}
		if tb, _ := c.Text(ctx, eu, ""); tb.Text != "日本語EUCの本文\r\n" || tb.Charset != "euc-jp" {
			t.Errorf("euc %+v", tb)
		}

		// 一覧：日付順（Provider は SORT が無いので Core が並べる）、ページング
		for _, q := range []mailcore.ListQuery{{Sort: mailcore.SortDate}, {Sort: mailcore.SortArrival, Descending: true}} {
			p, err := c.List(ctx, in, mailcore.ListQuery{Sort: q.Sort, Descending: q.Descending, Limit: 2})
			if err != nil {
				t.Fatal(err)
			}
			want := []mailcore.MessageID{eu, sj}
			if q.Sort == mailcore.SortArrival {
				want = []mailcore.MessageID{eu, sj}
			}
			if p.Total != 3 || len(p.Items) != 2 || p.Items[0].ID != want[0] || p.Items[1].ID != want[1] {
				t.Errorf("%+v: %v", q, ids(p.Items))
			}
			p, _ = c.List(ctx, in, mailcore.ListQuery{Sort: q.Sort, Descending: q.Descending, Offset: 2, Limit: 2})
			if len(p.Items) != 1 || p.Items[0].ID != iso {
				t.Errorf("%+v page 2: %v", q, ids(p.Items))
			}
		}
		yes, no := true, false
		p, _ := c.List(ctx, in, mailcore.ListQuery{Filter: &mailcore.Criteria{Seen: &no}})
		if fmt.Sprint(ids(p.Items)) != fmt.Sprint([]mailcore.MessageID{iso, eu}) {
			t.Errorf("unseen %v", ids(p.Items))
		}
		p, _ = c.List(ctx, in, mailcore.ListQuery{Filter: &mailcore.Criteria{HasAttachment: &yes}})
		if fmt.Sprint(ids(p.Items)) != fmt.Sprint([]mailcore.MessageID{iso}) || p.Total != 1 {
			t.Errorf("attachments %v", ids(p.Items))
		}

		// 検索（全メールボックス）
		other, _ := c.CreateMailbox(ctx, "home", "", "Other")
		o := appendTo(t, c, other, isoMail("別の日本語の件名"))
		sid, err := c.Search(ctx, mailcore.SearchScope{Account: "home"}, mailcore.Criteria{Subject: "日本語"})
		if err != nil {
			t.Fatal(err)
		}
		sp, err := c.SearchResults(ctx, sid, mailcore.ListQuery{})
		if err != nil || sp.Total != 2 || !hasID(sp.Items, iso) || !hasID(sp.Items, o) {
			t.Errorf("search %v %v", ids(sp.Items), err)
		}
		c.CloseSearch(sid)
		_, err = c.SearchResults(ctx, sid, mailcore.ListQuery{})
		kindIs(t, err, mailcore.KindNotFound)

		// フラグ
		if err := c.SetFlags(ctx, []mailcore.MessageID{iso, eu}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagSeen, mailcore.KeywordImportant}}); err != nil {
			t.Fatal(err)
		}
		s, _ = c.Summaries(ctx, []mailcore.MessageID{iso})
		if !s[0].Has(mailcore.FlagSeen) || !s[0].Has(mailcore.KeywordImportant) {
			t.Errorf("flags %v", s[0].Flags)
		}
		// 壊れた ID・一部失敗
		err = c.SetFlags(ctx, []mailcore.MessageID{iso, "home:xnope#1.1", "garbage"}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagFlagged}})
		var me *mailcore.Error
		if !errors.As(err, &me) || me.Partial == nil || len(me.Partial.Succeeded) != 1 || len(me.Partial.Failed) != 2 {
			t.Errorf("partial %v", err)
		}
	})
}

func ids(l []mailcore.Summary) []mailcore.MessageID {
	var out []mailcore.MessageID
	for _, s := range l {
		out = append(out, s.ID)
	}
	return out
}

func hasID(l []mailcore.Summary, id mailcore.MessageID) bool {
	for _, s := range l {
		if s.ID == id {
			return true
		}
	}
	return false
}

func TestDeleteToTrash(t *testing.T) {
	for _, dis := range [][]string{nil, {"MOVE", "UIDPLUS"}} {
		t.Run(fmt.Sprint(dis), func(t *testing.T) {
			servers(t, func(t *testing.T, e *env) {
				e.disable = append(e.disable, dis...)
				c := e.core(t, nil)
				ctx := tctx(t)
				in := inbox(t, c)
				for i := 0; i < 3; i++ {
					appendTo(t, c, in, plainMail(fmt.Sprint("m", i), "Thu, 17 Dec 2026 10:00:00 +0000"))
				}
				p, _ := c.List(ctx, in, mailcore.ListQuery{})
				if len(p.Items) != 3 {
					t.Fatalf("list %v", ids(p.Items))
				}
				// ゴミ箱が無ければ作って移動する
				placed, err := c.Delete(ctx, ids(p.Items[:2]))
				if err != nil {
					t.Fatal(err)
				}
				tr, err := c.SpecialMailbox(ctx, "home", mailcore.UseTrash)
				if err != nil {
					t.Fatal(err)
				}
				left, _ := c.List(ctx, in, mailcore.ListQuery{})
				tp, _ := c.List(ctx, tr, mailcore.ListQuery{})
				if len(left.Items) != 1 || left.Items[0].Envelope.Subject != "m2" || len(tp.Items) != 2 {
					t.Fatalf("inbox %v trash %v", ids(left.Items), ids(tp.Items))
				}
				// 今の場所を返す
				for i, pl := range placed {
					if pl.Mailbox != tr || (pl.ID == "") == !containsStr(e.disable, "UIDPLUS") {
						t.Errorf("placed %d: %+v", i, pl)
					}
				}
				if len(placed) != 2 {
					t.Errorf("placed %+v", placed)
				}
				// ゴミ箱の中で消すと本当に消える
				if gone, err := c.Delete(ctx, ids(tp.Items[:1])); err != nil || len(gone) != 1 || gone[0] != (mailcore.Placement{}) {
					t.Fatal(err)
				}
				tp, _ = c.List(ctx, tr, mailcore.ListQuery{})
				if len(tp.Items) != 1 || tp.Items[0].Envelope.Subject != "m1" {
					t.Errorf("trash %+v", tp.Items)
				}
				// 移動とコピーは新しい ID を返す
				arch, _ := c.CreateMailbox(ctx, "home", "", "Archive")
				nid, err := c.Move(ctx, ids(left.Items), arch)
				if err != nil {
					t.Fatal(err)
				}
				uidplus := !containsStr(e.disable, "UIDPLUS")
				if uidplus {
					if s, err := c.Summaries(ctx, nid); err != nil || len(s) != 1 || s[0].Envelope.Subject != "m2" {
						t.Errorf("moved %v %v", s, err)
					}
				} else if nid[0] != "" {
					t.Errorf("new id without UIDPLUS: %v", nid)
				}
				// 移動前の ID はもう無い
				if s, _ := c.Summaries(ctx, ids(left.Items)); len(s) != 0 {
					t.Errorf("old id still found %v", s)
				}
			})
		})
	}
}

func TestStale(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		box, _ := c.CreateMailbox(ctx, "home", "", "Box")
		old := appendTo(t, c, box, plainMail("old", "Thu, 17 Dec 2026 10:00:00 +0000"))
		events, cancel := c.Subscribe(mailcore.EventFilter{})
		defer cancel()
		// 別のクライアントが消して同じ名前で作り直す（UIDVALIDITY が変わる）
		other := e.backend(t, "", nil)
		if err := other.DeleteMailbox(ctx, "Box"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond) // UIDVALIDITY は秒単位
		if err := other.CreateMailbox(ctx, "Box"); err != nil {
			t.Fatal(err)
		}
		other.Append(ctx, "Box", strings.NewReader(plainMail("new", "Thu, 17 Dec 2026 11:00:00 +0000")), nil, time.Time{})
		p, err := c.List(ctx, box, mailcore.ListQuery{})
		if e.objectID() {
			// MAILBOXID が変わるので別のメールボックス：古い ID は見つからない
			kindIs(t, err, mailcore.KindNotFound)
			_, err = c.Message(ctx, old)
			kindIs(t, err, mailcore.KindNotFound)
			return
		}
		if err != nil || len(p.Items) != 1 || p.Items[0].Envelope.Subject != "new" {
			t.Fatalf("list %v %v", ids(p.Items), err)
		}
		_, err = c.Message(ctx, old)
		kindIs(t, err, mailcore.KindStale)
		if !errors.Is(err, mailcore.ErrStaleID) {
			t.Error("errors.Is(ErrStaleID)")
		}
		// MailboxInvalidated が届いている
		timeout := time.After(2 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.Kind == mailcore.EventMailboxInvalidated && ev.Mailbox == box {
					return
				}
			case <-timeout:
				t.Fatal("no EventMailboxInvalidated")
			}
		}
	})
}

func waitEvent(t *testing.T, ch <-chan mailcore.Event, what string, ok func(mailcore.Event) bool) mailcore.Event {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, open := <-ch:
			if !open {
				t.Fatalf("channel closed waiting for %s", what)
			}
			if ok(ev) {
				return ev
			}
		case <-timeout:
			t.Fatalf("no event: %s", what)
		}
	}
}

func TestWatchEventsAndReconnect(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		px := imaptest.NewProxy(t, e.s.Addr)
		c := e.core(t, func(o *Options, ac *AccountConfig) {
			o.NoWatch = false
			ac.Backend = e.backend(t, px.Addr, e.disable)
		})
		ctx := tctx(t)
		events, cancel := c.Subscribe(mailcore.EventFilter{Accounts: []mailcore.AccountID{"home"}})
		defer cancel()
		waitEvent(t, events, "online", func(ev mailcore.Event) bool {
			a, _ := c.Accounts(ctx)
			return ev.Kind == mailcore.EventAccountState && a[0].State == mailcore.AccountOnline
		})
		in := inbox(t, c)
		// 見張りの開始（INBOX の Status）を待つ
		waitEvent(t, events, "watch started", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMailboxStatus && ev.Mailbox == in
		})

		other := e.backend(t, "", nil)
		other.Append(ctx, "INBOX", strings.NewReader(isoMail("新着")), nil, time.Time{})
		ev := waitEvent(t, events, "added", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMessagesAdded && ev.Mailbox == in && len(ev.Messages) == 1
		})
		s, err := c.Summaries(ctx, ev.Messages)
		if err != nil || len(s) != 1 || s[0].Envelope.Subject != "新着" {
			t.Fatalf("new message %+v %v", s, err)
		}
		if ev.View == 0 {
			t.Error("view not bumped")
		}
		waitEvent(t, events, "status", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMailboxStatus && ev.Status != nil && ev.Status.Messages == 1
		})

		// 切断 → Offline → 指数バックオフで張り直し → Online、Resync
		px.SetDown(true)
		px.Cut()
		waitEvent(t, events, "resync", func(ev mailcore.Event) bool { return ev.Kind == mailcore.EventResync })
		waitEvent(t, events, "offline", func(ev mailcore.Event) bool {
			a, _ := c.Accounts(ctx)
			return ev.Kind == mailcore.EventAccountState && a[0].State == mailcore.AccountOffline
		})
		px.SetDown(false)
		waitEvent(t, events, "online again", func(ev mailcore.Event) bool {
			a, _ := c.Accounts(ctx)
			return ev.Kind == mailcore.EventAccountState && a[0].State == mailcore.AccountOnline
		})
		// 見張りが張り直されると、切れていた間の分を取り直すよう Resync が来る
		waitEvent(t, events, "resync after reconnect", func(ev mailcore.Event) bool { return ev.Kind == mailcore.EventResync })
		other.Append(ctx, "INBOX", strings.NewReader(plainMail("after reconnect", "Thu, 17 Dec 2026 12:00:00 +0000")), nil, time.Time{})
		waitEvent(t, events, "added after reconnect", func(ev mailcore.Event) bool {
			return ev.Kind == mailcore.EventMessagesAdded && ev.Mailbox == in
		})
	})
}

func TestEventOverflow(t *testing.T) {
	c, err := New(Options{NoWatch: true, EventBuffer: 2, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ch, cancel := c.Subscribe(mailcore.EventFilter{})
	for i := 0; i < 5; i++ {
		c.publish(mailcore.Event{Kind: mailcore.EventMessagesAdded, Account: "a", Mailbox: "a:x1"})
	}
	ev := <-ch
	if ev.Kind != mailcore.EventResync {
		t.Errorf("first event %v, want Resync", ev.Kind)
	}
	// フィルタ
	f := mailcore.EventFilter{Messages: []mailcore.MessageID{"a:x1#5.7"}}
	if !match(f, mailcore.Event{Kind: mailcore.EventFlagsChanged, Account: "a", Mailbox: "a:x1", Messages: []mailcore.MessageID{"a:x1#5.7"}}) ||
		match(f, mailcore.Event{Kind: mailcore.EventFlagsChanged, Account: "a", Mailbox: "a:x1", Messages: []mailcore.MessageID{"a:x1#5.8"}}) ||
		match(f, mailcore.Event{Kind: mailcore.EventFlagsChanged, Account: "a", Mailbox: "a:x2"}) {
		t.Error("message filter")
	}
	cancel()
	if _, open := <-ch; open {
		// バッファに残っていた分を読み切る
		for range ch {
		}
	}
}

func TestCharsetGuess(t *testing.T) {
	for _, tc := range []struct{ in, cs, want string }{
		{sjis("ソフトウェア表示"), "", "ソフトウェア表示"},
		{eucjp("ソフトウェア表示"), "", "ソフトウェア表示"},
		{iso2022("漢字"), "", "漢字"},
		{"plain ascii", "us-ascii", "plain ascii"},
		{sjis("機種依存①"), "cp932", "機種依存①"},
		{sjis("表"), "x-unknown-charset", "表"},
	} {
		got, _, lossy := textenc.Decode([]byte(tc.in), tc.cs)
		if got != tc.want || lossy {
			t.Errorf("%q (%s): %q lossy=%v", tc.in, tc.cs, got, lossy)
		}
	}
	if _, _, lossy := textenc.Decode([]byte("bad \xff\xfe utf8"), "utf-8"); !lossy {
		t.Error("lossy not reported")
	}
	if got := textenc.Header(sjis("生の件名")); got != "生の件名" {
		t.Errorf("raw header %q", got)
	}
}

// syncBuf は複数のゴルーチンから書けるログの受け皿。
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// 接続できない間は「オフライン」（理由と次の再接続の予定）を保ち、再試行のたびに
// 「接続中」に戻さない。待っている間の一覧の取得は接続を試さずにすぐ返る。失敗と
// 再接続はログに出る（パスワードは出ない）。
func TestOfflineRetryStatus(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		px := imaptest.NewProxy(t, e.s.Addr)
		px.SetDown(true)
		logs := &syncBuf{}
		c := e.core(t, func(o *Options, ac *AccountConfig) {
			o.NoWatch = false
			o.MinBackoff, o.MaxBackoff = 150*time.Millisecond, 300*time.Millisecond
			o.Logger = log.New(logs, "", 0)
			ac.Backend = e.backend(t, px.Addr, e.disable)
		})
		ctx := tctx(t)
		events, cancel := c.Subscribe(mailcore.EventFilter{Accounts: []mailcore.AccountID{"home"}})
		defer cancel()
		account := func() mailcore.Account { a, _ := c.Accounts(ctx); return a[0] }
		waitEvent(t, events, "offline with a reason", func(ev mailcore.Event) bool {
			a := account()
			return a.State == mailcore.AccountOffline && a.LastError != nil && !a.RetryAt.IsZero()
		})
		// 何度か再試行する間、接続中に戻らない
		until := time.After(800 * time.Millisecond)
	watching:
		for {
			select {
			case <-events:
				if a := account(); a.State != mailcore.AccountOffline || a.LastError == nil {
					t.Fatalf("state while retrying: %+v", a)
				}
			case <-until:
				break watching
			}
		}
		start := time.Now()
		_, err := c.Mailboxes(ctx, "home", mailcore.MailboxListOptions{})
		kindIs(t, err, mailcore.KindUnavailable)
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Errorf("Mailboxes while waiting to retry took %v", d)
		}

		px.SetDown(false)
		waitEvent(t, events, "online", func(ev mailcore.Event) bool { return account().State == mailcore.AccountOnline })
		if a := account(); a.LastError != nil || !a.RetryAt.IsZero() {
			t.Errorf("online account keeps the old reason: %+v", a)
		}
		l := logs.String()
		if !strings.Contains(l, "home: offline:") || !strings.Contains(l, "retrying in") || !strings.Contains(l, "home: connected") {
			t.Errorf("log:\n%s", l)
		}
		if strings.Contains(l, e.s.Password) {
			t.Error("password in the log")
		}
		if n := strings.Count(l, "home: offline:"); n > 2 {
			t.Errorf("the same failure is logged %d times:\n%s", n, l)
		}
	})
}

// TextPrefix / OpenRawPrefix はサーバーから先頭だけ読み、行の終わりで切る。
func TestTextPrefix(t *testing.T) {
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		ctx := tctx(t)
		in := inbox(t, c)
		line := "あいうえお、かきくけこ。0123456789\n" // 49 バイト
		text := strings.Repeat(line, 4000)
		enc := base64.StdEncoding.EncodeToString([]byte(text))
		var wrapped strings.Builder
		for len(enc) > 76 {
			wrapped.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		wrapped.WriteString(enc + "\r\n")
		mails := map[string]string{
			"base64": wrapped.String(),
			"8bit":   strings.ReplaceAll(text, "\n", "\r\n"),
		}
		for cte, body := range mails {
			raw := "From: bob@example.com\r\nTo: alice@example.com\r\nSubject: big\r\nMIME-Version: 1.0\r\n" +
				"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: " + cte + "\r\n\r\n" + body
			id := appendTo(t, c, in, raw)
			tb, err := c.TextPrefix(ctx, id, "", 10000)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(text, "\n", "\r\n")
			if cte == "base64" {
				want = text
			}
			if !tb.Truncated || len(tb.Text) < 9000 || len(tb.Text) > 14000 || !strings.HasPrefix(want, tb.Text) ||
				!strings.HasSuffix(tb.Text, "\n") || tb.Remaining < int64(len(want))-20000 {
				t.Errorf("%s: truncated %v len %d remaining %d", cte, tb.Truncated, len(tb.Text), tb.Remaining)
			}
			full, _ := c.TextPrefix(ctx, id, "", int64(len(raw))*2)
			if full.Truncated || full.Text != want {
				t.Errorf("%s: big limit truncated %v len %d", cte, full.Truncated, len(full.Text))
			}
			rc, err := c.OpenRawPrefix(ctx, id, 100)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			if string(b) != raw[:100] {
				t.Errorf("%s: raw prefix %q", cte, b)
			}
		}
	})
}
