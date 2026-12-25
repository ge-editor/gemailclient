package maildir

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	gomaildir "github.com/emersion/go-maildir"
)

const testMail = "From: a@example.com\nTo: b@example.com\nSubject: test\n\nhello\n"

func inbox(t *testing.T, s *Store) Mailbox {
	t.Helper()
	m, err := s.Mailbox("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func uidlist(t *testing.T, m Mailbox) *UIDList {
	t.Helper()
	l, err := ReadUIDList(m.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestDeliver(t *testing.T) {
	s := newStore(t)
	in := inbox(t, s)
	m1, err := in.Deliver(strings.NewReader(testMail), "")
	if err != nil {
		t.Fatal(err)
	}
	if !m1.New || m1.UID != 1 || m1.Name.HasInfo {
		t.Errorf("m1 = %+v", m1)
	}
	// ,S= は実サイズ、,W= は LF を CRLF にしたサイズ
	if sz, _ := m1.Name.Size(); sz != int64(len(testMail)) {
		t.Errorf("S = %d", sz)
	}
	if w, _ := m1.Name.VirtualSize(); w != int64(len(testMail)+strings.Count(testMail, "\n")) {
		t.Errorf("W = %d", w)
	}
	crlf := "Subject: x\r\n\r\nbody\r\n"
	m2, err := in.Deliver(strings.NewReader(crlf), "S")
	if err != nil {
		t.Fatal(err)
	}
	if m2.New || m2.UID != 2 || m2.Name.Info != "S" {
		t.Errorf("m2 = %+v", m2)
	}
	if w, _ := m2.Name.VirtualSize(); w != int64(len(crlf)) {
		t.Errorf("CRLF mail W = %d", w)
	}
	if _, err := os.Stat(filepath.Join(in.Dir, "cur", m2.Name.String())); err != nil {
		t.Error(err)
	}
	l := uidlist(t, in)
	if l.NextUID() != 3 || l.UIDValidity == 0 || l.GUID == "" {
		t.Errorf("uidlist %+v", l)
	}
	nw, _ := in.NewMessages()
	if len(nw) != 1 || nw[0].Name.Base != m1.Name.Base {
		t.Errorf("NewMessages = %+v", nw)
	}
	if ents, _ := os.ReadDir(filepath.Join(in.Dir, "tmp")); len(ents) != 0 {
		t.Errorf("tmp not empty: %d", len(ents))
	}
}

func TestMoveToCurOnlyOne(t *testing.T) {
	s := newStore(t)
	in := inbox(t, s)
	a, _ := in.Deliver(strings.NewReader(testMail), "")
	b, _ := in.Deliver(strings.NewReader(testMail), "")
	x, err := in.MoveToCur(a.Name.Base)
	if err != nil {
		t.Fatal(err)
	}
	if x.New || x.Name.String() != a.Name.Base+":2," {
		t.Errorf("x = %+v", x)
	}
	nw, _ := in.NewMessages()
	if len(nw) != 1 || nw[0].Name.Base != b.Name.Base {
		t.Errorf("only b should stay in new/: %+v", nw)
	}
}

func TestSyncForeignFilesAndPrune(t *testing.T) {
	s := newStore(t)
	in := inbox(t, s)
	a, _ := in.Deliver(strings.NewReader(testMail), "")
	// go-maildir だけで（uidlist を触らずに）入れたメール
	d, err := gomaildir.NewDelivery(in.Dir)
	if err != nil {
		t.Fatal(err)
	}
	d.Write([]byte(testMail))
	d.Close()
	_, w, _ := gomaildir.Dir(in.Dir).Create([]gomaildir.Flag{gomaildir.FlagSeen})
	w.Write([]byte(testMail))
	w.Close()
	// a のファイルを外から消す
	os.Remove(a.Path)

	msgs, err := in.Sync()
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].UID != 2 || msgs[1].UID != 3 {
		t.Fatalf("msgs = %+v", msgs)
	}
	l := uidlist(t, in)
	if _, ok := l.Lookup(a.Name.Base); ok {
		t.Error("removed file should be pruned")
	}
	if l.NextUID() != 4 {
		t.Errorf("NextUID = %d", l.NextUID())
	}
	// もう一度 Sync しても UID は変わらない
	again, _ := in.Sync()
	if !reflect.DeepEqual(uidsOf(again), []uint32{2, 3}) {
		t.Errorf("second sync %v", uidsOf(again))
	}
}

func uidsOf(ms []Message) []uint32 {
	var out []uint32
	for _, m := range ms {
		out = append(out, m.UID)
	}
	return out
}

// testdata（Dovecot が書いた実物）から INBOX を再現して Sync する。
func TestSyncDovecotTestdata(t *testing.T) {
	s := newStore(t)
	for _, p := range testFilenames(t) {
		path := filepath.Join(s.Root, p)
		os.MkdirAll(filepath.Dir(path), 0700)
		gomaildir.Dir(filepath.Dir(filepath.Dir(path))).Init()
		os.WriteFile(path, nil, 0600)
	}
	os.WriteFile(filepath.Join(s.Root, UIDListName), readTestdata(t, "inbox.dovecot-uidlist"), 0600)
	os.WriteFile(filepath.Join(s.Root, KeywordsName), readTestdata(t, "inbox.dovecot-keywords"), 0600)
	os.WriteFile(filepath.Join(s.Root, ".Archive", UIDListName), readTestdata(t, "archive.dovecot-uidlist"), 0600)
	os.WriteFile(filepath.Join(s.Root, ".Archive", KeywordsName), readTestdata(t, "archive.dovecot-keywords"), 0600)
	in := inbox(t, s)
	msgs, err := in.Sync()
	if err != nil {
		t.Fatal(err)
	}
	if got := uidsOf(msgs); !reflect.DeepEqual(got, []uint32{1, 2, 5, 6, 9, 10}) {
		t.Errorf("uids = %v", got)
	}
	l := uidlist(t, in)
	if l.UIDValidity != 1797505828 || l.GUID != "9071af3724c3236bc453000064f7c8a2" || l.NextUID() != 11 {
		t.Errorf("uidlist %+v", l)
	}
	// UID 5 のキーワード c = gemail_later
	for _, m := range msgs {
		if m.UID == 5 {
			flags, kws, _ := in.Flags(m)
			if flags != "S" || !reflect.DeepEqual(kws, []string{"gemail_later"}) {
				t.Errorf("UID 5 flags %q %q", flags, kws)
			}
		}
	}
	// Archive へ移すと c は Archive の番号（追加されて b）になる
	ar, err := s.Mailbox("Archive")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := in.MoveTo("1797505954.2215410001d2af31d467a0cc64354e.host1", ar)
	if err != nil {
		t.Fatal(err)
	}
	if uid != 3 {
		t.Errorf("Archive UID = %d, want 3", uid)
	}
	x, _ := ar.Find("1797505954.2215410001d2af31d467a0cc64354e.host1")
	if x.Name.Info != "Sb" {
		t.Errorf("moved info = %q", x.Name.Info)
	}
	kw, _ := ReadKeywords(ar.Dir)
	if !reflect.DeepEqual(kw, Keywords{"$Important", "gemail_later"}) {
		t.Errorf("archive keywords %q", kw)
	}
}

func TestSetFlagsKeywordsMoveCopyExpunge(t *testing.T) {
	s := newStore(t)
	in := inbox(t, s)
	ar, _ := s.Create("Archive")
	a, _ := in.Deliver(strings.NewReader(testMail), "")
	b, _ := in.Deliver(strings.NewReader(testMail), "")
	c, _ := in.Deliver(strings.NewReader(testMail), "")

	// new/ のメールにフラグを付けると cur/ へ移る
	x, err := in.SetFlags(a.Name.Base, "SF", []string{"gemail_todo", "$Important"})
	if err != nil {
		t.Fatal(err)
	}
	if x.Name.Info != "FSab" || x.New {
		t.Errorf("info %q", x.Name.Info)
	}
	if _, err := in.SetFlags(b.Name.Base, "s", nil); err == nil {
		t.Error("lower-case flag should be rejected")
	}
	kw, _ := ReadKeywords(in.Dir)
	if !reflect.DeepEqual(kw, Keywords{"gemail_todo", "$Important"}) {
		t.Errorf("keywords %q", kw)
	}
	flags, kws, _ := in.Flags(x)
	if flags != "FS" || !reflect.DeepEqual(kws, []string{"gemail_todo", "$Important"}) {
		t.Errorf("Flags = %q %q", flags, kws)
	}
	// 既存のキーワードだけなら dovecot-keywords を書き直さない
	st1, _ := os.Stat(filepath.Join(in.Dir, KeywordsName))
	time.Sleep(10 * time.Millisecond)
	in.SetFlags(b.Name.Base, "", []string{"$Important"})
	st2, _ := os.Stat(filepath.Join(in.Dir, KeywordsName))
	if !st1.ModTime().Equal(st2.ModTime()) {
		t.Error("dovecot-keywords rewritten without a new keyword")
	}

	// 移動: $Important（INBOX の b）は Archive の a、gemail_todo は b
	in.SetFlags(a.Name.Base, "S", []string{"$Important", "gemail_todo"})
	uid, err := in.MoveTo(a.Name.Base, ar)
	if err != nil || uid != 1 {
		t.Fatalf("MoveTo = %d %v", uid, err)
	}
	moved, _ := ar.Find(a.Name.Base)
	akw, _ := ReadKeywords(ar.Dir)
	if fl, names, _ := ar.Flags(moved); fl != "S" || len(names) != 2 {
		t.Errorf("moved flags %q %q (archive kw %q)", fl, names, akw)
	}
	if _, ok := uidlist(t, in).Lookup(a.Name.Base); ok {
		t.Error("moved message still in INBOX uidlist")
	}
	if _, err := in.Find(a.Name.Base); !errors.Is(err, ErrNotFound) {
		t.Errorf("moved message still in INBOX: %v", err)
	}

	// コピー: 新しい Base（S= W= は元と同じ）、元は残る
	cuid, err := in.CopyTo(b.Name.Base, ar)
	if err != nil || cuid != 2 {
		t.Fatalf("CopyTo = %d %v", cuid, err)
	}
	copies, _ := ar.Sync()
	if len(copies) != 2 {
		t.Fatalf("archive has %d", len(copies))
	}
	cp := copies[1].Name
	if cp.Base == b.Name.Base {
		t.Error("copy should have a new base")
	}
	if s1, _ := cp.Size(); s1 != int64(len(testMail)) {
		t.Errorf("copy S = %d", s1)
	}
	if _, err := in.Find(b.Name.Base); err != nil {
		t.Error("copy removed the original")
	}

	// 削除: \Deleted を付けて ExpungeDeleted。UID は再利用しない
	in.SetFlags(c.Name.Base, "T", nil)
	gone, err := in.ExpungeDeleted()
	if err != nil || len(gone) != 1 || gone[0] != c.Name.Base {
		t.Errorf("ExpungeDeleted = %v %v", gone, err)
	}
	d, _ := in.Deliver(strings.NewReader(testMail), "")
	if d.UID != 4 {
		t.Errorf("UID after expunge = %d, want 4", d.UID)
	}
	if err := in.Expunge(d.Name.Base); err != nil {
		t.Fatal(err)
	}
	e, _ := in.Deliver(strings.NewReader(testMail), "")
	if e.UID != 5 {
		t.Errorf("UID after expunging the max = %d, want 5", e.UID)
	}
}

func TestLocking(t *testing.T) {
	s := newStore(t)
	in := inbox(t, s)
	in.Sync()
	oldTimeout := LockTimeout
	LockTimeout = 50 * time.Millisecond
	defer func() { LockTimeout = oldTimeout }()

	lk, err := LockUIDList(in.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockUIDList(in.Dir); !errors.Is(err, ErrLocked) {
		t.Errorf("second lock: %v", err)
	}
	if _, err := in.Deliver(strings.NewReader(testMail), ""); !errors.Is(err, ErrLocked) {
		t.Errorf("deliver while locked: %v", err)
	}
	lk.Release()
	if _, err := os.Stat(filepath.Join(in.Dir, UIDListName+".lock")); !os.IsNotExist(err) {
		t.Error("lock file left")
	}
	// 古いロックは放置されたものとして消す
	stale := filepath.Join(in.Dir, UIDListName+".lock")
	os.WriteFile(stale, nil, 0600)
	old := time.Now().Add(-LockStale - time.Minute)
	os.Chtimes(stale, old, old)
	lk2, err := LockUIDList(in.Dir)
	if err != nil {
		t.Fatalf("stale lock not taken over: %v", err)
	}
	lk2.Release()
}
