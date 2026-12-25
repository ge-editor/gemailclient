package addressbook

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sample = "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:urn:uuid:1\r\nFN:山田 太郎\r\nEMAIL;TYPE=work;PREF=1:yamada@example.jp\r\nEMAIL;TYPE=home:taro@example.net\r\nORG:例社;営業部\r\nCATEGORIES:営業部/1課,取引先\r\nNOTE:1 行目\\n2 行目\\, 続き\r\nADR;TYPE=work:;;本町 1;大阪;;;日本\r\nEND:VCARD\r\n" +
	// 3.0 の書き方と折り返し
	"BEGIN:VCARD\nVERSION:3.0\nFN:Sato\nEMAIL;TYPE=INTERNET;TYPE=PREF:sato@example.jp\nCATEGORIES:取引先\nitem1.X-ABLABEL:長い\n  ラベル\nEND:VCARD\n"

func TestParse(t *testing.T) {
	cs, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("%d contacts", len(cs))
	}
	y := cs[0]
	if y.UID != "urn:uuid:1" || y.Name != "山田 太郎" || y.Org != "例社 営業部" || y.Note != "1 行目\n2 行目, 続き" {
		t.Errorf("%+v", y)
	}
	if !reflect.DeepEqual(y.Emails, []Email{{"yamada@example.jp", "work", 1}, {"taro@example.net", "home", 0}}) {
		t.Errorf("emails %+v", y.Emails)
	}
	if !reflect.DeepEqual(y.Categories, []string{"営業部/1課", "取引先"}) || len(y.Extra) != 1 {
		t.Errorf("cats %v extra %v", y.Categories, y.Extra)
	}
	s := cs[1]
	if s.Primary() != "sato@example.jp" || s.Emails[0].Pref != 1 || s.Extra[0] != "item1.X-ABLABEL:長い ラベル" {
		t.Errorf("%+v", s)
	}
	if !y.HasTag("営業部") || !y.HasTag("営業部/1課") || y.HasTag("営業") || !s.HasTag("取引先") {
		t.Error("HasTag")
	}
	// 書いて読み直すと同じ
	again, err := Parse(strings.NewReader(string(Format(cs...))))
	if err != nil {
		t.Fatal(err)
	}
	for i := range cs {
		cs[i].file, again[i].file = "", ""
	}
	if !reflect.DeepEqual(cs, again) {
		t.Errorf("round trip:\n%+v\n%+v", cs, again)
	}
	if out := string(Format(cs[0])); !strings.Contains(out, "VERSION:4.0\r\n") || !strings.Contains(out, "NOTE:1 行目\\n2 行目\\, 続き\r\n") {
		t.Errorf("format:\n%s", out)
	}
	for _, bad := range []string{"FN:x\n", "BEGIN:VCARD\nFN:x\n", "END:VCARD\n", "BEGIN:VCARD\nnot a property\nEND:VCARD\n"} {
		if _, err := Parse(strings.NewReader(bad)); err == nil {
			t.Errorf("no error for %q", bad)
		}
	}
}

func TestFold(t *testing.T) {
	c := Contact{UID: "u", Name: strings.Repeat("長い名前", 20)}
	out := string(Format(c))
	for _, l := range strings.Split(out, "\r\n") {
		if len(l) > 75 {
			t.Errorf("line of %d bytes", len(l))
		}
	}
	got, err := Parse(strings.NewReader(out))
	if err != nil || got[0].Name != c.Name {
		t.Errorf("%v %+v", err, got)
	}
}

func testBook(t *testing.T, path string) {
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c, created, err := b.Add("山田", "yamada@example.jp", "営業部/1課")
	if err != nil || !created || c.File() == "" {
		t.Fatalf("%+v %v %v", c, created, err)
	}
	if st, err := os.Stat(c.File()); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", st, err)
	}
	if _, _, err := b.Add("佐藤", "sato@example.jp", "取引先"); err != nil {
		t.Fatal(err)
	}
	// 同じアドレス（大文字小文字は違う）：タグを足すだけ
	c, created, err = b.Add("別名", "YAMADA@example.jp", "取引先", "営業部/1課")
	if err != nil || created || c.Name != "山田" || !reflect.DeepEqual(c.Categories, []string{"営業部/1課", "取引先"}) {
		t.Errorf("%+v %v %v", c, created, err)
	}
	b2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(b2.All()); n != 2 {
		t.Errorf("%d contacts", n)
	}
	if got := names(b2.WithTag("取引先")); !reflect.DeepEqual(got, []string{"佐藤", "山田"}) {
		t.Errorf("取引先 %v", got)
	}
	if got := names(b2.WithTag("営業部")); !reflect.DeepEqual(got, []string{"山田"}) {
		t.Errorf("営業部 %v", got)
	}
	if got := b2.Tags(); !reflect.DeepEqual(got, []string{"取引先", "営業部", "営業部/1課"}) {
		t.Errorf("tags %v", got)
	}
	if got := names(b2.Search("SATO")); !reflect.DeepEqual(got, []string{"佐藤"}) {
		t.Errorf("search %v", got)
	}
	if got := names(b2.Search("#")); len(got) != 2 {
		t.Errorf("search # %v", got)
	}
	if got := names(b2.Search("#営業部 example")); !reflect.DeepEqual(got, []string{"山田"}) {
		t.Errorf("search tag %v", got)
	}
	if _, _, err := b2.Add("x", "not-an-address"); err == nil {
		t.Error("bad address accepted")
	}
}

func names(cs []Contact) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

func TestBookDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "contacts")
	testBook(t, dir)
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("dir %v %v", st, err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.vcf"))
	if len(files) != 2 {
		t.Errorf("files %v", files)
	}
	// 読めないファイルがあっても他は読む
	os.WriteFile(filepath.Join(dir, "bad.vcf"), []byte("garbage\n"), 0o600)
	b, err := Open(dir)
	if err == nil || len(b.All()) != 2 {
		t.Errorf("%v %d", err, len(b.All()))
	}
}

func TestBookSingleFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "all.vcf")
	testBook(t, p)
	data, _ := os.ReadFile(p)
	if strings.Count(string(data), "BEGIN:VCARD") != 2 {
		t.Errorf("file:\n%s", data)
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/x/data")
	if p, _ := DefaultPath(); p != "/x/data/gemail/contacts" {
		t.Error(p)
	}
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/home/u")
	if p, _ := DefaultPath(); p != "/home/u/.local/share/gemail/contacts" {
		t.Error(p)
	}
}

func TestRemove(t *testing.T) {
	for _, single := range []bool{false, true} {
		dir := t.TempDir()
		path := filepath.Join(dir, "contacts")
		if single {
			path += ".vcf"
		}
		b, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		y, _, _ := b.Add("山田", "yamada@example.jp")
		b.Add("佐藤", "sato@example.jp")
		backup, err := b.Remove(y, filepath.Join(dir, "removed"))
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := b.Find("yamada@example.jp"); ok || len(b.All()) != 1 {
			t.Errorf("single=%v: still there %v", single, b.All())
		}
		data, err := os.ReadFile(backup)
		if err != nil || !strings.Contains(string(data), "yamada@example.jp") {
			t.Errorf("backup %q %v", data, err)
		}
		if st, _ := os.Stat(backup); st.Mode().Perm() != 0o600 {
			t.Errorf("backup mode %v", st.Mode())
		}
		if _, err := b.Remove(y, ""); err == nil {
			t.Error("removed twice")
		}
	}
}
