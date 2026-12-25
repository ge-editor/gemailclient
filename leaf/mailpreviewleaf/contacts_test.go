package mailpreviewleaf

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 差出人・宛先をアドレス帳に登録する：アドレスを選び、名前とタグを聞く。登録済みならタグを足す。
func TestAddContact(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	e, _, _ := setup(t)
	id := e.Core.AddMail(e.Core.Boxes["home"][0].ID, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "会議",
			From: []mailcore.Address{{Name: "山田 太郎", Address: "yamada@example.jp"}},
			To:   []mailcore.Address{{Address: "me@example.jp"}, {Name: "佐藤", Address: "sato@example.jp"}},
			Cc:   []mailcore.Address{{Name: "山田", Address: "YAMADA@example.jp"}}}},
		Text: "本文",
	})
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })

	// 差出人（既定）を、名前はそのまま、タグを 2 つ付けて登録（C-c C-b）
	e.Prompt.Answers = []string{"山田 太郎 <yamada@example.jp>", "", "営業部/1課, 取引先"}
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+B"))
	if !strings.Contains(e.LastEcho(), "アドレス帳に登録しました: 山田 太郎 <yamada@example.jp>（タグ: 営業部/1課, 取引先）") {
		t.Fatalf("echo %q asked %v", e.LastEcho(), e.Prompt.Asked)
	}
	if a := e.Prompt.Asked; len(a) != 3 || !strings.Contains(a[0], "[山田 太郎 <yamada@example.jp>]") || a[1] != "名前: [山田 太郎]" {
		t.Errorf("asked %q", a)
	}
	// 候補は差出人・宛先・Cc（同じアドレスは 1 つ）
	if c := contactCandidates(l.msg.Summary.Envelope); len(c) != 3 {
		t.Errorf("candidates %v", c)
	}

	// 宛先の佐藤（名前を変えて）
	e.Prompt.Answers = []string{"佐藤 <sato@example.jp>", "佐藤 花子", ""}
	l.AddContact()
	// 登録済みの山田：タグを足すだけ
	e.Prompt.Answers = []string{"山田 太郎 <yamada@example.jp>", "部長会"}
	l.AddContact()
	if !strings.Contains(e.LastEcho(), "アドレス帳を更新しました") {
		t.Errorf("echo %q", e.LastEcho())
	}

	b, err := addressbook.Open(filepath.Join(data, "gemail", "contacts"))
	if err != nil {
		t.Fatal(err)
	}
	all := b.All()
	if len(all) != 2 {
		t.Fatalf("contacts %+v", all)
	}
	y, _ := b.Find("yamada@example.jp")
	if y.Name != "山田 太郎" || !reflect.DeepEqual(y.Categories, []string{"営業部/1課", "取引先", "部長会"}) {
		t.Errorf("yamada %+v", y)
	}
	s, _ := b.Find("sato@example.jp")
	if s.Name != "佐藤 花子" || len(s.Categories) != 0 {
		t.Errorf("sato %+v", s)
	}
}

func TestSplitTags(t *testing.T) {
	if got := SplitTags(" 営業部/1課 ,取引先、 /部長会/ ,, "); !reflect.DeepEqual(got, []string{"営業部/1課", "取引先", "部長会"}) {
		t.Errorf("%q", got)
	}
}
