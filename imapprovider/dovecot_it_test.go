package imapprovider

// Provider で操作した Maildir を、Provider を止めてから Dovecot で開いて一致を確かめる。
// GEMAIL_DOVECOT_IT=1 のときだけ動く。
//
//	GEMAIL_DOVECOT_IT=1 go test -run TestDovecotCompat -v ./imapprovider

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ge-editor/gemailclient/internal/dovecottest"
)

// snapshot は IMAP で見えるメールボックスの状態。
type snapshot struct {
	Messages    uint32
	UIDNext     imap.UID
	UIDValidity uint32
	MailboxID   string // OBJECTID が無いサーバーでは空
	Msgs        map[imap.UID]msgState
}

type msgState struct {
	Flags   []string
	Size    int64
	Subject string
}

func takeSnapshot(t *testing.T, c *imapclient.Client) (map[string]snapshot, []string) {
	t.Helper()
	caps, err := c.Capability().Wait()
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.List("", "*", nil).Collect()
	if err != nil {
		t.Fatal(err)
	}
	lsub, err := c.List("", "*", &imap.ListOptions{SelectSubscribed: true}).Collect()
	if err != nil {
		t.Fatal(err)
	}
	var subs []string
	for _, l := range lsub {
		subs = append(subs, l.Mailbox)
	}
	sort.Strings(subs)
	out := map[string]snapshot{}
	for _, l := range list {
		opts := &imap.StatusOptions{NumMessages: true, UIDNext: true, UIDValidity: true, MailboxID: caps.Has(imap.CapObjectID)}
		st, err := c.Status(l.Mailbox, opts).Wait()
		if err != nil {
			t.Fatalf("STATUS %s: %v", l.Mailbox, err)
		}
		s := snapshot{Messages: *st.NumMessages, UIDNext: st.UIDNext, UIDValidity: st.UIDValidity, MailboxID: st.MailboxID, Msgs: map[imap.UID]msgState{}}
		if _, err := c.Select(l.Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
			t.Fatal(err)
		}
		if s.Messages > 0 {
			msgs, err := c.Fetch(imap.SeqSet{{Start: 1, Stop: 0}}, &imap.FetchOptions{UID: true, Flags: true, RFC822Size: true, Envelope: true}).Collect()
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range msgs {
				s.Msgs[m.UID] = msgState{Flags: flagStrings(m.Flags), Size: m.RFC822Size, Subject: m.Envelope.Subject}
			}
		}
		out[l.Mailbox] = s
	}
	return out, subs
}

func TestDovecotCompat(t *testing.T) {
	env := dovecottest.Setup(t)

	// ---- 1. Provider で操作する ----
	ts := startProvider(t, env.Maildir, time.Hour)
	c := dial(t, ts.addr, nil)
	for _, n := range []string{"Archive", "仕事", "仕事.2026", "Trash"} {
		if err := c.Create(n, nil).Wait(); err != nil {
			t.Fatal(err)
		}
	}
	c.Subscribe("仕事").Wait()
	c.Subscribe("Archive").Wait()
	appendMsg(t, c, "INBOX", testMail("one"), imap.FlagFlagged, "$Important")
	appendMsg(t, c, "INBOX", testMail("two"), imap.FlagSeen)
	appendMsg(t, c, "INBOX", jpMail)
	appendMsg(t, c, "INBOX", testMail("four"))
	appendMsg(t, c, "仕事.2026", testMail("nested"), "gemail_later")
	c.Select("INBOX", nil).Wait()
	c.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{"gemail_todo", imap.FlagAnswered}, Silent: true}, nil).Close()
	if _, err := c.Copy(imap.UIDSetNum(1, 2), "仕事").Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Move(imap.UIDSetNum(3), "仕事").Wait(); err != nil {
		t.Fatal(err)
	}
	c.Store(imap.UIDSetNum(4), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}, Silent: true}, nil).Close()
	if _, err := c.Expunge().Collect(); err != nil {
		t.Fatal(err)
	}
	appendMsg(t, c, "INBOX", testMail("five"))
	if err := c.Rename("Trash", "ごみ箱", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	c.Unselect().Wait()
	fromProvider, subsP := takeSnapshot(t, c)
	c.Logout().Wait()
	ts.close() // Provider を止める（Dovecot と同時に動かさない）

	// ---- 2. Dovecot で開いて比べる ----
	env.Start(t)
	dc, err := imapclient.DialInsecure(dovecottest.Addr, clientOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer dc.Close()
	if err := dc.Login(dovecottest.User, dovecottest.Password).Wait(); err != nil {
		t.Fatal(err)
	}
	fromDovecot, subsD := takeSnapshot(t, dc)
	if !reflect.DeepEqual(subsP, subsD) {
		t.Errorf("LSUB: provider %q, dovecot %q", subsP, subsD)
	}
	if len(fromProvider) != len(fromDovecot) {
		t.Errorf("LIST: provider %d mailboxes, dovecot %d", len(fromProvider), len(fromDovecot))
	}
	mailboxIDCompared := false
	for name, p := range fromProvider {
		d, ok := fromDovecot[name]
		if !ok {
			t.Errorf("%s: not visible in dovecot", name)
			continue
		}
		if d.MailboxID == "" {
			p.MailboxID = "" // Dovecot が OBJECTID を広告しない場合は比べない
		} else {
			mailboxIDCompared = true
		}
		if !reflect.DeepEqual(p, d) {
			t.Errorf("%s:\n provider %+v\n dovecot  %+v", name, p, d)
		}
	}
	t.Logf("compared %d mailboxes (MAILBOXID via IMAP compared: %v); INBOX %+v", len(fromProvider), mailboxIDCompared, fromDovecot["INBOX"])

	// Dovecot 2.3 は OBJECTID を広告しないので、MAILBOXID は doveadm の mailbox GUID と比べる
	guids := env.MailboxGUIDs(t)
	for name, p := range fromProvider {
		if p.MailboxID == "" || p.MailboxID != guids[name] {
			t.Errorf("%s: provider MAILBOXID %q, dovecot mailbox guid %q", name, p.MailboxID, guids[name])
		}
	}
	t.Logf("MAILBOXID == doveadm mailbox guid for %d mailboxes", len(guids))

	// ---- 3. Dovecot で変えて、止めてから Provider で開く ----
	dc.Select("INBOX", nil).Wait()
	dc.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{"dovecot_kw", imap.FlagSeen}, Silent: true}, nil).Close()
	if _, err := dc.Move(imap.UIDSetNum(5), "ごみ箱").Wait(); err != nil {
		t.Fatal(err)
	}
	dc.Unselect().Wait()
	after, _ := takeSnapshot(t, dc)
	dc.Logout().Wait()
	env.Stop(t)
	env.CheckLog(t)

	ts2 := startProvider(t, env.Maildir, time.Hour)
	c2 := dial(t, ts2.addr, nil)
	again, _ := takeSnapshot(t, c2)
	for name, d := range after {
		p := again[name]
		if d.MailboxID == "" {
			p.MailboxID = ""
		}
		if !reflect.DeepEqual(p, d) {
			t.Errorf("after dovecot changes, %s:\n dovecot  %+v\n provider %+v", name, d, p)
		}
	}
}

// SORT の結果を専用 Dovecot と比べる（同じ Maildir を Provider で並べてから止め、Dovecot で並べる）。
func TestDovecotSort(t *testing.T) {
	env := dovecottest.Setup(t)
	ts := startProvider(t, env.Maildir, time.Hour)
	c := dial(t, ts.addr, nil)
	appendSortMails(t, c)
	c.Select("INBOX", nil).Wait()
	fromProvider := runSorts(t, c)
	c.Logout().Wait()
	ts.close()

	env.Start(t)
	dc, err := imapclient.DialInsecure(dovecottest.Addr, clientOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer dc.Close()
	if err := dc.Login(dovecottest.User, dovecottest.Password).Wait(); err != nil {
		t.Fatal(err)
	}
	dc.Select("INBOX", nil).Wait()
	fromDovecot := runSorts(t, dc)
	dc.Logout().Wait()
	env.Stop(t)
	env.CheckLog(t)
	for name, d := range fromDovecot {
		if !reflect.DeepEqual(fromProvider[name], d) {
			t.Errorf("%s: provider %v, dovecot %v", name, fromProvider[name], d)
		}
	}
	t.Logf("compared %d SORT commands", len(fromDovecot))
}
