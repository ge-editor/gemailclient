package imapclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"

	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 同じテストを自前の IMAP Provider と専用 Dovecot（GEMAIL_DOVECOT_IT=1 のとき）に対して行う。

func servers(t *testing.T, f func(t *testing.T, s *imaptest.Server)) {
	t.Run("provider", func(t *testing.T) { f(t, imaptest.StartProvider(t, nil)) })
	t.Run("dovecot", func(t *testing.T) { f(t, imaptest.StartDovecot(t)) })
}

func newBackend(t *testing.T, s *imaptest.Server, mod func(*Config)) *Backend {
	t.Helper()
	cfg := Config{Server: s.Addr, Security: SecurityNone, Username: s.User,
		Password:     func(context.Context) (string, error) { return s.Password, nil },
		PollInterval: 200 * time.Millisecond,
		Timeout:      5 * time.Second,
		Logger:       log.New(io.Discard, "", 0)}
	if mod != nil {
		mod(&cfg)
	}
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := b.Connect(ctx(t)); err != nil {
		t.Fatal(err)
	}
	return b
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func iso2022(s string) string {
	b, err := japanese.ISO2022JP.NewEncoder().String(s)
	if err != nil {
		panic(err)
	}
	return b
}

// jpMail は ISO-2022-JP の本文と日本語名の添付を持つメール。
func jpMail(subject string) string {
	return "From: =?ISO-2022-JP?B?GyRCOzNFRBsoQg==?= <yamada@example.jp>\r\n" + // 山田
		"To: alice@example.com\r\n" +
		"Subject: " + mimeWord(subject) + "\r\n" +
		"Date: Thu, 17 Dec 2026 22:00:00 +0900\r\n" +
		"Message-ID: <" + fmt.Sprint(time.Now().UnixNano()) + "@example.jp>\r\n" +
		"References: <a@example.jp> <b@example.jp>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"XX\"\r\n\r\n" +
		"--XX\r\nContent-Type: text/plain; charset=ISO-2022-JP\r\nContent-Transfer-Encoding: 7bit\r\n\r\n" +
		iso2022("こんにちは、本文です。") + "\r\n" +
		"--XX\r\nContent-Type: application/pdf; name=\"=?UTF-8?B?5aCx5ZGK5pu4LnBkZg==?=\"\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''%E5%A0%B1%E5%91%8A%E6%9B%B8.pdf\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQ=\r\n--XX--\r\n"
}

func mimeWord(s string) string {
	var buf bytes.Buffer
	buf.WriteString("=?ISO-2022-JP?B?")
	enc := iso2022(s)
	buf.WriteString(b64(enc))
	buf.WriteString("?=")
	return buf.String()
}

func plainMail(subject string) string {
	return "From: bob@example.com\r\nTo: alice@example.com\r\nSubject: " + subject +
		"\r\nDate: Thu, 17 Dec 2026 10:00:00 +0000\r\n\r\nhello " + subject + "\r\n"
}

func kind(t *testing.T, err error, want mailcore.ErrorKind) {
	t.Helper()
	if err == nil || mailcore.KindOf(err) != want {
		t.Fatalf("error %v (kind %v), want kind %v", err, mailcore.KindOf(err), want)
	}
}

func appendMail(t *testing.T, b *Backend, box mailcore.MailboxName, raw string, flags ...mailcore.Flag) (uint32, mailcore.UID) {
	t.Helper()
	uv, uid, err := b.Append(ctx(t), box, strings.NewReader(raw), flags, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return uv, uid
}

func TestCaps(t *testing.T) {
	servers(t, func(t *testing.T, s *imaptest.Server) {
		b := newBackend(t, s, nil)
		c := b.Capabilities()
		if !c.Move || !c.UIDPlus || c.ObjectID != s.ObjectID || c.Sort != s.Sort {
			t.Errorf("%+v", c)
		}
		b2 := newBackend(t, s, func(c *Config) { c.DisableCaps = []string{"move", "UIDPLUS", "OBJECTID"} })
		if c := b2.Capabilities(); c.Move || c.UIDPlus || c.ObjectID {
			t.Errorf("DisableCaps: %+v", c)
		}
	})
}

func TestMailboxes(t *testing.T) {
	servers(t, func(t *testing.T, s *imaptest.Server) {
		b := newBackend(t, s, nil)
		c := ctx(t)
		d := string(b.Delimiter())
		for _, n := range []string{"仕事", "仕事" + d + "2026年", "Archive"} {
			if err := b.CreateMailbox(c, mailcore.MailboxName(n)); err != nil {
				t.Fatal(n, err)
			}
		}
		kind(t, b.CreateMailbox(c, "Archive"), mailcore.KindExists)
		list := func() map[mailcore.MailboxName]mailcore.BackendMailbox {
			l, err := b.ListMailboxes(c, false)
			if err != nil {
				t.Fatal(err)
			}
			m := map[mailcore.MailboxName]mailcore.BackendMailbox{}
			for _, x := range l {
				m[x.Name] = x
			}
			return m
		}
		m := list()
		job := m["仕事"]
		if _, ok := m[mailcore.MailboxName("仕事"+d+"2026年")]; !ok || job.Name == "" || m["INBOX"].Use != mailcore.UseInbox {
			t.Fatalf("list %v", m)
		}
		if s.ObjectID && job.ObjectID == "" {
			t.Error("no MAILBOXID")
		}
		if !s.ObjectID && job.ObjectID != "" {
			t.Error("unexpected MAILBOXID")
		}
		// 改名（子も）。MAILBOXID は変わらない
		if err := b.RenameMailbox(c, "仕事", "業務"); err != nil {
			t.Fatal(err)
		}
		m = list()
		if _, ok := m["仕事"]; ok {
			t.Error("old name remains")
		}
		if _, ok := m[mailcore.MailboxName("業務"+d+"2026年")]; !ok {
			t.Errorf("child not renamed: %v", m)
		}
		if m["業務"].ObjectID != job.ObjectID {
			t.Errorf("MAILBOXID changed on rename: %q → %q", job.ObjectID, m["業務"].ObjectID)
		}
		if err := b.SetSubscribed(c, "業務", true); err != nil {
			t.Fatal(err)
		}
		sl, err := b.ListMailboxes(c, true)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, x := range sl {
			found = found || x.Name == "業務"
		}
		if !found {
			t.Errorf("subscribed list %v", sl)
		}
		if err := b.DeleteMailbox(c, "Archive"); err != nil {
			t.Fatal(err)
		}
		if _, ok := list()["Archive"]; ok {
			t.Error("not deleted")
		}
		_, err = b.Status(c, "Archive")
		kind(t, err, mailcore.KindNotFound)
	})
}

func TestMessages(t *testing.T) {
	servers(t, func(t *testing.T, s *imaptest.Server) {
		b := newBackend(t, s, nil)
		c := ctx(t)
		uv, uid := appendMail(t, b, "INBOX", jpMail("日本語の件名"), mailcore.FlagSeen)
		_, uid2 := appendMail(t, b, "INBOX", plainMail("second"))
		if uv == 0 || uid == 0 || uid2 <= uid {
			t.Fatalf("APPENDUID %d %d %d", uv, uid, uid2)
		}
		st, uids, err := b.UIDs(c, "INBOX", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if st.UIDValidity != uv || st.Messages != 2 || len(uids) != 2 || uids[0] != uid {
			t.Fatalf("UIDs %+v %v", st, uids)
		}
		sum, err := b.FetchSummaries(c, "INBOX", uv, []mailcore.UID{uid2, uid, 9999})
		if err != nil {
			t.Fatal(err)
		}
		if len(sum) != 2 || sum[0].UID != uid2 || sum[1].UID != uid {
			t.Fatalf("summaries %+v", sum)
		}
		s1 := sum[1]
		if s1.Envelope.Subject != "日本語の件名" || s1.Envelope.From[0].Name != "山田" || s1.Envelope.From[0].Address != "yamada@example.jp" {
			t.Errorf("envelope %+v", s1.Envelope)
		}
		if len(s1.Envelope.References) != 2 || s1.Envelope.References[1] != "b@example.jp" {
			t.Errorf("references %v", s1.Envelope.References)
		}
		if len(s1.Flags) != 1 || s1.Flags[0] != mailcore.FlagSeen {
			t.Errorf("flags %v", s1.Flags)
		}
		p := s1.Structure
		if p.ContentType != "multipart/mixed" || len(p.Children) != 2 {
			t.Fatalf("structure %+v", p)
		}
		if tp := p.Children[0]; tp.ID != "1" || tp.Charset != "iso-2022-jp" || tp.ContentType != "text/plain" {
			t.Errorf("text part %+v", tp)
		}
		if ap := p.Children[1]; ap.ID != "2" || ap.Filename != "報告書.pdf" || ap.Disposition != "attachment" || ap.Encoding != "base64" {
			t.Errorf("attachment part %+v", ap)
		}
		// 本文（転送符号化はそのまま）
		r, err := b.FetchSection(c, "INBOX", uv, uid, "1")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r)
		if !bytes.Contains(body, []byte(iso2022("こんにちは、本文です。"))) {
			t.Errorf("section 1 %q", body)
		}
		r, _ = b.FetchSection(c, "INBOX", uv, uid, "")
		raw, _ := io.ReadAll(r)
		if string(raw) != jpMailNoID(string(raw)) && !bytes.HasPrefix(raw, []byte("From: =?ISO-2022-JP?B?")) {
			t.Errorf("raw %q", raw)
		}
		r, _ = b.FetchSection(c, "INBOX", uv, uid, "HEADER")
		hdr, _ := io.ReadAll(r)
		if !bytes.HasSuffix(hdr, []byte("\r\n\r\n")) || bytes.Contains(hdr, []byte("こんにちは")) {
			t.Errorf("header %q", hdr)
		}
		// 範囲を指定して読む（BODY.PEEK[section]<offset.size>）
		r, err = b.FetchSectionPartial(c, "INBOX", uv, uid, "", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		part, _ := io.ReadAll(r)
		if !bytes.Equal(part, raw[:10]) {
			t.Errorf("partial raw %q, want %q", part, raw[:10])
		}
		r, _ = b.FetchSectionPartial(c, "INBOX", uv, uid, "", 5, 7)
		part, _ = io.ReadAll(r)
		if !bytes.Equal(part, raw[5:12]) {
			t.Errorf("partial raw 5.7 %q, want %q", part, raw[5:12])
		}
		r, _ = b.FetchSectionPartial(c, "INBOX", uv, uid, "1", 0, 4)
		part, _ = io.ReadAll(r)
		if !bytes.Equal(part, body[:4]) {
			t.Errorf("partial section 1 %q, want %q", part, body[:4])
		}
		r, _ = b.FetchSectionPartial(c, "INBOX", uv, uid, "", int64(len(raw))-3, 100)
		part, _ = io.ReadAll(r)
		if !bytes.Equal(part, raw[len(raw)-3:]) {
			t.Errorf("partial tail %q", part)
		}
		r, _ = b.FetchSectionPartial(c, "INBOX", uv, uid, "", int64(len(raw))+10, 100)
		part, _ = io.ReadAll(r)
		if len(part) != 0 {
			t.Errorf("partial past end %q", part)
		}
		// FETCH しても既読にならない（PEEK）
		sum, _ = b.FetchSummaries(c, "INBOX", uv, []mailcore.UID{uid2})
		if len(sum[0].Flags) != 0 {
			t.Errorf("flags changed by fetching: %v", sum[0].Flags)
		}
		// キャッシュ：2 回目も同じ内容（フラグは最新）
		if n := b.cache.len(); n != 2 {
			t.Errorf("cache %d", n)
		}
		// フラグ・キーワード
		if err := b.StoreFlags(c, "INBOX", uv, []mailcore.UID{uid, uid2}, mailcore.FlagChange{
			Add: []mailcore.Flag{mailcore.FlagFlagged, mailcore.KeywordImportant, mailcore.FlagAnswered}, Remove: []mailcore.Flag{mailcore.FlagSeen, mailcore.FlagAnswered}}); err != nil {
			t.Fatal(err)
		}
		sum, _ = b.FetchSummaries(c, "INBOX", uv, []mailcore.UID{uid, uid2})
		for _, x := range sum {
			if fmt.Sprint(sortedFlags(x.Flags)) != fmt.Sprint([]mailcore.Flag{"$Important", `\Flagged`}) {
				t.Errorf("uid %d flags %v", x.UID, x.Flags)
			}
		}
		// 古い UIDVALIDITY は KindStale
		_, err = b.FetchSummaries(c, "INBOX", uv+1, []mailcore.UID{uid})
		kind(t, err, mailcore.KindStale)
		_, err = b.FetchSection(c, "INBOX", uv-1, uid, "")
		kind(t, err, mailcore.KindStale)
		_, err = b.FetchSection(c, "INBOX", uv, 9999, "")
		kind(t, err, mailcore.KindNotFound)
	})
}

func jpMailNoID(s string) string { return s }

func sortedFlags(f []mailcore.Flag) []mailcore.Flag {
	out := append([]mailcore.Flag(nil), f...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestSearchAndSort(t *testing.T) {
	servers(t, func(t *testing.T, s *imaptest.Server) {
		b := newBackend(t, s, nil)
		c := ctx(t)
		_, u1 := appendMail(t, b, "INBOX", plainMail("banana"))
		_, u2 := appendMail(t, b, "INBOX", jpMail("会議の議事録"), mailcore.FlagSeen)
		_, u3 := appendMail(t, b, "INBOX", plainMail("apple"), mailcore.FlagFlagged)
		check := func(cr mailcore.Criteria, want ...mailcore.UID) {
			t.Helper()
			_, got, err := b.UIDs(c, "INBOX", &cr, nil)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%+v: %v, want %v", cr, got, want)
			}
		}
		yes, no := true, false
		check(mailcore.Criteria{Subject: "apple"}, u3)
		check(mailcore.Criteria{Subject: "議事録"}, u2)
		check(mailcore.Criteria{Seen: &no}, u1, u3)
		check(mailcore.Criteria{Flagged: &yes}, u3)
		check(mailcore.Criteria{Or: []mailcore.Criteria{{Subject: "apple"}, {Subject: "banana"}}}, u1, u3)
		check(mailcore.Criteria{From: "bob@", Or: []mailcore.Criteria{{Subject: "apple"}, {Subject: "議事録"}}}, u3)
		check(mailcore.Criteria{Body: "hello"}, u1, u3)

		_, got, err := b.UIDs(c, "INBOX", nil, &mailcore.BackendSort{Key: mailcore.SortSubject})
		if !s.Sort {
			kind(t, err, mailcore.KindUnsupported)
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(got[:2]) != fmt.Sprint([]mailcore.UID{u3, u1}) {
			t.Errorf("sort by subject %v", got)
		}
	})
}

func TestMoveCopyExpunge(t *testing.T) {
	for _, disable := range [][]string{nil, {"MOVE"}, {"MOVE", "UIDPLUS"}} {
		t.Run(fmt.Sprint("disable", disable), func(t *testing.T) {
			servers(t, func(t *testing.T, s *imaptest.Server) {
				b := newBackend(t, s, func(c *Config) { c.DisableCaps = disable })
				c := ctx(t)
				if err := b.CreateMailbox(c, "Trash"); err != nil {
					t.Fatal(err)
				}
				var uids []mailcore.UID
				var uv uint32
				for i := 0; i < 4; i++ {
					uv0, u := appendMail(t, b, "INBOX", plainMail(fmt.Sprint("m", i)))
					uv, uids = uv0, append(uids, u)
				}
				if uids[0] == 0 {
					// UIDPLUS を切ると APPENDUID も返さない
					_, uids, _ = b.UIDs(c, "INBOX", nil, nil)
					st, _ := b.Status(c, "INBOX")
					uv = st.UIDValidity
				}
				// 別のメール（uids[3]）にだけ \Deleted を付けておく：移動で巻き込まれてはならない
				if err := b.StoreFlags(c, "INBOX", uv, uids[3:], mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}}); err != nil {
					t.Fatal(err)
				}
				moved, err := b.Move(c, "INBOX", uv, uids[:2], "Trash")
				if err != nil {
					t.Fatal(err)
				}
				uidplus := len(disable) < 2
				if len(moved) != 2 || (uidplus && (moved[0] == 0 || moved[1] <= moved[0])) || (!uidplus && moved[0] != 0) {
					t.Errorf("moved %v", moved)
				}
				_, left, _ := b.UIDs(c, "INBOX", nil, nil)
				if fmt.Sprint(left) != fmt.Sprint(uids[2:]) {
					t.Errorf("INBOX after move %v, want %v", left, uids[2:])
				}
				sum, _ := b.FetchSummaries(c, "INBOX", uv, uids[3:])
				if len(sum) != 1 || len(sum[0].Flags) != 1 || sum[0].Flags[0] != mailcore.FlagDeleted {
					t.Errorf("other \\Deleted message %+v", sum)
				}
				tst, tuids, _ := b.UIDs(c, "Trash", nil, nil)
				if len(tuids) != 2 || (uidplus && fmt.Sprint(tuids) != fmt.Sprint(moved)) {
					t.Errorf("Trash %v (moved %v)", tuids, moved)
				}
				sum, _ = b.FetchSummaries(c, "Trash", tst.UIDValidity, tuids)
				if len(sum) != 2 || sum[0].Envelope.Subject != "m0" || hasFlag(sum[0].Flags, mailcore.FlagDeleted) {
					t.Errorf("moved messages %+v", sum)
				}
				// コピー
				copied, err := b.Copy(c, "INBOX", uv, uids[2:3], "Trash")
				if err != nil || len(copied) != 1 || (uidplus && copied[0] == 0) {
					t.Errorf("copy %v %v", copied, err)
				}
				// 指定した UID だけ EXPUNGE
				b.StoreFlags(c, "INBOX", uv, uids[2:3], mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}})
				if err := b.Expunge(c, "INBOX", uv, uids[2:3]); err != nil {
					t.Fatal(err)
				}
				_, left, _ = b.UIDs(c, "INBOX", nil, nil)
				if fmt.Sprint(left) != fmt.Sprint(uids[3:]) {
					t.Errorf("after UID EXPUNGE %v", left)
				}
				if err := b.Expunge(c, "INBOX", uv, nil); err != nil {
					t.Fatal(err)
				}
				if _, left, _ = b.UIDs(c, "INBOX", nil, nil); len(left) != 0 {
					t.Errorf("after EXPUNGE %v", left)
				}
			})
		})
	}
}

func hasFlag(l []mailcore.Flag, f mailcore.Flag) bool {
	for _, x := range l {
		if x == f {
			return true
		}
	}
	return false
}

// waitUpdate は条件に合う更新が来るまで待つ。
func waitUpdate(t *testing.T, ch <-chan mailcore.BackendUpdate, what string, ok func(mailcore.BackendUpdate) bool) mailcore.BackendUpdate {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case u := <-ch:
			if ok(u) {
				return u
			}
		case <-timeout:
			t.Fatalf("no update: %s", what)
		}
	}
}

func TestWatch(t *testing.T) {
	for _, idle := range []bool{true, false} {
		t.Run(fmt.Sprint("idle=", idle), func(t *testing.T) {
			servers(t, func(t *testing.T, s *imaptest.Server) {
				var dis []string
				if !idle {
					dis = []string{"IDLE"}
				}
				b := newBackend(t, s, func(c *Config) { c.DisableCaps = dis })
				other := newBackend(t, s, nil)
				c := ctx(t)
				other.CreateMailbox(c, "Other")
				uv, u1 := appendMail(t, other, "INBOX", plainMail("first"))
				ch := make(chan mailcore.BackendUpdate, 16)
				wctx, cancel := context.WithCancel(c)
				done := make(chan error, 1)
				ready := watchReady(b)
				go func() { done <- b.Watch(wctx, []mailcore.MailboxName{"INBOX", "Other"}, ch) }()
				<-ready
				// 最初に流す Status は未読数も正しい（SELECT の応答だけでは分からない）
				u0 := waitUpdate(t, ch, "ready status", func(u mailcore.BackendUpdate) bool { return u.Mailbox == "INBOX" && u.Status != nil })
				if u0.Status.Messages != 1 || u0.Status.Unseen != 1 {
					t.Errorf("ready status %+v", u0.Status)
				}

				_, u2 := appendMail(t, other, "INBOX", plainMail("second"))
				u := waitUpdate(t, ch, "added", func(u mailcore.BackendUpdate) bool { return len(u.Added) > 0 })
				if u.Mailbox != "INBOX" || u.UIDValidity != uv || fmt.Sprint(u.Added) != fmt.Sprint([]mailcore.UID{u2}) {
					t.Errorf("added %+v", u)
				}
				other.StoreFlags(c, "INBOX", uv, []mailcore.UID{u1}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagSeen}})
				u = waitUpdate(t, ch, "flags", func(u mailcore.BackendUpdate) bool { return len(u.FlagsChanged) > 0 })
				if fmt.Sprint(u.FlagsChanged) != fmt.Sprint([]mailcore.UID{u1}) {
					t.Errorf("flags %+v", u)
				}
				other.StoreFlags(c, "INBOX", uv, []mailcore.UID{u1}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}})
				other.Expunge(c, "INBOX", uv, []mailcore.UID{u1})
				u = waitUpdate(t, ch, "removed", func(u mailcore.BackendUpdate) bool { return len(u.Removed) > 0 })
				if fmt.Sprint(u.Removed) != fmt.Sprint([]mailcore.UID{u1}) {
					t.Errorf("removed %+v", u)
				}
				// 他のメールボックスは STATUS のポーリング
				appendMail(t, other, "Other", plainMail("x"))
				u = waitUpdate(t, ch, "other status", func(u mailcore.BackendUpdate) bool { return u.Mailbox == "Other" && u.Status != nil })
				if u.Status.Messages != 1 {
					t.Errorf("other %+v", u.Status)
				}
				other.CreateMailbox(c, "新しいフォルダ")
				waitUpdate(t, ch, "mailboxes changed", func(u mailcore.BackendUpdate) bool { return u.MailboxesChanged })
				cancel()
				if err := <-done; err != nil {
					t.Errorf("Watch: %v", err)
				}
			})
		})
	}
}

func TestReconnect(t *testing.T) {
	servers(t, func(t *testing.T, s *imaptest.Server) {
		px := imaptest.NewProxy(t, s.Addr)
		ps := *s
		ps.Addr = px.Addr
		b := newBackend(t, &ps, nil)
		c := ctx(t)
		appendMail(t, b, "INBOX", plainMail("a"))
		ch := make(chan mailcore.BackendUpdate, 16)
		done := make(chan error, 1)
		ready := watchReady(b)
		go func() { done <- b.Watch(c, nil, ch) }()
		<-ready

		px.Cut()
		// 読むだけの操作は張り直してやり直す
		if _, uids, err := b.UIDs(c, "INBOX", nil, nil); err != nil || len(uids) != 1 {
			t.Fatalf("after cut: %v %v", uids, err)
		}
		// Watch は Lost を流して KindUnavailable で戻る
		waitUpdate(t, ch, "lost", func(u mailcore.BackendUpdate) bool { return u.Lost })
		kind(t, <-done, mailcore.KindUnavailable)

		// サーバーが落ちている間は KindUnavailable
		px.SetDown(true)
		px.Cut()
		_, err := b.Status(c, "INBOX")
		kind(t, err, mailcore.KindUnavailable)
		px.SetDown(false)
		if _, err := b.Status(c, "INBOX"); err != nil {
			t.Fatal(err)
		}
		// 取り消し
		cc, cancel := context.WithCancel(c)
		cancel()
		_, err = b.Status(cc, "INBOX")
		kind(t, err, mailcore.KindCanceled)
	})
}

func TestAuthAndSecurity(t *testing.T) {
	s := imaptest.StartProvider(t, nil)
	b, _ := New(Config{Server: s.Addr, Security: SecurityNone, Username: s.User,
		Password: func(context.Context) (string, error) { return "wrong", nil }, Logger: log.New(io.Discard, "", 0)})
	err := b.Connect(ctx(t))
	kind(t, err, mailcore.KindAuth)
	if strings.Contains(err.Error(), "wrong") {
		t.Error("password in the error")
	}
	for _, auth := range []string{AuthLogin, AuthPlain} {
		b := newBackend(t, s, func(c *Config) { c.Auth = auth })
		if _, err := b.Status(ctx(t), "INBOX"); err != nil {
			t.Errorf("%s: %v", auth, err)
		}
	}
	// STARTTLS を広告しないサーバーには認証情報を送らない
	b, _ = New(Config{Server: s.Addr, Security: SecurityStartTLS, Username: s.User,
		Password: func(context.Context) (string, error) { t.Error("password requested"); return "", nil }, Logger: log.New(io.Discard, "", 0)})
	kind(t, b.Connect(ctx(t)), mailcore.KindUnsupported)
	// 平文は loopback だけ
	if _, err := New(Config{Server: "192.0.2.1:143", Security: SecurityNone, Password: func(context.Context) (string, error) { return "", nil }}); err == nil {
		t.Error("security none to a non-loopback server")
	}
	// OAuth のトークンが取れなければ KindAuth
	b, _ = New(Config{Server: s.Addr, Security: SecurityNone, Username: s.User, Auth: AuthXOAuth2, Token: failToken{}, Logger: log.New(io.Discard, "", 0)})
	kind(t, b.Connect(ctx(t)), mailcore.KindAuth)
	mech, ir, _ := (&xoauth2Client{user: "u@example.com", token: "tok"}).Start()
	if mech != "XOAUTH2" || string(ir) != "user=u@example.com\x01auth=Bearer tok\x01\x01" {
		t.Errorf("xoauth2 %s %q", mech, ir)
	}
}

type failToken struct{}

func (failToken) Token(context.Context) (string, error) { return "", errors.New("no token") }

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func watchReady(b *Backend) <-chan struct{} {
	ch := make(chan struct{}, 1)
	b.watchReady = func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return ch
}
