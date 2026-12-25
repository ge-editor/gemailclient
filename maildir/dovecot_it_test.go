package maildir

// Dovecot との結合テスト。GEMAIL_DOVECOT_IT=1 のときだけ動く。
//
//	GEMAIL_DOVECOT_IT=1 go test -run TestDovecotIntegration -v ./maildir
//
// internal/dovecottest で一時ディレクトリにユーザー権限の Dovecot（127.0.0.1:10143）を作り、
//  1. Dovecot を止めた状態でこのパッケージで書き、
//  2. Dovecot を起動して IMAP で同じに見えるか確かめ、
//  3. IMAP で変更してから Dovecot を止め、このパッケージで読めるか確かめる。
// 終了時（失敗時も）に Dovecot を止める。システムの dovecot や /etc/dovecot には触れない。

import (
	"bufio"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/internal/dovecottest"
)

const itAddr = dovecottest.Addr

// ---- 最小限の IMAP クライアント（テスト用） ----

type imapConn struct {
	t   *testing.T
	c   net.Conn
	r   *bufio.Reader
	tag int
}

func dialIMAP(t *testing.T) *imapConn {
	t.Helper()
	c, err := net.Dial("tcp", itAddr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(30 * time.Second))
	ic := &imapConn{t: t, c: c, r: bufio.NewReader(c)}
	ic.line() // greeting
	ic.cmd("LOGIN testuser testpass")
	t.Cleanup(func() { c.Close() })
	return ic
}

func (ic *imapConn) line() string {
	s, err := ic.r.ReadString('\n')
	if err != nil {
		ic.t.Fatalf("imap read: %v", err)
	}
	return strings.TrimRight(s, "\r\n")
}

// cmd はコマンドを送り、タグ付き応答が OK でなければ失敗させる。未タグ応答を返す。
func (ic *imapConn) cmd(format string, a ...any) []string {
	ic.t.Helper()
	ic.tag++
	tag := fmt.Sprintf("t%03d", ic.tag)
	line := fmt.Sprintf(format, a...)
	fmt.Fprintf(ic.c, "%s %s\r\n", tag, line)
	var out []string
	for {
		s := ic.line()
		if strings.HasPrefix(s, tag+" ") {
			if !strings.HasPrefix(s, tag+" OK") {
				ic.t.Fatalf("IMAP %s: %s", line, s)
			}
			return out
		}
		out = append(out, s)
	}
}

var (
	reFetch = regexp.MustCompile(`^\* \d+ FETCH \(.*UID (\d+)`)
	reFlags = regexp.MustCompile(`FLAGS \(([^)]*)\)`)
	reSize  = regexp.MustCompile(`RFC822\.SIZE (\d+)`)
)

type fetched struct {
	flags []string // 並べ替え済み。\Recent は除く
	size  int64
}

func (ic *imapConn) fetchAll(mailbox string) map[uint32]fetched {
	ic.t.Helper()
	ic.cmd("SELECT %s", mailbox)
	out := map[uint32]fetched{}
	for _, s := range ic.cmd("UID FETCH 1:* (UID FLAGS RFC822.SIZE)") {
		m := reFetch.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		uid, _ := strconv.ParseUint(m[1], 10, 32)
		var f fetched
		if fm := reFlags.FindStringSubmatch(s); fm != nil {
			for _, x := range strings.Fields(fm[1]) {
				if x != `\Recent` {
					f.flags = append(f.flags, x)
				}
			}
			sort.Strings(f.flags)
		}
		if sm := reSize.FindStringSubmatch(s); sm != nil {
			f.size, _ = strconv.ParseInt(sm[1], 10, 64)
		}
		out[uint32(uid)] = f
	}
	return out
}

func (ic *imapConn) status(mailbox string) (uidNext, uidValidity, messages uint32) {
	ic.t.Helper()
	for _, s := range ic.cmd("STATUS %s (UIDNEXT UIDVALIDITY MESSAGES)", mailbox) {
		get := func(k string) uint32 {
			m := regexp.MustCompile(k + ` (\d+)`).FindStringSubmatch(s)
			if m == nil {
				return 0
			}
			v, _ := strconv.ParseUint(m[1], 10, 32)
			return uint32(v)
		}
		return get("UIDNEXT"), get("UIDVALIDITY"), get("MESSAGES")
	}
	ic.t.Fatalf("no STATUS for %s", mailbox)
	return
}

func (ic *imapConn) list(cmd string) []string {
	var out []string
	for _, s := range ic.cmd(`%s "" "*"`, cmd) {
		f := strings.Fields(s)
		out = append(out, f[len(f)-1])
	}
	sort.Strings(out)
	return out
}

// imapFlags はこのパッケージから見たフラグを IMAP の表記にする（比較用）。
func imapFlags(t *testing.T, m Mailbox, x Message) []string {
	flags, kws, err := m.Flags(x)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := 0; i < len(flags); i++ {
		if n, ok := SystemFlagName(flags[i]); ok {
			out = append(out, n)
		}
	}
	out = append(out, kws...)
	sort.Strings(out)
	return out
}

func mail(subject string) *strings.Reader {
	return strings.NewReader("From: it@example.com\nTo: testuser@example.com\nSubject: " + subject +
		"\nMessage-ID: <" + subject + "@it.example>\n\nbody of " + subject + "\n")
}

func TestDovecotIntegration(t *testing.T) {
	env := dovecottest.Setup(t)
	s, err := Open(env.Maildir)
	if err != nil {
		t.Fatal(err)
	}

	// ---- 1. Dovecot 停止中にこのパッケージで書く ----
	in, _ := s.Mailbox("INBOX")
	m1, err := in.Deliver(mail("one"), "")
	if err != nil {
		t.Fatal(err)
	}
	m2, _ := in.Deliver(mail("two"), "S")
	jp := strings.NewReader("From: =?ISO-2022-JP?B?GyRCOzNFREJATzobKEI=?= <yamada@example.jp>\nTo: testuser@example.com\n" +
		"Subject: =?ISO-2022-JP?B?GyRCRnxLXDhsN29MPiROJUYlOSVIGyhC?=\nContent-Type: text/plain; charset=ISO-2022-JP\n\n" +
		"\x1b$B$3$s$K$A$O\x1b(B\n")
	m3, _ := in.Deliver(jp, "")
	m4, _ := in.Deliver(mail("four"), "")
	if m1.UID != 1 || m2.UID != 2 || m3.UID != 3 || m4.UID != 4 {
		t.Fatalf("UIDs %d %d %d %d", m1.UID, m2.UID, m3.UID, m4.UID)
	}
	if _, err := in.SetFlags(m1.Name.Base, "FR", []string{"$Important", "gemail_todo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.SetFlags(m3.Name.Base, "S", []string{"gemail_todo"}); err != nil {
		t.Fatal(err)
	}
	archive, err := s.Create("Archive")
	if err != nil {
		t.Fatal(err)
	}
	work, _ := s.Create("仕事")
	if _, err := s.Create("仕事.2026"); err != nil {
		t.Fatal(err)
	}
	SetSubscribed(s.Root, "Archive", true)
	SetSubscribed(s.Root, "仕事", true)
	if uid, err := in.MoveTo(m3.Name.Base, work); err != nil || uid != 1 {
		t.Fatalf("MoveTo 仕事 = %d %v", uid, err)
	}
	if uid, err := in.CopyTo(m2.Name.Base, archive); err != nil || uid != 1 {
		t.Fatalf("CopyTo Archive = %d %v", uid, err)
	}
	in.SetFlags(m4.Name.Base, "T", nil)
	if _, err := in.ExpungeDeleted(); err != nil {
		t.Fatal(err)
	}
	m5, _ := in.Deliver(mail("five"), "")
	if m5.UID != 5 {
		t.Fatalf("UID after expunge = %d, want 5 (UID 4 must not be reused)", m5.UID)
	}

	inMsgs, _ := in.Sync()
	want := map[uint32][]string{}
	wantSize := map[uint32]int64{}
	for _, x := range inMsgs {
		want[x.UID] = imapFlags(t, in, x)
		wantSize[x.UID], _ = x.Name.VirtualSize()
	}
	inList := uidlist(t, in)
	workList := uidlist(t, work)
	t.Logf("written by maildir: INBOX %v (V%d next %d)", want, inList.UIDValidity, inList.NextUID())

	// ---- 2. Dovecot から見る ----
	env.Start(t)
	ic := dialIMAP(t)
	if got := ic.list("LIST"); !reflect.DeepEqual(got, []string{"&TtVOiw-", "&TtVOiw-.2026", "Archive", "INBOX"}) {
		t.Errorf("LIST = %q", got)
	}
	if got := ic.list("LSUB"); !reflect.DeepEqual(got, []string{"&TtVOiw-", "Archive"}) {
		t.Errorf("LSUB = %q", got)
	}
	next, uv, n := ic.status("INBOX")
	if next != inList.NextUID() || uv != inList.UIDValidity || n != 3 {
		t.Errorf("STATUS INBOX: UIDNEXT %d UIDVALIDITY %d MESSAGES %d; want %d %d 3", next, uv, n, inList.NextUID(), inList.UIDValidity)
	}
	got := ic.fetchAll("INBOX")
	if len(got) != len(want) {
		t.Errorf("INBOX via IMAP has %d messages, want %d", len(got), len(want))
	}
	for uid, w := range want {
		g, ok := got[uid]
		if !ok {
			t.Errorf("UID %d missing via IMAP", uid)
			continue
		}
		if !reflect.DeepEqual(g.flags, w) && !(len(g.flags) == 0 && len(w) == 0) {
			t.Errorf("UID %d flags via IMAP %q, want %q", uid, g.flags, w)
		}
		if g.size != wantSize[uid] {
			t.Errorf("UID %d RFC822.SIZE %d, want W=%d", uid, g.size, wantSize[uid])
		}
	}
	next, uv, _ = ic.status("&TtVOiw-")
	if uv != workList.UIDValidity || next != 2 {
		t.Errorf("STATUS 仕事: UIDNEXT %d UIDVALIDITY %d", next, uv)
	}
	if g := ic.fetchAll("&TtVOiw-"); !reflect.DeepEqual(g[1].flags, []string{`\Seen`, "gemail_todo"}) {
		t.Errorf("仕事 UID 1 flags %q", g[1].flags)
	}
	if g := ic.fetchAll("Archive"); !reflect.DeepEqual(g[1].flags, []string{`\Seen`}) {
		t.Errorf("Archive UID 1 flags %q", g[1].flags)
	}

	// ---- 3. IMAP で変更して、Dovecot を止めてからこのパッケージで読む ----
	ic.cmd("SELECT INBOX")
	ic.cmd("UID STORE 2 +FLAGS (gemail_new \\Flagged)")
	ic.cmd("UID MOVE 1 Archive")
	ic.cmd("UID STORE 5 +FLAGS (\\Deleted)")
	ic.cmd("UID EXPUNGE 5")
	ic.cmd("CREATE &TtVOiw-.&MFMwjDBv-") // 「仕事.これは」
	ic.cmd("LOGOUT")
	env.Stop(t)

	inMsgs, err = in.Sync()
	if err != nil {
		t.Fatal(err)
	}
	if got := uidsOf(inMsgs); !reflect.DeepEqual(got, []uint32{2}) {
		t.Errorf("INBOX after IMAP changes: %v", got)
	}
	if f := imapFlags(t, in, inMsgs[0]); !reflect.DeepEqual(f, []string{`\Flagged`, `\Seen`, "gemail_new"}) {
		t.Errorf("INBOX UID 2 flags %q", f)
	}
	arMsgs, _ := archive.Sync()
	if got := uidsOf(arMsgs); !reflect.DeepEqual(got, []uint32{1, 2}) {
		t.Fatalf("Archive after MOVE: %v", got)
	}
	if f := imapFlags(t, archive, arMsgs[1]); !reflect.DeepEqual(f, []string{"$Important", `\Answered`, `\Flagged`, "gemail_todo"}) {
		t.Errorf("Archive UID 2 (moved by Dovecot) flags %q", f)
	}
	if l := uidlist(t, in); l.NextUID() != 6 {
		t.Errorf("INBOX next UID %d, want 6", l.NextUID())
	}
	ms, _ := s.Mailboxes()
	if got := names(ms); !reflect.DeepEqual(got, []string{"INBOX", "Archive", "仕事", "仕事.2026", "仕事.これは"}) {
		t.Errorf("Mailboxes after IMAP CREATE = %q", got)
	}
	env.CheckLog(t)
}
