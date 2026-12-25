package imapprovider

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
	"golang.org/x/crypto/bcrypt"

	"github.com/ge-editor/gemailclient/maildir"
)

const (
	testUser = "me"
	testPass = "secret"
)

var testHash = func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte(testPass), bcrypt.MinCost)
	return string(h)
}()

type testServer struct {
	p    *Provider
	addr string
	root string
}

// startProvider は一時 Maildir（root が空なら作る）で Provider を 127.0.0.1 の空きポートに起動する。
func startProvider(t *testing.T, root string, interval time.Duration) *testServer {
	t.Helper()
	return startProviderCache(t, root, interval, "")
}

// startProviderCache は cacheDir にディスクのキャッシュを置く Provider を動かす。
func startProviderCache(t *testing.T, root string, interval time.Duration, cacheDir string) *testServer {
	t.Helper()
	if root == "" {
		root = filepath.Join(t.TempDir(), "Maildir")
	}
	cfg := &Config{
		Listen:       "127.0.0.1:0",
		SyncInterval: Duration{interval},
		Users:        []User{{Name: testUser, PasswordHash: testHash, Maildir: root}},
		CacheDir:     cacheDir,
	}
	var logBuf bytes.Buffer
	p, err := New(cfg, log.New(&syncWriter{w: &logBuf}, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go p.Serve(l)
	ts := &testServer{p: p, addr: l.Addr().String(), root: root}
	t.Cleanup(func() { ts.close() })
	return ts
}

func (ts *testServer) close() { ts.p.Close() }

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *syncWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.w.Write(b)
}

func dial(t *testing.T, addr string, h *imapclient.UnilateralDataHandler) *imapclient.Client {
	t.Helper()
	c, err := imapclient.DialInsecure(addr, clientOptions(h))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.Login(testUser, testPass).Wait(); err != nil {
		t.Fatal(err)
	}
	return c
}

// clientOptions は ge と同じく encoded-word の ISO-2022-JP なども解く設定。
func clientOptions(h *imapclient.UnilateralDataHandler) *imapclient.Options {
	return &imapclient.Options{
		UnilateralDataHandler: h,
		WordDecoder:           &mime.WordDecoder{CharsetReader: charset.Reader},
	}
}

func appendMsg(t *testing.T, c *imapclient.Client, mbox, body string, flags ...imap.Flag) *imap.AppendData {
	t.Helper()
	cmd := c.Append(mbox, int64(len(body)), &imap.AppendOptions{Flags: flags})
	if _, err := io.WriteString(cmd, body); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func testMail(subject string) string {
	return "From: a@example.com\r\nTo: me@example.com\r\nSubject: " + subject +
		"\r\nDate: Thu, 17 Dec 2026 10:00:00 +0900\r\nMessage-ID: <" + strings.ReplaceAll(subject, " ", "_") +
		"@example.com>\r\n\r\nbody of " + subject + "\r\n"
}

// jpMail は ISO-2022-JP の件名と本文（件名「日本語のテスト」、本文「こんにちは」）。
const jpMail = "From: =?ISO-2022-JP?B?GyRCOzNFREJATzobKEI=?= <yamada@example.jp>\r\nTo: me@example.com\r\n" +
	"Subject: =?ISO-2022-JP?B?GyRCRnxLXDhsJE4lRiU5JUgbKEI=?=\r\nMIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=ISO-2022-JP\r\n\r\n\x1b$B$3$s$K$A$O\x1b(B\r\n"

func uids(msgs []*imapclient.FetchMessageBuffer) []imap.UID {
	var out []imap.UID
	for _, m := range msgs {
		out = append(out, m.UID)
	}
	return out
}

func flagStrings(f []imap.Flag) []string {
	var out []string
	for _, x := range f {
		if x != flagRecent {
			out = append(out, string(x))
		}
	}
	sort.Strings(out)
	return out
}

func fetchFlags(t *testing.T, c *imapclient.Client) map[imap.UID][]string {
	t.Helper()
	msgs, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	out := map[imap.UID][]string{}
	for _, m := range msgs {
		out[m.UID] = flagStrings(m.Flags)
	}
	return out
}

func TestBasicCommands(t *testing.T) {
	ts := startProvider(t, "", time.Hour)
	c := dial(t, ts.addr, nil)

	caps, err := c.Capability().Wait()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []imap.Cap{imap.CapIMAP4rev1, imap.CapUIDPlus, imap.CapMove, imap.CapIdle, imap.CapObjectID, imap.CapNamespace} {
		if !caps.Has(want) {
			t.Errorf("CAPABILITY lacks %s: %v", want, caps)
		}
	}

	// CREATE（日本語・階層）と SUBSCRIBE と LIST / LSUB
	for _, n := range []string{"Archive", "仕事", "仕事.2026", "Trash"} {
		if err := c.Create(n, nil).Wait(); err != nil {
			t.Fatalf("CREATE %s: %v", n, err)
		}
	}
	if err := c.Create("仕事", nil).Wait(); err == nil {
		t.Error("CREATE of an existing mailbox succeeded")
	}
	c.Subscribe("仕事").Wait()
	c.Subscribe("Archive").Wait()
	list, err := c.List("", "*", nil).Collect()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	attrs := map[string][]imap.MailboxAttr{}
	for _, l := range list {
		names = append(names, l.Mailbox)
		attrs[l.Mailbox] = l.Attrs
		if l.Delim != '.' {
			t.Errorf("delimiter %q", l.Delim)
		}
	}
	if want := []string{"INBOX", "Archive", "Trash", "仕事", "仕事.2026"}; !reflect.DeepEqual(names, want) {
		t.Errorf("LIST = %q, want %q", names, want)
	}
	if !containsAttr(attrs["仕事"], imap.MailboxAttrHasChildren) || !containsAttr(attrs["Trash"], imap.MailboxAttrTrash) {
		t.Errorf("LIST attrs = %v", attrs)
	}
	lsub, err := c.List("", "*", &imap.ListOptions{SelectSubscribed: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	names = nil
	for _, l := range lsub {
		names = append(names, l.Mailbox)
	}
	if want := []string{"Archive", "仕事"}; !reflect.DeepEqual(names, want) {
		t.Errorf("LSUB = %q", names)
	}
	// ディスク上は Dovecot と同じ修正 UTF-7
	if _, err := os.Stat(filepath.Join(ts.root, ".&TtVOiw-.2026", "maildirfolder")); err != nil {
		t.Error(err)
	}

	// APPEND（APPENDUID、フラグとキーワード、INTERNALDATE）
	date := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cmd := c.Append("INBOX", int64(len(testMail("one"))), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagFlagged, "$Important"}, Time: date})
	io.WriteString(cmd, testMail("one"))
	cmd.Close()
	ad, err := cmd.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if ad.UID != 1 || ad.UIDValidity == 0 {
		t.Errorf("APPENDUID = %+v", ad)
	}
	appendMsg(t, c, "INBOX", testMail("two"), imap.FlagSeen)
	appendMsg(t, c, "INBOX", jpMail)
	appendMsg(t, c, "INBOX", testMail("four"))

	// STATUS（MAILBOXID は uidlist の GUID）
	st, err := c.Status("INBOX", &imap.StatusOptions{NumMessages: true, UIDNext: true, UIDValidity: true, NumUnseen: true, MailboxID: true, Size: true}).Wait()
	if err != nil {
		t.Fatal(err)
	}
	guid, _ := (&maildir.Store{Root: ts.root}).GUID("INBOX")
	if *st.NumMessages != 4 || st.UIDNext != 5 || *st.NumUnseen != 3 || st.MailboxID != guid || st.MailboxID == "" || *st.Size == 0 {
		t.Errorf("STATUS = %+v (guid %s)", st, guid)
	}

	// SELECT（MAILBOXID）
	sel, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	if sel.NumMessages != 4 || sel.UIDValidity != ad.UIDValidity || sel.UIDNext != 5 || sel.MailboxID != guid {
		t.Errorf("SELECT = %+v", sel)
	}

	// FETCH
	msgs, err := c.Fetch(imap.SeqSetNum(1, 3), &imap.FetchOptions{
		UID: true, Flags: true, RFC822Size: true, InternalDate: true, Envelope: true,
		BodyStructure: &imap.FetchItemBodyStructure{},
		BodySection:   []*imap.FetchItemBodySection{{Peek: true}},
	}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("FETCH returned %d", len(msgs))
	}
	m1, m3 := msgs[0], msgs[1]
	if got := flagStrings(m1.Flags); !reflect.DeepEqual(got, []string{"$Important", `\Flagged`}) {
		t.Errorf("flags %q", got)
	}
	if !m1.InternalDate.Equal(date) {
		t.Errorf("INTERNALDATE %v", m1.InternalDate)
	}
	if m1.RFC822Size != int64(len(testMail("one"))) || string(m1.FindBodySection(&imap.FetchItemBodySection{})) != testMail("one") {
		t.Errorf("size %d / body %q", m1.RFC822Size, m1.FindBodySection(&imap.FetchItemBodySection{}))
	}
	if m1.Envelope == nil || m1.Envelope.Subject != "one" || m1.Envelope.MessageID != "one@example.com" {
		t.Errorf("ENVELOPE %+v", m1.Envelope)
	}
	if m3.Envelope == nil || m3.Envelope.Subject != "日本語のテスト" {
		t.Errorf("ENVELOPE of ISO-2022-JP mail: %+v", m3.Envelope)
	}
	if bs, ok := m3.BodyStructure.(*imap.BodyStructureSinglePart); !ok || bs.Type != "text" || bs.Params["charset"] != "ISO-2022-JP" {
		t.Errorf("BODYSTRUCTURE %#v", m3.BodyStructure)
	}
	// BODY[]（PEEK なし）で \Seen が付く
	if _, err := c.Fetch(imap.UIDSetNum(4), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{Specifier: imap.PartSpecifierText}}}).Collect(); err != nil {
		t.Fatal(err)
	}
	if f := fetchFlags(t, c)[4]; !reflect.DeepEqual(f, []string{`\Seen`}) {
		t.Errorf("flags after BODY[TEXT] = %q", f)
	}

	// STORE
	if _, err := c.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{"gemail_todo", imap.FlagAnswered}}, nil).Collect(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsDel, Flags: []imap.Flag{"$important"}, Silent: true}, nil).Collect(); err != nil {
		t.Fatal(err)
	}
	ff := fetchFlags(t, c)
	if !reflect.DeepEqual(ff[2], []string{`\Answered`, `\Seen`, "gemail_todo"}) || !reflect.DeepEqual(ff[1], []string{`\Flagged`}) {
		t.Errorf("flags after STORE = %v", ff)
	}

	// SEARCH（フラグ、ヘッダ、本文、日本語）
	search := func(c2 *imap.SearchCriteria) []imap.UID {
		d, err := c.UIDSearch(c2, nil).Wait()
		if err != nil {
			t.Fatal(err)
		}
		return d.AllUIDs()
	}
	if got := search(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}); !reflect.DeepEqual(got, []imap.UID{1, 3}) {
		t.Errorf("SEARCH UNSEEN = %v", got)
	}
	if got := search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "テスト"}}}); !reflect.DeepEqual(got, []imap.UID{3}) {
		t.Errorf("SEARCH SUBJECT テスト = %v", got)
	}
	if got := search(&imap.SearchCriteria{Body: []string{"こんにちは"}}); !reflect.DeepEqual(got, []imap.UID{3}) {
		t.Errorf("SEARCH BODY こんにちは = %v", got)
	}
	if got := search(&imap.SearchCriteria{Flag: []imap.Flag{"GEMAIL_TODO"}}); !reflect.DeepEqual(got, []imap.UID{2}) {
		t.Errorf("SEARCH KEYWORD = %v", got)
	}

	// COPY（COPYUID）
	cd, err := c.Copy(imap.UIDSetNum(1, 2), "仕事").Wait()
	if err != nil {
		t.Fatal(err)
	}
	if cd.UIDValidity == 0 || cd.SourceUIDs.String() != "1:2" || cd.DestUIDs.String() != "1:2" {
		t.Errorf("COPYUID = %+v", cd)
	}
	// MOVE（COPYUID と EXPUNGE）
	md, err := c.Move(imap.UIDSetNum(3), "仕事").Wait()
	if err != nil {
		t.Fatal(err)
	}
	if md.SourceUIDs.String() != "3" || md.DestUIDs.String() != "3" {
		t.Errorf("MOVE COPYUID = %+v", md)
	}
	if got := uidsOfFetch(t, c); !reflect.DeepEqual(got, []imap.UID{1, 2, 4}) {
		t.Errorf("INBOX after MOVE = %v", got)
	}

	// EXPUNGE（UID は詰めず、次の UID も戻らない）
	c.Store(imap.UIDSetNum(4), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}, Silent: true}, nil).Close()
	if _, err := c.Expunge().Collect(); err != nil {
		t.Fatal(err)
	}
	if got := uidsOfFetch(t, c); !reflect.DeepEqual(got, []imap.UID{1, 2}) {
		t.Errorf("INBOX after EXPUNGE = %v", got)
	}
	if d := appendMsg(t, c, "INBOX", testMail("five")); d.UID != 5 {
		t.Errorf("UID after EXPUNGE = %d, want 5", d.UID)
	}

	// 移動先のフラグとキーワード（キーワードの文字は付け替えられる）
	sel, err = c.Select("仕事", nil).Wait()
	if err != nil {
		t.Fatal(err)
	}
	ff = fetchFlags(t, c)
	if !reflect.DeepEqual(ff[2], []string{`\Answered`, `\Seen`, "gemail_todo"}) || !reflect.DeepEqual(ff[3], []string(nil)) {
		t.Errorf("仕事 flags = %v", ff)
	}
	wid, _ := (&maildir.Store{Root: ts.root}).GUID("仕事")
	if sel.MailboxID != wid || sel.MailboxID == guid {
		t.Errorf("仕事 MAILBOXID %q", sel.MailboxID)
	}

	// RENAME（MAILBOXID・UIDVALIDITY・購読はそのまま）
	if err := c.Unselect().Wait(); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename("仕事", "業務", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status("業務.2026", &imap.StatusOptions{MailboxID: true}).Wait(); err != nil {
		t.Fatal(err)
	}
	st2, err := c.Status("業務", &imap.StatusOptions{MailboxID: true, NumMessages: true}).Wait()
	if err != nil || st2.MailboxID != wid || *st2.NumMessages != 3 {
		t.Errorf("STATUS after RENAME = %+v %v", st2, err)
	}
	lsub, _ = c.List("", "*", &imap.ListOptions{SelectSubscribed: true}).Collect()
	names = nil
	for _, l := range lsub {
		names = append(names, l.Mailbox)
	}
	if want := []string{"Archive", "業務"}; !reflect.DeepEqual(names, want) {
		t.Errorf("LSUB after RENAME = %q", names)
	}

	// EXAMINE は書けない
	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen}}, nil).Collect(); err == nil {
		t.Error("STORE in EXAMINE succeeded")
	}

	// DELETE
	if err := c.Delete("Archive").Wait(); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("INBOX").Wait(); err == nil {
		t.Error("DELETE INBOX succeeded")
	}
	if err := c.Logout().Wait(); err != nil {
		t.Fatal(err)
	}
}

func uidsOfFetch(t *testing.T, c *imapclient.Client) []imap.UID {
	t.Helper()
	msgs, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{UID: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	return uids(msgs)
}

func containsAttr(l []imap.MailboxAttr, a imap.MailboxAttr) bool {
	for _, x := range l {
		if strings.EqualFold(string(x), string(a)) {
			return true
		}
	}
	return false
}

func TestLoginFailure(t *testing.T) {
	ts := startProvider(t, "", time.Hour)
	c, err := imapclient.DialInsecure(ts.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login(testUser, "wrong").Wait(); err == nil {
		t.Error("login with a wrong password succeeded")
	}
	if err := c.Login("nobody", testPass).Wait(); err == nil {
		t.Error("login of an unknown user succeeded")
	}
}

// events は片方の接続が受け取った未要求の応答を記録する。
type events struct {
	mu     sync.Mutex
	exists []uint32
	expung []uint32
	flags  map[uint32][]string // 通し番号 → フラグ
	ch     chan struct{}
}

func newEvents() *events { return &events{flags: map[uint32][]string{}, ch: make(chan struct{}, 100)} }

func (e *events) handler() *imapclient.UnilateralDataHandler {
	return &imapclient.UnilateralDataHandler{
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d.NumMessages != nil {
				e.mu.Lock()
				e.exists = append(e.exists, *d.NumMessages)
				e.mu.Unlock()
				e.ch <- struct{}{}
			}
		},
		Expunge: func(seq uint32) {
			e.mu.Lock()
			e.expung = append(e.expung, seq)
			e.mu.Unlock()
			e.ch <- struct{}{}
		},
		Fetch: func(m *imapclient.FetchMessageData) {
			buf, _ := m.Collect()
			if buf == nil {
				return
			}
			e.mu.Lock()
			e.flags[buf.SeqNum] = flagStrings(buf.Flags)
			e.mu.Unlock()
			e.ch <- struct{}{}
		},
	}
}

// wait は cond が真になるまで（最大 5 秒）待つ。
func (e *events) wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		e.mu.Lock()
		ok := cond()
		e.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-e.ch:
		case <-deadline:
			t.Fatalf("timed out waiting for %s (exists %v expunge %v flags %v)", what, e.exists, e.expung, e.flags)
		}
	}
}

func TestTwoClientsNotified(t *testing.T) {
	ts := startProvider(t, "", time.Hour)
	c1 := dial(t, ts.addr, nil)
	appendMsg(t, c1, "INBOX", testMail("a"))
	appendMsg(t, c1, "INBOX", testMail("b"))
	if _, err := c1.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}

	ev := newEvents()
	c2 := dial(t, ts.addr, ev.handler())
	if _, err := c2.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	idle, err := c2.Idle()
	if err != nil {
		t.Fatal(err)
	}

	// c1 が APPEND → c2 に EXISTS（IDLE 中）
	d := appendMsg(t, c1, "INBOX", testMail("c"))
	if d.UID != 3 {
		t.Fatalf("UID %d", d.UID)
	}
	ev.wait(t, "EXISTS 3", func() bool { return len(ev.exists) > 0 && ev.exists[len(ev.exists)-1] == 3 })

	// c1 が STORE → c2 に FETCH FLAGS
	if _, err := c1.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagSeen, "gemail_todo"}}, nil).Collect(); err != nil {
		t.Fatal(err)
	}
	ev.wait(t, "FETCH FLAGS of 1", func() bool { return reflect.DeepEqual(ev.flags[1], []string{`\Seen`, "gemail_todo"}) })

	// c1 が EXPUNGE → c2 に EXPUNGE 2
	c1.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}, Silent: true}, nil).Close()
	if _, err := c1.Expunge().Collect(); err != nil {
		t.Fatal(err)
	}
	ev.wait(t, "EXPUNGE 2", func() bool { return len(ev.expung) == 1 && ev.expung[0] == 2 })

	// c1 が MOVE → c2 に EXPUNGE（残りは UID 1, 3 → MOVE で 1 を出す）
	if err := c1.Create("Archive", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := c1.Move(imap.UIDSetNum(1), "Archive").Wait(); err != nil {
		t.Fatal(err)
	}
	ev.wait(t, "EXPUNGE 1", func() bool { return len(ev.expung) == 2 && ev.expung[1] == 1 })

	if err := idle.Close(); err != nil {
		t.Fatal(err)
	}
	if err := idle.Wait(); err != nil {
		t.Fatal(err)
	}
	// 両方から見て UID は同じ（3 だけ残る）
	if a, b := uidsOfFetch(t, c1), uidsOfFetch(t, c2); !reflect.DeepEqual(a, []imap.UID{3}) || !reflect.DeepEqual(b, a) {
		t.Errorf("c1 %v c2 %v", a, b)
	}
	// NOOP でも届く（IDLE なし）：c1 が APPEND → c2 の NOOP で EXISTS
	appendMsg(t, c1, "INBOX", testMail("d"))
	if err := c2.Noop().Wait(); err != nil {
		t.Fatal(err)
	}
	ev.wait(t, "EXISTS 2 after NOOP", func() bool { return ev.exists[len(ev.exists)-1] == 2 })
}

// 外部配送（POP3 などが new/ に直接書く）を定期 Sync で見つけて IDLE 中の接続に知らせる。
func TestExternalDelivery(t *testing.T) {
	ts := startProvider(t, "", 100*time.Millisecond)
	ev := newEvents()
	c := dial(t, ts.addr, ev.handler())
	appendMsg(t, c, "INBOX", testMail("a"))
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	idle, err := c.Idle()
	if err != nil {
		t.Fatal(err)
	}
	// Provider を通さずに new/ に置く（go-maildir の外部配送と同じ形）
	name := "1797500000.M1P1.external"
	if err := os.WriteFile(filepath.Join(ts.root, "tmp", name), []byte(testMail("external")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(ts.root, "tmp", name), filepath.Join(ts.root, "new", name)); err != nil {
		t.Fatal(err)
	}
	ev.wait(t, "EXISTS 2 from external delivery", func() bool { return len(ev.exists) > 0 && ev.exists[len(ev.exists)-1] == 2 })
	idle.Close()
	idle.Wait()
	msgs, err := c.Fetch(imap.SeqSetNum(2), &imap.FetchOptions{UID: true, Envelope: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].UID != 2 || msgs[0].Envelope.Subject != "external" {
		t.Errorf("external message: %+v", msgs)
	}
}

func TestConfig(t *testing.T) {
	base := func() *Config {
		return &Config{Users: []User{{Name: "a", PasswordHash: testHash, Maildir: "/tmp/x"}}}
	}
	c := base()
	if err := c.Normalize(); err != nil || c.Listen != DefaultListen || c.SyncInterval.Duration != DefaultSyncInterval {
		t.Errorf("defaults: %v %+v", err, c)
	}
	c = base()
	c.Listen = "0.0.0.0:1143"
	if err := c.Normalize(); err == nil {
		t.Error("plaintext on a non-loopback address was accepted")
	}
	c = base()
	c.Listen = "0.0.0.0:1143"
	c.TLS = &TLSConfig{Cert: "c.pem", Key: "k.pem"}
	if err := c.Normalize(); err != nil {
		t.Errorf("TLS on a non-loopback address: %v", err)
	}
	c = base()
	c.Users[0].PasswordHash = "plain"
	if err := c.Normalize(); err == nil {
		t.Error("a non-bcrypt password_hash was accepted")
	}
	for _, a := range []string{"127.0.0.1:1", "[::1]:1", "localhost:1"} {
		if !IsLoopback(a) {
			t.Errorf("IsLoopback(%s) = false", a)
		}
	}

	// TOML
	path := filepath.Join(t.TempDir(), "p.toml")
	os.WriteFile(path, []byte(`listen = "127.0.0.1:2143"
sync_interval = "3s"
[[users]]
name = "me"
password_hash = "`+testHash+`"
maildir = "~/Maildir"
`), 0600)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if cfg.Listen != "127.0.0.1:2143" || cfg.SyncInterval.Duration != 3*time.Second || cfg.Users[0].Maildir != filepath.Join(home, "Maildir") {
		t.Errorf("LoadConfig = %+v", cfg)
	}
	os.WriteFile(path, []byte("listn = \"x\"\n"), 0600)
	if _, err := LoadConfig(path); err == nil {
		t.Error("unknown key was accepted")
	}
}

// 範囲指定の FETCH（BODY[]<o.n>）ではファイルの先頭だけを読む。結果は全体を読んで切ったものと同じ。
func TestReadCRLFPrefix(t *testing.T) {
	dir := t.TempDir()
	cases := []string{"", "abc", "a\nb\r\nc\n", "\n\n\r\n", strings.Repeat("0123456789\n", 20000) + "末尾\r\n"}
	for i, c := range cases {
		path := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(path, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
		all, _ := readCRLF(path)
		for _, n := range []int64{0, 1, 2, 3, 5, 65535, 65536, 65537, 100000, int64(len(all)), int64(len(all)) + 5} {
			got, err := readCRLFPrefix(path, n)
			want := all[:min(n, int64(len(all)))]
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("case %d n %d: got %d bytes, want %d", i, n, len(got), len(want))
			}
		}
	}
	o := &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{Peek: true, Partial: &imap.SectionPartial{Offset: 5, Size: 10}}}}
	if n, ok := prefixOnly(o); !ok || n != 15 {
		t.Errorf("prefixOnly %d %v", n, ok)
	}
	o.BodySection[0].Part = []int{1}
	if _, ok := prefixOnly(o); ok {
		t.Errorf("prefixOnly with part")
	}
}
