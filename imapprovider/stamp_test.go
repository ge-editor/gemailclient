package imapprovider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/ge-editor/gemailclient/maildir"
)

// 変化が無ければ Sync を飛ばし、変化（配送・フラグ・削除・キーワード）は必ず見つける。
func TestSyncSkippedWhenUnchanged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Maildir")
	u, err := newUser(User{Name: "me", Maildir: root})
	if err != nil {
		t.Fatal(err)
	}
	mb, err := u.mailbox("INBOX")
	if err != nil {
		t.Fatal(err)
	}
	dir := mb.md.Dir
	old := time.Now().Add(-time.Hour)
	age := func() { // 全部を古い mtime にする（前の変化から十分たった状態）
		for _, p := range []string{"cur", "new", maildir.UIDListName, maildir.KeywordsName} {
			os.Chtimes(filepath.Join(dir, p), old, old)
		}
	}
	refresh := func() (skipped bool, n int) {
		t.Helper()
		before := mb.skipped
		if err := mb.refresh(); err != nil {
			t.Fatal(err)
		}
		return mb.skipped > before, len(mb.msgs)
	}
	deliver := func(name string) {
		os.WriteFile(filepath.Join(dir, "tmp", name), []byte("Subject: x\n\nx\n"), 0o600)
		if err := os.Rename(filepath.Join(dir, "tmp", name), filepath.Join(dir, "new", name)); err != nil {
			t.Fatal(err)
		}
	}
	deliver("1.a.host")
	if s, n := refresh(); s || n != 1 {
		t.Fatalf("delivery: skipped %v n %d", s, n)
	}
	if s, _ := refresh(); s {
		t.Error("skipped right after a change (mtime is recent)")
	}
	age()
	refresh() // 古い mtime で印を取り直す
	if s, n := refresh(); !s || n != 1 {
		t.Fatalf("not skipped: %v %d", s, n)
	}
	// 配送
	deliver("2.b.host")
	if s, n := refresh(); s || n != 2 {
		t.Errorf("delivery not seen: %v %d", s, n)
	}
	// フラグ（ほかのプロセスが cur/ に移して名前を変える）
	age()
	refresh()
	os.Rename(filepath.Join(dir, "new", "2.b.host"), filepath.Join(dir, "cur", "2.b.host:2,S"))
	if s, _ := refresh(); s || !hasFlag(mb.msgs[1].flags, imap.FlagSeen) {
		t.Errorf("flag not seen: %v %v", s, mb.msgs[1].flags)
	}
	// キーワード（dovecot-keywords を書き換え）
	age()
	refresh()
	os.WriteFile(filepath.Join(dir, maildir.KeywordsName), []byte("0 $label1\n"), 0o600)
	os.Rename(filepath.Join(dir, "cur", "2.b.host:2,S"), filepath.Join(dir, "cur", "2.b.host:2,Sa"))
	if s, _ := refresh(); s || !strings.Contains(strings.Join(flagStrings(mb.msgs[1].flags), " "), "$label1") {
		t.Errorf("keyword not seen: %v %v", s, mb.msgs[1].flags)
	}
	// dovecot-keywords だけの書き換え（文字 a の意味が変わる）
	age()
	refresh()
	os.WriteFile(filepath.Join(dir, maildir.KeywordsName), []byte("0 $other\n"), 0o600)
	if s, _ := refresh(); s || !strings.Contains(strings.Join(flagStrings(mb.msgs[1].flags), " "), "$other") {
		t.Errorf("keywords file change not seen: %v %v", s, mb.msgs[1].flags)
	}
	// 粗い mtime：印を取ったのと同じ刻みのうちの変化で mtime が同じままでも、印の mtime が新しい
	// うちは信用しないので見つける
	age()
	refresh()
	now := time.Now()
	for _, p := range []string{"cur", "new"} {
		os.Chtimes(filepath.Join(dir, p), now, now)
	}
	refresh() // 新しい mtime の印
	os.Remove(filepath.Join(dir, "cur", "2.b.host:2,Sa"))
	os.Chtimes(filepath.Join(dir, "cur"), now, now) // mtime が変わらなかったことにする
	if s, n := refresh(); s || n != 1 {
		t.Errorf("removal not seen: %v %d", s, n)
	}
}
