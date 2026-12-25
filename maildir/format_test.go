package maildir

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testFilenames(t *testing.T) []string {
	t.Helper()
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(readTestdata(t, "filenames.txt")))
	for sc.Scan() {
		if sc.Text() != "" {
			out = append(out, sc.Text())
		}
	}
	return out
}

// ---- ファイル名 ----

func TestParseFilenameDovecot(t *testing.T) {
	f := ParseFilename("1797505828.M934211P21444.host1,S=255,W=265:2,ST")
	if f.Base != "1797505828.M934211P21444.host1,S=255,W=265" || f.Info != "ST" || !f.HasInfo {
		t.Fatalf("parse: %+v", f)
	}
	if f.Unique() != "1797505828.M934211P21444.host1" {
		t.Errorf("Unique = %q", f.Unique())
	}
	if s, ok := f.Size(); !ok || s != 255 {
		t.Errorf("Size = %d, %v", s, ok)
	}
	if w, ok := f.VirtualSize(); !ok || w != 265 {
		t.Errorf("VirtualSize = %d, %v", w, ok)
	}
	if f.Flags() != "ST" || f.KeywordLetters() != "" || !f.Has(FlagTrashed) {
		t.Errorf("flags %q keywords %q", f.Flags(), f.KeywordLetters())
	}
}

func TestParseFilenameAllTestdata(t *testing.T) {
	want := map[string]struct{ flags, kw string }{
		".Archive.2026/cur/1797505977.M914507P22326.host1,W=219:2,Sa": {"S", "a"},
		".Archive/cur/1797505829.M24095P21450.host1,S=369,W=379:2,Sa": {"S", "a"},
		".Archive/cur/1797505829.M3022P21448.host1,S=255,W=265:2,Sa":  {"S", "a"},
		"cur/1797505828.M934211P21444.host1,S=255,W=265:2,ST":         {"ST", ""},
		"cur/1797505828.M976803P21447.host1,S=255,W=265:2,DR":         {"DR", ""},
		"cur/1797505954.2215410001d2af31d467a0cc64354e.host1:2,Sc":    {"S", "c"},
		"cur/1797505954.22154100024da600196d865926783a.host1:2,S":     {"S", ""},
		"cur/1797506000.225731000141fe9c671a87c64d83e3.host1:2,":      {"", ""},
		"cur/1797506000.225731000229825d2b6dfe9e869036.host1:2,S":     {"S", ""},
	}
	names := testFilenames(t)
	if len(names) != len(want) {
		t.Fatalf("filenames.txt has %d names, want %d", len(names), len(want))
	}
	for _, p := range names {
		w, ok := want[p]
		if !ok {
			t.Errorf("unexpected %q", p)
			continue
		}
		f := ParseFilename(filepath.Base(p))
		if f.Flags() != w.flags || f.KeywordLetters() != w.kw || !f.HasInfo {
			t.Errorf("%s: flags %q kw %q", p, f.Flags(), f.KeywordLetters())
		}
		if f.String() != filepath.Base(p) {
			t.Errorf("String() = %q, want %q", f.String(), filepath.Base(p))
		}
	}
	// go-maildir で作った名前には ,S= ,W= が無い。Dovecot の COPY 先は W= だけ
	f := ParseFilename("1797505954.2215410001d2af31d467a0cc64354e.host1:2,Sc")
	if _, ok := f.Size(); ok {
		t.Error("go-maildir name should have no S=")
	}
	f = ParseFilename("1797505977.M914507P22326.host1,W=219:2,Sa")
	if _, ok := f.Size(); ok {
		t.Error("no S= expected")
	}
	if w, ok := f.VirtualSize(); !ok || w != 219 {
		t.Errorf("W = %d %v", w, ok)
	}
}

func TestParseFilenameNew(t *testing.T) {
	f := ParseFilename("1797506000.225731000141fe9c671a87c64d83e3.host1")
	if f.HasInfo || f.Info != "" || f.String() != "1797506000.225731000141fe9c671a87c64d83e3.host1" {
		t.Fatalf("%+v", f)
	}
	if g := f.WithInfo(""); g.String() != "1797506000.225731000141fe9c671a87c64d83e3.host1:2," {
		t.Errorf("WithInfo(\"\") = %q", g.String())
	}
}

func TestWithInfoOrder(t *testing.T) {
	f := ParseFilename("x,S=1,W=2:2,")
	// Dovecot と同じく ASCII 順（大文字 → 小文字）、重複なし、英字以外は捨てる
	if got := f.WithInfo("baSFS1a").Info; got != "FSab" {
		t.Errorf("Info = %q, want FSab", got)
	}
}

func TestNewBase(t *testing.T) {
	now := time.Unix(1797505828, 934211000)
	b := NewBase(now, 255, 265)
	re := regexp.MustCompile(`^1797505828\.M934211P\d+(Q\d+)?\.[^,/:]+,S=255,W=265$`)
	if !re.MatchString(b) {
		t.Errorf("NewBase = %q", b)
	}
	b2 := NewBase(now, -1, -1)
	if strings.Contains(b2, ",") || b2 == b {
		t.Errorf("NewBase without sizes = %q", b2)
	}
}

func TestSystemFlags(t *testing.T) {
	for flag, c := range map[string]byte{`\Seen`: 'S', `\answered`: 'R', `\Flagged`: 'F', `\Deleted`: 'T', `\Draft`: 'D'} {
		if got, ok := SystemFlagLetter(flag); !ok || got != c {
			t.Errorf("SystemFlagLetter(%s) = %c %v", flag, got, ok)
		}
	}
	if _, ok := SystemFlagName('P'); ok {
		t.Error("P should not map to an IMAP flag")
	}
	if n, _ := SystemFlagName('R'); n != `\Answered` {
		t.Errorf("SystemFlagName(R) = %q", n)
	}
}

// ---- dovecot-uidlist ----

func TestParseUIDListInbox(t *testing.T) {
	l, err := ParseUIDList(bytes.NewReader(readTestdata(t, "inbox.dovecot-uidlist")))
	if err != nil {
		t.Fatal(err)
	}
	if l.UIDValidity != 1797505828 || l.HeaderNext != 9 || l.GUID != "9071af3724c3236bc453000064f7c8a2" {
		t.Errorf("header: %+v", l)
	}
	var uids []uint32
	for _, r := range l.Records {
		uids = append(uids, r.UID)
	}
	if !reflect.DeepEqual(uids, []uint32{1, 2, 3, 5, 6, 8, 9, 10}) {
		t.Errorf("uids = %v", uids)
	}
	// ヘッダの N9 は古い。次は 11
	if l.MaxUID() != 10 || l.NextUID() != 11 {
		t.Errorf("MaxUID %d NextUID %d", l.MaxUID(), l.NextUID())
	}
	if uid, ok := l.Lookup("1797506000.225731000229825d2b6dfe9e869036.host1"); !ok || uid != 10 {
		t.Errorf("Lookup = %d %v", uid, ok)
	}
	if b, ok := l.Base(5); !ok || b != "1797505954.2215410001d2af31d467a0cc64354e.host1" {
		t.Errorf("Base(5) = %q", b)
	}
	if _, ok := l.Base(4); ok {
		t.Error("UID 4 should not exist")
	}
}

func TestParseUIDListExtField(t *testing.T) {
	l, err := ParseUIDList(bytes.NewReader(readTestdata(t, "archive2026.dovecot-uidlist")))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Records) != 1 {
		t.Fatalf("records %d", len(l.Records))
	}
	r := l.Records[0]
	if r.UID != 1 || r.Base != "1797505977.M914507P22326.host1,W=219" ||
		!reflect.DeepEqual(r.Ext, []string{"G1797505954.2215410001d2af31d467a0cc64354e.host1"}) {
		t.Errorf("%+v", r)
	}
	// ヘッダ N1 だが UID 1 がある → 次は 2
	if l.NextUID() != 2 {
		t.Errorf("NextUID = %d", l.NextUID())
	}
	// 拡張フィールドを保ったまま書ける。N だけが正しい値になる
	want := strings.Replace(string(readTestdata(t, "archive2026.dovecot-uidlist")), " N1 ", " N2 ", 1)
	if got := string(l.Bytes()); got != want {
		t.Errorf("Bytes:\n%s\nwant:\n%s", got, want)
	}
}

func TestUIDListRoundTrip(t *testing.T) {
	src := readTestdata(t, "archive.dovecot-uidlist") // N2 だが UID 2 の行がある
	l, err := ParseUIDList(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(string(src), " N2 ", " N3 ", 1)
	if got := string(l.Bytes()); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestUIDListNoReuse(t *testing.T) {
	l, _ := ParseUIDList(bytes.NewReader(readTestdata(t, "inbox.dovecot-uidlist")))
	// 最大 UID の行を消しても、次の UID は戻らない
	l.Remove("1797506000.225731000229825d2b6dfe9e869036.host1") // UID 10
	if l.NextUID() != 11 {
		t.Fatalf("NextUID after removing max = %d", l.NextUID())
	}
	if uid := l.Assign("new-one"); uid != 11 {
		t.Errorf("Assign = %d, want 11", uid)
	}
	if uid := l.Assign("new-one"); uid != 11 {
		t.Errorf("Assign same base twice = %d", uid)
	}
	// 書いて読み直しても N が保たれる
	l2, err := ParseUIDList(bytes.NewReader(l.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	l2.Remove("new-one")
	if l2.NextUID() != 12 {
		t.Errorf("NextUID after round trip = %d", l2.NextUID())
	}
}

func TestUIDListPrune(t *testing.T) {
	l, _ := ParseUIDList(bytes.NewReader(readTestdata(t, "inbox.dovecot-uidlist")))
	exists := map[string]bool{}
	for _, p := range testFilenames(t) {
		if strings.HasPrefix(p, "cur/") || strings.HasPrefix(p, "new/") {
			exists[ParseFilename(filepath.Base(p)).Base] = true
		}
	}
	removed := l.Prune(func(b string) bool { return exists[b] })
	// MOVE した UID 3 と EXPUNGE した UID 8 は、ファイルが無いのに行が残っていた
	if !reflect.DeepEqual(removed, []uint32{3, 8}) {
		t.Errorf("removed = %v", removed)
	}
	if len(l.Records) != 6 || l.NextUID() != 11 {
		t.Errorf("records %d next %d", len(l.Records), l.NextUID())
	}
}

func TestParseUIDListErrors(t *testing.T) {
	for _, s := range []string{
		"",
		"1 1797505828 9\n",      // バージョン 1
		"3 V1 N2\nx :a\n",       // UID が数字でない
		"3 V1 N2\n2 :a\n1 :b\n", // 昇順でない
		"3 V1 N2\n1 a\n",        // ":" が無い
		"3 Vx N2\n",             // V が数字でない
	} {
		if _, err := ParseUIDList(strings.NewReader(s)); err == nil {
			t.Errorf("ParseUIDList(%q) should fail", s)
		}
	}
}

// ---- dovecot-keywords ----

func TestKeywordsTestdata(t *testing.T) {
	in, err := ParseKeywords(bytes.NewReader(readTestdata(t, "inbox.dovecot-keywords")))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, Keywords{"gemail_todo", "$Important", "gemail_later"}) {
		t.Fatalf("inbox keywords %q", in)
	}
	if string(in.Bytes()) != string(readTestdata(t, "inbox.dovecot-keywords")) {
		t.Errorf("round trip: %q", in.Bytes())
	}
	if c, ok := in.Letter("$important"); !ok || c != 'b' {
		t.Errorf("Letter($important) = %c %v", c, ok)
	}
	if n, ok := in.Name('c'); !ok || n != "gemail_later" {
		t.Errorf("Name(c) = %q", n)
	}
	if _, ok := in.Name('d'); ok {
		t.Error("d should be undefined")
	}
	if got := in.Names("Sac"); !reflect.DeepEqual(got, []string{"gemail_todo", "gemail_later"}) {
		t.Errorf("Names = %q", got)
	}
}

func TestKeywordsRemap(t *testing.T) {
	in, _ := ParseKeywords(bytes.NewReader(readTestdata(t, "inbox.dovecot-keywords")))
	ar, _ := ParseKeywords(bytes.NewReader(readTestdata(t, "archive.dovecot-keywords")))
	// verify で観察したとおり: INBOX の b（$Important）は Archive では a
	out, changed, err := Remap("b", in, &ar)
	if err != nil || out != "a" || changed {
		t.Errorf("Remap(b) = %q %v %v", out, changed, err)
	}
	// Archive に無い gemail_later（c）は追加されて b になる
	out, changed, err = Remap("bc", in, &ar)
	if err != nil || out != "ab" || !changed {
		t.Errorf("Remap(bc) = %q %v %v", out, changed, err)
	}
	if !reflect.DeepEqual(ar, Keywords{"$Important", "gemail_later"}) {
		t.Errorf("archive keywords %q", ar)
	}
	// 移動元で未定義の文字は落とす
	if out, _, _ := Remap("z", in, &ar); out != "" {
		t.Errorf("Remap(z) = %q", out)
	}
}

func TestKeywordsLimits(t *testing.T) {
	var kw Keywords
	for i := 0; i < MaxKeywords; i++ {
		c, added, err := kw.Add("k" + string(rune('A'+i)))
		if err != nil || !added || c != byte('a'+i) {
			t.Fatalf("Add %d: %c %v %v", i, c, added, err)
		}
	}
	if _, _, err := kw.Add("one_more"); err != ErrTooManyKeywords {
		t.Errorf("27th keyword: %v", err)
	}
	for _, bad := range []string{"", `\Seen`, "a b", "a(b", "日本"} {
		if _, _, err := (&Keywords{}).Add(bad); err == nil {
			t.Errorf("Add(%q) should fail", bad)
		}
	}
	// 欠番があればそこを使う
	kw2, _ := ParseKeywords(strings.NewReader("0 a\n2 c\n30 bad\nbroken\n"))
	if c, _, _ := kw2.Add("b"); c != 'b' {
		t.Errorf("gap letter = %c", c)
	}
}

// ---- subscriptions ----

func TestSubscriptionsTestdata(t *testing.T) {
	src := readTestdata(t, "subscriptions")
	names, err := ParseSubscriptions(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Archive", "Archive.2026", "仕介", "仕介.これは"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %q", names)
	}
	if got := SubscriptionsBytes(names); !bytes.Equal(got, src) {
		t.Errorf("round trip:\n%q\nwant\n%q", got, src)
	}
}

func TestSubscriptionsV1AndDup(t *testing.T) {
	names, _ := ParseSubscriptions(strings.NewReader("Archive\nArchive.2026\n&TtVOiw-\n"))
	if !reflect.DeepEqual(names, []string{"Archive", "Archive.2026", "仕事"}) {
		t.Errorf("v1 = %q", names)
	}
	b := SubscriptionsBytes([]string{"a", "a", "", "b.c"})
	if string(b) != "V\t2\n\na\nb\tc\n" {
		t.Errorf("bytes = %q", b)
	}
}
