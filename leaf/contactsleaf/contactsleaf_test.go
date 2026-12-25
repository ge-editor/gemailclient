package contactsleaf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Japanese)
	os.Exit(m.Run())
}

func setup(t *testing.T) (*leaftest.Env, *addressbook.Book, *Leaf) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("XDG_DATA_HOME", d)
	b, err := addressbook.Open(filepath.Join(d, "gemail", "contacts"))
	if err != nil {
		t.Fatal(err)
	}
	b.Add("山田 太郎", "yamada@example.jp", "営業部/1課")
	b.Add("佐藤 花子", "sato@example.jp", "営業部/2課", "取引先")
	b.Add("鈴木", "suzuki@example.jp", "取引先")
	e := leaftest.Setup(t, 100, 12)
	l := New(NewLeafType(nil), DefaultKeys)
	l.Resize(screen.Rect{Width: 100, Height: 12})
	l.Active(true)
	t.Cleanup(func() { l.WillClose(); l.Run.Wait() })
	l.Draw(context.Background())
	return e, b, l
}

func names(l *Leaf) string {
	var s []string
	for _, c := range l.rows {
		s = append(s, c.Name)
	}
	return strings.Join(s, ",")
}

func keys(l *Leaf, ks ...string) {
	for _, k := range ks {
		l.DispatchKey(leaftest.Key(k))
	}
}

func TestContactsWindow(t *testing.T) {
	e, _, l := setup(t)
	txt := e.Text()
	for _, want := range []string{"名前", "山田 太郎", "yamada@example.jp", "#営業部/1課", "[アドレス帳] 3 人"} {
		if !strings.Contains(txt, want) {
			t.Errorf("lacks %q:\n%s", want, txt)
		}
	}
	// f で絞り込み（#タグ）、Enter で抜ける
	keys(l, "f", "#", "取")
	if got := names(l); got != "佐藤 花子,鈴木" {
		t.Errorf("filtered while typing %q", got)
	}
	keys(l, "引", "先", "Enter")
	if got := names(l); got != "佐藤 花子,鈴木" {
		t.Errorf("filtered %q", got)
	}
	l.Draw(context.Background())
	if !strings.Contains(e.Text(), "(2/3)") {
		t.Errorf("modeline:\n%s", e.Text())
	}
	// Space で印、m で印の人に新規メール
	keys(l, " ", " ")
	if len(l.marked) != 2 {
		t.Fatalf("marked %v", l.marked)
	}
	keys(l, "m")
	reqs := e.Requests()
	if len(reqs) != 1 || reqs[0].Dest != "mailcomposeleaf" {
		t.Fatalf("requests %+v", reqs)
	}
	cr := reqs[0].Data.(mailcore.ComposeRequest)
	if cr.Kind != mailcore.DraftNew || len(cr.To) != 2 || cr.To[0].Address != "sato@example.jp" || cr.To[1].Name != "鈴木" {
		t.Errorf("compose %+v", cr)
	}
	if len(l.marked) != 0 {
		t.Error("marks not cleared")
	}
	// c でコピー
	var copied string
	old := CopyText
	CopyText = func(s string) error { copied = s; return nil }
	t.Cleanup(func() { CopyText = old })
	keys(l, "Home", "c")
	if copied != "佐藤 花子 <sato@example.jp>" || !strings.Contains(e.LastEcho(), "コピーしました") {
		t.Errorf("copied %q echo %q", copied, e.LastEcho())
	}
}

func TestContactsTagsAndDelete(t *testing.T) {
	e, b, l := setup(t)
	if got := names(l); got != "佐藤 花子,山田 太郎,鈴木" {
		t.Fatalf("rows %q", got)
	}
	// 山田（2 行目）に 取引先 を足し、営業部（下のタグも）を外す
	e.Prompt.Answers = []string{"取引先, -営業部"}
	keys(l, "Down", "t")
	b.Reload()
	y, _ := b.Find("yamada@example.jp")
	if strings.Join(y.Categories, ",") != "取引先" {
		t.Errorf("tags %v", y.Categories)
	}
	if !strings.HasPrefix(e.Prompt.Asked[0], "山田 太郎 <yamada@example.jp> のタグ（今: 営業部/1課）") {
		t.Errorf("prompt %q", e.Prompt.Asked[0])
	}
	// d：確かめてから削除。vCard は状態ディレクトリに残す
	e.Prompt.Yes = true
	keys(l, "Home", "d")
	b.Reload()
	if _, ok := b.Find("sato@example.jp"); ok || len(b.All()) != 2 {
		t.Errorf("not deleted: %v", b.All())
	}
	files, _ := filepath.Glob(filepath.Join(e.StateDir, "contacts-removed", "*.vcf"))
	if len(files) != 1 || !strings.Contains(e.LastEcho(), "1 人を削除しました") {
		t.Errorf("backup %v echo %q", files, e.LastEcho())
	}
	if got := names(l); got != "山田 太郎,鈴木" {
		t.Errorf("rows %q", got)
	}
	// 窓の外でアドレス帳を変えたら（Changed）、描くときに読み直す
	b.Add("新井", "arai@example.jp")
	Changed()
	l.Draw(context.Background())
	if got := names(l); got != "山田 太郎,新井,鈴木" && got != "新井,山田 太郎,鈴木" && !strings.Contains(got, "新井") {
		t.Errorf("not reloaded %q", got)
	}
}

func TestForm(t *testing.T) {
	base := addressbook.Contact{UID: "u1", Name: "山田", Emails: []addressbook.Email{{Address: "y@example.jp", Type: "work"}},
		Extra: []string{"ADR:;;1-2-3;;;;"}}
	text := FormatForm(base)
	if !strings.Contains(text, "名前: 山田\nメール: y@example.jp\n組織:\n") || !strings.HasPrefix(text, "# ") {
		t.Fatalf("form:\n%s", text)
	}
	text = strings.Replace(text, "メール: y@example.jp", "メール: y2@example.jp, y@example.jp", 1)
	text = strings.Replace(text, "タグ:", "タグ: 営業部/1課、取引先", 1)
	text = strings.Replace(text, "メモ:", "メモ: 1 行目\n  2 行目", 1)
	c, err := ParseForm(text, base)
	if err != nil {
		t.Fatal(err)
	}
	if c.Primary() != "y2@example.jp" || c.Emails[1].Type != "work" || strings.Join(c.Categories, ",") != "営業部/1課,取引先" ||
		c.Note != "1 行目\n2 行目" || c.UID != "u1" || len(c.Extra) != 1 {
		t.Errorf("parsed %+v", c)
	}
	// 英語の項目名も読む・IDN も受ける
	c, err = ParseForm("Name: Bob\nEmail: bob@例え.jp\nTags: x", base)
	if err != nil || c.Name != "Bob" || c.Primary() != "bob@例え.jp" {
		t.Errorf("english %+v %v", c, err)
	}
	for _, bad := range []string{"名前: x", "名前: x\nメール: nope", "住所: x\nメール: a@b.jp", "  x\nメール: a@b.jp", "メール: a@b.jp\nメール: c@d.jp"} {
		if _, err := ParseForm(bad, base); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// 名前が無ければアドレス
	if c, _ := ParseForm("メール: a@b.jp", addressbook.Contact{}); c.Name != "a@b.jp" {
		t.Errorf("name %q", c.Name)
	}
}

func TestContactsHints(t *testing.T) {
	e, _, l := setup(t)
	ui.SetKeyHints(true)
	l.Draw(context.Background())
	if row := e.Row(11); !strings.HasPrefix(row, " Enter 編集  f 絞り込み  Space 印  m メール作成  M-n 新規") {
		t.Errorf("hint row %q", row)
	}
	if len(ui.KeyErrors) > 0 {
		t.Errorf("key errors %v", ui.KeyErrors)
	}
}
