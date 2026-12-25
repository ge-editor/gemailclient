package mailcomposeleaf

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/mailcore"
)

func testBook(t *testing.T) *addressbook.Book {
	t.Helper()
	d := t.TempDir()
	t.Setenv("XDG_DATA_HOME", d)
	b, err := addressbook.Open(filepath.Join(d, "gemail", "contacts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, addr, tag string }{
		{"山田", "yamada@example.jp", "営業部/1課"},
		{"佐藤", "sato@example.jp", "営業部/2課"},
		{"鈴木", "suzuki@example.jp", "取引先"},
		{"", "a@example.com", "営業部"},
	} {
		if _, _, err := b.Add(c.name, c.addr, c.tag); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// グループ（タグ）の全員を宛先に足す：カーソルの行（To・Cc・Bcc）に、既にあるアドレスは足さない。
func TestInsertGroup(t *testing.T) {
	testBook(t)
	e, _, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: a@example.com\n")

	// カーソルが本文にある：To に足す。「営業部」は下のタグも含む
	l.GotoLine(row(l, "Subject:")+2, 0)
	e.Prompt.Answers = []string{"営業部"}
	l.InsertGroup()
	if got := l.Lines()[row(l, "To:")]; got != "To: a@example.com, 佐藤 <sato@example.jp>, 山田 <yamada@example.jp>" {
		t.Errorf("To: %q", got)
	}
	if !strings.Contains(e.LastEcho(), "To に「営業部」の 2 人を足しました") || !strings.Contains(e.LastEcho(), "1 人は足していません") {
		t.Errorf("echo %q", e.LastEcho())
	}
	if p := e.Prompt.Asked[len(e.Prompt.Asked)-1]; !strings.HasPrefix(p, "To に足すグループ") {
		t.Errorf("prompt %q", p)
	}

	// Bcc の行で：Bcc に足す（空の行）
	l.GotoLine(row(l, "Bcc:"), 0)
	e.Prompt.Answers = []string{"取引先"}
	l.InsertGroup()
	if got := l.Lines()[row(l, "Bcc:")]; got != "Bcc: 鈴木 <suzuki@example.jp>" {
		t.Errorf("Bcc: %q", got)
	}
	// 送信の形として読める
	d, ok := l.parse(true)
	if !ok || len(d.To) != 3 || len(d.Bcc) != 1 || d.To[2].Name != "山田" {
		t.Errorf("draft %+v %v", d, ok)
	}

	// 知らないタグ
	e.Prompt.Answers = []string{"無い"}
	l.InsertGroup()
	if !strings.Contains(e.LastEcho(), "タグ「無い」の連絡先はありません") {
		t.Errorf("echo %q", e.LastEcho())
	}
}

// アドレス帳にタグが無いときは聞かずに知らせる。
func TestInsertGroupNoTags(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	e, _, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	n := len(e.Prompt.Asked)
	l.InsertGroup()
	if len(e.Prompt.Asked) != n || !strings.Contains(e.LastEcho(), "タグ（グループ）がありません") {
		t.Errorf("asked %v echo %q", e.Prompt.Asked, e.LastEcho())
	}
}

// 送信の後、アドレス帳に無い宛先を登録するか聞く（[addressbook] ask_on_send）。
func TestOfferContacts(t *testing.T) {
	b := testBook(t)
	e, _, _, l := setup(t)
	d := mailcore.Draft{To: []mailcore.Address{{Name: "山田", Address: "YAMADA@example.jp"}, {Name: "新井", Address: "arai@example.jp"}},
		Cc: []mailcore.Address{{Address: "kato@example.jp"}, {Address: "arai@example.jp"}}}
	l.offerContacts(d) // 聞かない設定（既定の Env）
	if len(e.Prompt.Asked) != 0 {
		t.Fatalf("asked %v", e.Prompt.Asked)
	}
	e.Env.AskAddContacts = true
	e.Prompt.Yes = true
	e.Prompt.Answers = []string{"取引先"}
	l.offerContacts(d)
	if len(e.Prompt.Asked) != 2 || e.Prompt.Asked[0] != "アドレス帳に無い宛先が 2 件あります（新井 <arai@example.jp> など）。登録しますか？ " {
		t.Errorf("asked %q", e.Prompt.Asked)
	}
	b.Reload()
	a, ok := b.Find("arai@example.jp")
	k, ok2 := b.Find("kato@example.jp")
	if !ok || !ok2 || a.Name != "新井" || !a.HasTag("取引先") || !k.HasTag("取引先") || !strings.Contains(e.LastEcho(), "2 人をアドレス帳に登録しました") {
		t.Errorf("added %+v %+v echo %q", a, k, e.LastEcho())
	}
	// みな登録済みなら聞かない
	e.Prompt.Asked = nil
	l.offerContacts(d)
	if len(e.Prompt.Asked) != 0 {
		t.Errorf("asked again %v", e.Prompt.Asked)
	}
}
