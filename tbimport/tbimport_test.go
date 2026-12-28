package tbimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/maildir"
)

const sep = "From - Sat Aug 09 02:38:41 2025\r\n"

func own(status, keys string) string {
	return "X-Account-Key: account1\nX-UIDL: u1\nX-Mozilla-Status: " + status + "\nX-Mozilla-Status2: 00000000\nX-Mozilla-Keys: " + keys + "   \n"
}

func mail1(subject, body string) string {
	return "Received: from a by b; Mon, 28 Dec 2020 10:00:00 +0900\nDate: Sun, 27 Dec 2020 10:00:00 +0900\nSubject: " + subject + "\n\n" + body
}

// tree は files（アカウントからの相対パス → 内容）でプロファイルを作り、アカウントのディレクトリを返す。
func tree(t *testing.T, cache string, files map[string]string) string {
	t.Helper()
	prof := t.TempDir()
	acct := filepath.Join(prof, "Mail", "pop.example.com")
	files["../../folderCache.json"] = cache
	for n, s := range files {
		p := filepath.Join(acct, n)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return acct
}

func TestNameHash(t *testing.T) {
	// "?" は Thunderbird が実際に付けた値。もう 1 つは同じ式で求めた値
	for s, want := range map[string]string{"?": "bd0bf74a", "例え#〜": "ff61d1aa"} {
		if got := nameHash(s); got != want {
			t.Errorf("nameHash(%q) = %s, want %s", s, got, want)
		}
	}
}

func TestConvert(t *testing.T) {
	jis := mail1("=?ISO-2022-JP?B?GyRCRnxLXBsoQg==?=", "\x1b$BF|K\\\x1b(B\n")
	long := "見積#1"
	acct := tree(t, `{"C:\\old\\x.msf":{"folderName":"`+long+`"},"y.msf":{"folderName":"別の名前"}}`, map[string]string{
		"Inbox":     sep + own("0001", "") + jis + "\r\n" + sep + own("0009", "") + mail1("deleted", "x\n") + "\r\n" + sep + own("0000", "$label1 nonjunk") + mail1("unread", "x\n"),
		"Inbox.msf": "index", "popstate.dat": "state",
		"Inbox.sbd/仕事":                 "",
		"Inbox.sbd/仕事.sbd/example.com": sep + own("1007", "") + mail1("flags", "x\n") + "\n",
		"箱.sbd/子":                      sep + own("0001", "") + mail1("child", "x\n"),
		"見積" + nameHash(long):          "",
		"別" + nameHash("知らない名前"):       "",
	})
	dst := filepath.Join(t.TempDir(), "new")
	total, err := Convert(acct, dst, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total.Messages != 4 || total.Expunged != 1 || total.Unread != 1 || total.Flagged != 1 || total.Replied != 1 {
		t.Errorf("total %+v", total)
	}
	st, err := maildir.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	mbs, err := st.Mailboxes()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range mbs {
		got[m.Name] = true
	}
	for _, n := range []string{"INBOX", "INBOX.仕事", "INBOX.仕事.example_com", "箱", "箱.子", long, "別" + nameHash("知らない名前")} {
		if !got[n] {
			t.Errorf("mailbox %q がない: %v", n, got)
		}
		delete(got, n)
	}
	if len(got) != 0 {
		t.Errorf("余分なメールボックス: %v", got)
	}
	inbox, _ := st.Mailbox("INBOX")
	ms, err := inbox.Sync()
	if err != nil || len(ms) != 2 {
		t.Fatalf("INBOX %v %v", ms, err)
	}
	if ms[0].UID != 1 || ms[0].New || ms[1].New {
		t.Errorf("messages %+v", ms)
	}
	b, _ := os.ReadFile(ms[0].Path)
	if string(b) != jis {
		t.Errorf("原文が変わった: %q", b)
	}
	fi, _ := os.Stat(ms[0].Path)
	if !fi.ModTime().Equal(time.Date(2020, 12, 28, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("日付 %v", fi.ModTime())
	}
	flags, kws, err := inbox.Flags(ms[1])
	if err != nil || flags != "" || len(kws) != 1 || kws[0] != "$label1" {
		t.Errorf("flags %q %v %v", flags, kws, err)
	}
	x, _ := st.Mailbox("INBOX.仕事.example_com")
	if ms, _ := x.Sync(); len(ms) != 1 || ms[0].Name.Flags() != "FPRS" {
		t.Errorf("flags %+v", ms)
	}
	subs, err := maildir.ReadSubscriptions(dst)
	if err != nil || len(subs) != 7 {
		t.Errorf("subscriptions %v %v", subs, err)
	}
	// 変換先があれば何もしない
	if _, err := Convert(acct, dst, nil); err == nil {
		t.Error("既存の Maildir に書いた")
	}
}

func TestSeparators(t *testing.T) {
	var got []string
	scan := func(s string) error {
		got = nil
		return scanMbox(strings.NewReader(s), func(m *message) error { got = append(got, string(m.Raw)); return nil })
	}
	a, b := mail1("a", "x\n"), mail1("b", "y\n")
	for name, c := range map[string]struct {
		in   string
		want []string
	}{
		"空行のない区切り":         {sep + own("0001", "") + a + sep + own("0001", "") + b, []string{a, b}},
		"From だけ":          {"From \n" + a + "\nFrom \n" + b, []string{a, b}},
		"ほかのソフトの区切り":       {"From x@y Sat Aug  9 02:38:41 2025\n" + a + "\nFrom x@y Sat Aug  9 02:38:41 2025\n" + b, []string{a, b}},
		"本文の From（文）":      {sep + a + "\nFrom me to you 2025\nhello\n", []string{a + "\nFrom me to you 2025\nhello\n"}},
		"本文の From（空行なし）":   {sep + a + "From x to 2025\nKey: v\n", []string{a + "From x to 2025\nKey: v\n"}},
		"空行のない、ほかのソフトの区切り": {"From <x@y> Sat, 05 Jun 2010 19:34:09 +0900\r\n" + a + "From <x@y> Sat, 05 Jun 2010 19:34:09 +0900\r\n" + b, []string{a, b}},
		"書きかけのメール":         {sep + a + "\r\n" + sep + "X-Mozi" + sep + own("0001", "") + b, []string{a, b}},
		"末尾の改行なし":          {sep + mail1("a", "x"), []string{mail1("a", "x")}},
		"空行 2 つ":           {sep + a + "\n\n" + sep + b, []string{a + "\n", b}},
	} {
		if err := scan(c.in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	if err := scan("SQLite format 3\n"); err == nil {
		t.Error("mbox でないものを読んだ")
	}
}

func TestCollision(t *testing.T) {
	acct := tree(t, `{}`, map[string]string{"a.b": "", "a_b": ""})
	if _, err := Folders(acct); err == nil {
		t.Error("名前の重なりを見つけなかった")
	}
}

func TestRunning(t *testing.T) {
	acct := tree(t, `{}`, map[string]string{"Inbox": ""})
	lock := filepath.Join(filepath.Dir(filepath.Dir(acct)), "lock")
	if err := os.Symlink("127.0.1.1:+1", lock); err != nil { // PID 1 は Thunderbird ではない
		t.Fatal(err)
	}
	if Running(acct) {
		t.Error("古い lock で起動中と見なした")
	}
}
