package compose

import (
	"context"
	"encoding/base64"
	"io"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/internal/imaptest"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/core"
	"github.com/ge-editor/gemailclient/mailcore/subject"
)

func newCore(t *testing.T, s *imaptest.Server) *core.Core {
	t.Helper()
	b, err := imapclient.New(imapclient.Config{Server: s.Addr, Security: imapclient.SecurityNone, Username: s.User,
		Password: func(context.Context) (string, error) { return s.Password, nil },
		Timeout:  5 * time.Second, Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	c, err := core.New(core.Options{StateDir: t.TempDir(), NoWatch: true, Logger: log.New(io.Discard, "", 0),
		Accounts: []core.AccountConfig{{ID: "home", DisplayName: "Home", Backend: b,
			Address: mailcore.Address{Name: "アリス", Address: "alice@example.com"}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

const source = "From: =?UTF-8?B?5bGx55Sw?= <yamada@example.jp>\r\n" +
	"To: alice@example.com, carol@example.com\r\nCc: dave@example.com\r\n" +
	"Subject: =?UTF-8?B?5omT44Gh5ZCI44KP44Gb?=\r\n" + // 打ち合わせ
	"Date: Thu, 17 Dec 2026 22:00:00 +0900\r\nMessage-ID: <orig@example.jp>\r\n" +
	"References: <root@example.jp>\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: multipart/mixed; boundary=\"XX\"\r\n\r\n" +
	"--XX\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
	"明日の件です。\r\n> 前の引用\r\n" +
	"--XX\r\nContent-Type: application/octet-stream\r\n" +
	"Content-Disposition: attachment; filename*=utf-8''%E8%B3%87%E6%96%99.bin\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\n" + "AAFiaW5hcnn/" + "\r\n--XX--\r\n"

func TestReplyForwardAndDrafts(t *testing.T) {
	s := imaptest.StartProvider(t, nil)
	c := newCore(t, s)
	cx := ctx(t)
	inbox, err := c.SpecialMailbox(cx, "home", mailcore.UseInbox)
	if err != nil {
		t.Fatal(err)
	}
	src, err := c.Append(cx, inbox, strings.NewReader(source), mailcore.AppendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cp := New(Options{Core: c, TempDir: t.TempDir()})

	nd, err := cp.NewDraft(cx, "home")
	if err != nil || nd.From.Address != "alice@example.com" || nd.From.Name != "アリス" {
		t.Fatalf("new draft %+v %v", nd, err)
	}

	r, err := cp.ReplyDraft(cx, src, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.To) != 1 || r.To[0].Address != "yamada@example.jp" || r.To[0].Name != "山田" || len(r.Cc) != 0 {
		t.Errorf("reply rcpt %+v %+v", r.To, r.Cc)
	}
	if r.Subject != "Re: 打ち合わせ" || r.InReplyToHeader != "orig@example.jp" ||
		strings.Join(r.References, " ") != "root@example.jp orig@example.jp" || r.InReplyTo != src || r.Kind != mailcore.DraftReply {
		t.Errorf("reply headers %+v", r)
	}
	if !strings.Contains(r.Body, "山田 <yamada@example.jp> さんは書きました:\n> 明日の件です。\n>> 前の引用\n") {
		t.Errorf("reply body %q", r.Body)
	}
	ra, err := cp.ReplyDraft(cx, src, true)
	if err != nil {
		t.Fatal(err)
	}
	var cc []string
	for _, a := range ra.Cc {
		cc = append(cc, a.Address)
	}
	if strings.Join(cc, ",") != "carol@example.com,dave@example.com" || ra.Kind != mailcore.DraftReplyAll {
		t.Errorf("reply-all cc %v", cc) // 自分（alice）は除く
	}

	f, err := cp.ForwardDraft(cx, src)
	if err != nil {
		t.Fatal(err)
	}
	if f.Subject != "Fwd: 打ち合わせ" || len(f.To) != 0 || !strings.Contains(f.Body, "Subject: 打ち合わせ\n") ||
		!strings.Contains(f.Body, "明日の件です。") {
		t.Errorf("forward %+v", f)
	}
	if len(f.Attachments) != 1 || f.Attachments[0].Name != "資料.bin" {
		t.Fatalf("forward attachments %+v", f.Attachments)
	}
	if b, _ := os.ReadFile(f.Attachments[0].Path); string(b) != "\x00\x01binary\xff" {
		t.Errorf("attachment content %q", b)
	}

	// 下書き: Drafts が無ければ作られ、Bcc・返信元・添付が戻る
	r.Bcc = []mailcore.Address{{Name: "秘密", Address: "secret@example.com"}}
	r.Body = "了解です。\n" + r.Body
	r.Attachments = f.Attachments
	r.Importance = mailcore.ImportanceHigh
	r.From.Name = "山田, アリス"
	r.ReceiptTo = r.From
	d1, err := cp.Save(cx, r, "")
	if err != nil || d1 == "" {
		t.Fatalf("save %q %v", d1, err)
	}
	drafts, err := c.SpecialMailbox(cx, "home", mailcore.UseDrafts)
	if err != nil {
		mbs, _ := c.Mailboxes(cx, "home", mailcore.MailboxListOptions{})
		for _, mb := range mbs {
			if mb.Name() == "Drafts" {
				drafts = mb.ID
			}
		}
	}
	if drafts == "" {
		t.Fatal("Drafts was not created")
	}
	got, err := cp.Load(cx, d1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Subject != r.Subject || got.Kind != mailcore.DraftReply || got.InReplyTo != src ||
		got.InReplyToHeader != "orig@example.jp" || len(got.Bcc) != 1 || got.Bcc[0].Address != "secret@example.com" ||
		got.Bcc[0].Name != "秘密" || len(got.To) != 1 || got.To[0].Name != "山田" {
		t.Errorf("loaded %+v", got)
	}
	if got.Importance != mailcore.ImportanceHigh || got.ReceiptTo != r.From {
		t.Errorf("loaded importance %q, receipt %+v", got.Importance, got.ReceiptTo)
	}
	if strings.TrimRight(got.Body, "\n") != strings.TrimRight(r.Body, "\n") {
		t.Errorf("loaded body %q, want %q", got.Body, r.Body)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Name != "資料.bin" {
		t.Errorf("loaded attachments %+v", got.Attachments)
	}
	sums, _ := c.Summaries(cx, []mailcore.MessageID{d1})
	if len(sums) != 1 || !sums[0].Has(mailcore.FlagDraft) || !sums[0].Has(mailcore.FlagSeen) {
		t.Errorf("draft flags %+v", sums)
	}

	// 宛先の無い下書きも保存でき、置き換えると前の版は消える（ゴミ箱には入らない）
	empty := nd
	empty.Subject = "メモ"
	d2, err := cp.Save(cx, empty, d1)
	if err != nil {
		t.Fatal(err)
	}
	page, err := c.List(cx, drafts, mailcore.ListQuery{})
	if err != nil || page.Total != 1 || page.Items[0].ID != d2 {
		t.Errorf("drafts after replace %+v %v", page, err)
	}
	if _, err := c.SpecialMailbox(cx, "home", mailcore.UseTrash); err == nil {
		t.Errorf("trash was created by replacing a draft")
	}
}

func TestHelpers(t *testing.T) {
	l := ParseAddresses(`山田 太郎 <yamada@example.jp>, "Doe, John" <john@example.com>; bob@example.com,`)
	if len(l) != 3 || l[0].Name != "山田 太郎" || l[1].Name != "Doe, John" || l[2].Address != "bob@example.com" {
		t.Errorf("ParseAddresses %+v", l)
	}
	if s := FormatAddresses(l); s != `山田 太郎 <yamada@example.jp>, "Doe, John" <john@example.com>, bob@example.com` {
		t.Errorf("FormatAddresses %q", s)
	}
	if subject.ReplySubject("RE: x") != "Re: x" || subject.ForwardSubject("x") != "Fwd: x" {
		t.Error("subject")
	}
	if SafeFilename("../../etc/passwd") != "_.._etc_passwd" || SafeFilename("..") != "" || SafeFilename("a\nb.txt") != "a_b.txt" {
		t.Errorf("SafeFilename %q", SafeFilename("../../etc/passwd"))
	}
	_ = b64
}

// 返信・転送の差出人：元のメールの To・Cc・Bcc にアカウントのアドレスがあれば、そのアカウント。
func TestReplySender(t *testing.T) {
	s := imaptest.StartProvider(t, nil)
	var accts []core.AccountConfig
	for _, a := range [][2]string{{"info", "info@example.com"}, {"take", "take@example.com"}, {"idn", "a@xn--r8jz45g.jp"}} {
		b, err := imapclient.New(imapclient.Config{Server: s.Addr, Security: imapclient.SecurityNone, Username: s.User,
			Password: func(context.Context) (string, error) { return s.Password, nil },
			Timeout:  5 * time.Second, Logger: log.New(io.Discard, "", 0)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.Close() })
		accts = append(accts, core.AccountConfig{ID: mailcore.AccountID(a[0]), Backend: b, Address: mailcore.Address{Name: a[0], Address: a[1]}})
	}
	// どのアカウントも同じメールボックスを見る（1 つの Maildir にまとめた使い方）
	c, err := core.New(core.Options{StateDir: t.TempDir(), NoWatch: true, Logger: log.New(io.Discard, "", 0), Accounts: accts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	cx := ctx(t)
	cp := New(Options{Core: c, TempDir: t.TempDir()})
	for _, tc := range []struct{ name, home, from, rcpt, want, to, cc string }{
		{"To", "take", "x@example.jp", "To: INFO@Example.com", "info", "x@example.jp", ""},
		{"Cc", "take", "x@example.jp", "To: y@example.jp\r\nCc: info@example.com", "info", "x@example.jp", "y@example.jp"},
		{"Bcc", "take", "x@example.jp", "To: y@example.jp\r\nBcc: info@example.com", "info", "x@example.jp", "y@example.jp"},
		{"none", "take", "x@example.jp", "To: list@example.jp", "take", "x@example.jp", "list@example.jp"},
		{"own account wins", "take", "x@example.jp", "To: info@example.com\r\nCc: take@example.com", "take", "x@example.jp", "info@example.com"},
		{"To before Cc", "idn", "x@example.jp", "To: take@example.com\r\nCc: info@example.com", "take", "x@example.jp", "info@example.com"},
		{"IDN", "take", "x@example.jp", "To: a@xn--r8jz45g.jp", "idn", "x@example.jp", ""},
		// 自分が送ったメールへの返信は、送ったアカウントのまま、元の宛先へ
		{"sent by self", "take", "take@example.com", "To: x@example.jp\r\nCc: info@example.com", "take", "x@example.jp", "info@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inbox, err := c.SpecialMailbox(cx, mailcore.AccountID(tc.home), mailcore.UseInbox)
			if err != nil {
				t.Fatal(err)
			}
			id, err := c.Append(cx, inbox, strings.NewReader("From: "+tc.from+"\r\n"+tc.rcpt+"\r\nSubject: s\r\nMessage-ID: <"+strings.ReplaceAll(tc.name, " ", "")+"@x>\r\n\r\nbody\r\n"), mailcore.AppendOptions{})
			if err != nil {
				t.Fatal(err)
			}
			r, err := cp.ReplyDraft(cx, id, true)
			if err != nil {
				t.Fatal(err)
			}
			if string(r.Account) != tc.want || r.From.Name != tc.want || FormatAddresses(r.To) != tc.to || FormatAddresses(r.Cc) != tc.cc {
				t.Errorf("reply account %s from %+v to %v cc %v", r.Account, r.From, r.To, r.Cc)
			}
			f, err := cp.ForwardDraft(cx, id)
			if err != nil || string(f.Account) != tc.want || f.From.Name != tc.want {
				t.Errorf("forward account %s from %+v (%v)", f.Account, f.From, err)
			}
		})
	}
}
