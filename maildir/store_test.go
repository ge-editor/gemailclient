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

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "Maildir"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func names(ms []Mailbox) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestDirName(t *testing.T) {
	for name, dir := range map[string]string{
		"INBOX": "", "inbox": "", "Archive": ".Archive", "Archive.2026": ".Archive.2026",
		"仕事": ".&TtVOiw-", "仕介.これは": ".&TtVOyw-.&MFMwjDBv-", "A&B": ".A&-B",
	} {
		got, err := DirName(name)
		if err != nil || got != dir {
			t.Errorf("DirName(%q) = %q, %v; want %q", name, got, err, dir)
		}
		if dir != "" {
			back, err := NameOfDir(dir)
			if err != nil || back != name {
				t.Errorf("NameOfDir(%q) = %q, %v", dir, back, err)
			}
		}
	}
	for _, bad := range []string{"", ".x", "x.", "a..b", "a/b", "a\tb"} {
		if _, err := DirName(bad); !errors.Is(err, ErrInvalidName) {
			t.Errorf("DirName(%q) err = %v", bad, err)
		}
	}
}

func TestCreateListRenameDelete(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"Archive", "Archive.2026", "仕事", "Trash"} {
		if _, err := s.Create(n); err != nil {
			t.Fatalf("Create %q: %v", n, err)
		}
	}
	if _, err := s.Create("Archive"); !errors.Is(err, ErrExists) {
		t.Errorf("Create twice: %v", err)
	}
	if _, err := s.Create("inbox"); !errors.Is(err, ErrExists) {
		t.Errorf("Create INBOX: %v", err)
	}
	// Maildir++ の形: ".仕事" は修正 UTF-7、maildirfolder、cur/new/tmp、uidlist
	dir := filepath.Join(s.Root, ".&TtVOiw-")
	for _, f := range []string{"maildirfolder", "cur", "new", "tmp", UIDListName} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(s.Root, "maildirfolder")); err == nil {
		t.Error("INBOX should not have maildirfolder")
	}
	ms, err := s.Mailboxes()
	if err != nil {
		t.Fatal(err)
	}
	if got := names(ms); !reflect.DeepEqual(got, []string{"INBOX", "Archive", "Archive.2026", "Trash", "仕事"}) {
		t.Errorf("Mailboxes = %q", got)
	}
	if ok, _ := s.HasChildren("Archive"); !ok {
		t.Error("Archive should have children")
	}

	guid, err := s.GUID("Archive")
	if err != nil || len(guid) != 32 {
		t.Fatalf("GUID = %q %v", guid, err)
	}
	guidChild, _ := s.GUID("Archive.2026")
	uv, _ := s.UIDValidity("Archive")

	// 改名: 子も一緒に動き、GUID と UIDVALIDITY は変わらない（不変な MailboxID の元）
	if err := s.Rename("Archive", "保管"); err != nil {
		t.Fatal(err)
	}
	ms, _ = s.Mailboxes()
	if got := names(ms); !reflect.DeepEqual(got, []string{"INBOX", "Trash", "仕事", "保管", "保管.2026"}) {
		t.Errorf("after rename = %q", got)
	}
	if g, _ := s.GUID("保管"); g != guid {
		t.Errorf("GUID changed by rename: %q -> %q", guid, g)
	}
	if g, _ := s.GUID("保管.2026"); g != guidChild {
		t.Error("child GUID changed by rename")
	}
	if v, _ := s.UIDValidity("保管"); v != uv {
		t.Error("UIDVALIDITY changed by rename")
	}
	if err := s.Rename("保管", "保管.x"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("rename under itself: %v", err)
	}
	if err := s.Rename("仕事", "Trash"); !errors.Is(err, ErrExists) {
		t.Errorf("rename onto existing: %v", err)
	}
	if err := s.Rename("INBOX", "x"); err == nil {
		t.Error("renaming INBOX should fail")
	}

	// 削除: 子は残る
	if err := s.Delete("保管"); err != nil {
		t.Fatal(err)
	}
	ms, _ = s.Mailboxes()
	if got := names(ms); !reflect.DeepEqual(got, []string{"INBOX", "Trash", "仕事", "保管.2026"}) {
		t.Errorf("after delete = %q", got)
	}
	if err := s.Delete("INBOX"); err == nil {
		t.Error("deleting INBOX should fail")
	}
	if err := s.Delete("none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if ents, _ := filepath.Glob(filepath.Join(s.Root, trashedPrefix+"*")); len(ents) != 0 {
		t.Errorf("leftover %v", ents)
	}
}

func TestMailboxesSkipsBadDirs(t *testing.T) {
	s := newStore(t)
	os.Mkdir(filepath.Join(s.Root, ".nocur"), 0700)                // cur/ が無い
	gomaildir.Dir(filepath.Join(s.Root, ".&bad")).Init()           // 修正 UTF-7 として不正
	gomaildir.Dir(filepath.Join(s.Root, trashedPrefix+"1")).Init() // 削除中
	ms, err := s.Mailboxes()
	if err != nil {
		t.Fatal(err)
	}
	if got := names(ms); !reflect.DeepEqual(got, []string{"INBOX"}) {
		t.Errorf("Mailboxes = %q", got)
	}
}

func TestNextUIDValidity(t *testing.T) {
	s := newStore(t)
	// Dovecot が作った状態（testdata の dovecot-uidvalidity と同じ値）から続ける
	os.WriteFile(filepath.Join(s.Root, uidValidityName), readTestdata(t, "dovecot-uidvalidity"), 0600)
	os.WriteFile(filepath.Join(s.Root, uidValidityName+".6b23c328"), nil, 0600)
	a, err := s.NextUIDValidity()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.NextUIDValidity()
	if a <= 0x6b23c328 || b <= a {
		t.Errorf("not increasing: %x %x", a, b)
	}
	if now := uint32(time.Now().Unix()); a < now-5 {
		t.Errorf("%d should be about now %d", a, now)
	}
	ents, _ := filepath.Glob(filepath.Join(s.Root, uidValidityName+".*"))
	if len(ents) != 1 || !strings.HasSuffix(ents[0], "."+hex8(b)) {
		t.Errorf("uidvalidity files %v", ents)
	}
	content, _ := os.ReadFile(filepath.Join(s.Root, uidValidityName))
	if string(content) != hex8(b) {
		t.Errorf("content %q", content)
	}
	// 作るメールボックスごとに別の UIDVALIDITY
	m1, _ := s.Create("a")
	m2, _ := s.Create("b")
	l1, _ := ReadUIDList(m1.Dir)
	l2, _ := ReadUIDList(m2.Dir)
	if l1.UIDValidity == l2.UIDValidity || l1.GUID == l2.GUID {
		t.Errorf("same UIDVALIDITY/GUID: %+v %+v", l1, l2)
	}
}

func hex8(v uint32) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		b[i] = digits[v&0xf]
		v >>= 4
	}
	return string(b)
}

func TestSubscriptionsFile(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"Archive", "仕事.2026", "Archive"} {
		if err := SetSubscribed(s.Root, n, true); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(s.Root, SubscriptionsName))
	if string(b) != "V\t2\n\nArchive\n&TtVOiw-\t2026\n" {
		t.Errorf("subscriptions = %q", b)
	}
	SetSubscribed(s.Root, "Archive", false)
	got, _ := ReadSubscriptions(s.Root)
	if !reflect.DeepEqual(got, []string{"仕事.2026"}) {
		t.Errorf("after unsubscribe %q", got)
	}
}

// 別の親の下・最上位へ、子ごと移せる。途中で失敗したら元のまま。
func TestRenameMoves(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 120)
	for _, n := range []string{"A", "A.B", "A.B.C", "A.B." + long, "D", long, long + "." + long[:60]} {
		if _, err := s.Create(n); err != nil {
			t.Fatal(err)
		}
	}
	list := func() []string {
		t.Helper()
		ms, err := s.Mailboxes()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range ms {
			out = append(out, m.Name)
		}
		return out
	}
	guid, _ := s.GUID("A.B.C")
	if err := s.Rename("A.B", "D.B"); err != nil {
		t.Fatal(err)
	}
	if err := s.Rename("D.B", "B"); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GUID("B.C"); g != guid {
		t.Errorf("GUID changed: %q -> %q", guid, g)
	}
	// 子の名前が長すぎて入らない：何も動かさない
	before := list()
	if err := s.Rename("B", long+"."+long[:60]+".B"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("too long: %v", err)
	}
	if got := list(); !reflect.DeepEqual(got, before) {
		t.Errorf("after a failed move = %q, want %q", got, before)
	}
}

func TestRenameSubscriptions(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"A", "A.B", "仕事.2026"} {
		if err := SetSubscribed(root, n, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := RenameSubscriptions(root, func(n string) (string, bool) { return "X." + n, strings.HasPrefix(n, "A") }); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSubscriptions(root)
	if want := []string{"X.A", "X.A.B", "仕事.2026"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("subscriptions %q %v, want %q", got, err, want)
	}
}
