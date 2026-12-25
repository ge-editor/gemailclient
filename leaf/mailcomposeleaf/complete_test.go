package mailcomposeleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"

	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

func TestAddressSite(t *testing.T) {
	lines := []string{"From: me@example.jp", `To: "Yamada, T" <y@example.jp>, sa`, "  ku", "Subject: x", "", "To: body"}
	s, ok := addressSite(lines, editbuffer.RowsPos{RowIndex: 1, ColIndex: len(lines[1])})
	if !ok || s.header != "to" || s.token != "sa" || lines[1][s.start:] != "sa" || !s.have["y@example.jp"] || len(s.have) != 2 {
		t.Errorf("site %+v %v", s, ok)
	}
	// 続きの行
	if s, ok := addressSite(lines, editbuffer.RowsPos{RowIndex: 2, ColIndex: 4}); !ok || s.token != "ku" || s.start != 2 {
		t.Errorf("continued %+v %v", s, ok)
	}
	for _, p := range []editbuffer.RowsPos{{RowIndex: 0, ColIndex: 10}, {RowIndex: 3, ColIndex: 9}, {RowIndex: 5, ColIndex: 8}, {RowIndex: 1, ColIndex: 1}} {
		if _, ok := addressSite(lines, p); ok {
			t.Errorf("%v is not an address site", p)
		}
	}
}

// ge の補完の一覧を偽物にして、下書きの宛先の行で候補を出し、選んで入れる。
func TestAddressCompletion(t *testing.T) {
	testBook(t)
	var got *editorleaf.CompletionRequest
	editorleaf.SetLanguageService(WrapLanguageService(nil))
	editorleaf.SetCompletionPicker(func(req editorleaf.CompletionRequest) { got = &req })
	t.Cleanup(func() { editorleaf.SetLanguageService(nil); editorleaf.SetCompletionPicker(nil) })

	e, _, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: 佐藤 <sato@example.jp>, \n")
	r := row(l, "To:")
	l.GotoLine(r, len(l.Lines()[r]))

	// C-c Tab：候補（もうある佐藤は出さない）とグループ
	l.Complete()
	if got == nil {
		t.Fatalf("no completion (echo %q)", e.LastEcho())
	}
	var labels []string
	for _, it := range got.Items {
		labels = append(labels, it.Label)
	}
	all := strings.Join(labels, " | ")
	if strings.Contains(all, "sato@") || !strings.Contains(all, "山田 <yamada@example.jp>") || !strings.Contains(all, "#営業部") || !strings.Contains(all, "#取引先") {
		t.Errorf("items %s", all)
	}
	for _, it := range got.Items {
		if it.Label == "#営業部" {
			got.Accept(it)
		}
	}
	if line := l.Lines()[r]; line != "To: 佐藤 <sato@example.jp>, a@example.com, 山田 <yamada@example.jp>" {
		t.Errorf("after the group: %q", line)
	}

	// 送受信の履歴：アドレス帳の後に、使った回数の多い順（アドレス帳にあるものは出さない）
	addrhist.Record(true, mailcore.Address{Name: "外部", Address: "ext@other.example"})
	addrhist.Record(false, mailcore.Address{Address: "many@other.example"}, mailcore.Address{Address: "yamada@example.jp"})
	addrhist.Record(false, mailcore.Address{Address: "many@other.example"})
	got = nil
	edit(t, l, "Bcc: \n", "Bcc: other\n")
	bc := row(l, "Bcc:")
	l.GotoLine(bc, len(l.Lines()[bc]))
	l.Complete()
	if got == nil || len(got.Items) != 2 || got.Items[0].Label != "many@other.example" || got.Items[1].Label != "外部 <ext@other.example>" || got.Items[0].Kind != "履歴" {
		t.Fatalf("history items %+v", got)
	}
	got = nil
	l.GotoLine(bc, len("Bcc: "))
	edit(t, l, "Bcc: other\n", "Bcc: \n")
	l.GotoLine(bc, len("Bcc: "))
	l.Complete()
	var labels2 []string
	for _, it := range got.Items {
		labels2 = append(labels2, it.Label)
	}
	if j := strings.Join(labels2, "|"); !strings.Contains(j, "鈴木 <suzuki@example.jp>|many@other.example|外部 <ext@other.example>|#") {
		t.Errorf("order %s", j)
	}

	// 書きかけ（suz）を F3 で：1 つだけなのでそのまま入る
	got = nil
	edit(t, l, "Cc: \n", "Cc: suz\n")
	c := row(l, "Cc:")
	l.GotoLine(c, len(l.Lines()[c]))
	l.DispatchKey(leaftest.Key("F3"))
	if line := l.Lines()[c]; line != "Cc: 鈴木 <suzuki@example.jp>" || got != nil {
		t.Errorf("Cc: %q (picker %v)", line, got != nil)
	}

	// 「,」を打つと自動で出る
	l.DispatchKey(leaftest.Key(","))
	if got == nil || !got.Auto || len(got.Items) == 0 {
		t.Fatalf("no automatic completion after ','")
	}

	// 件名の行では宛先の候補を出さない（LSP も無いので何も出ない）
	got = nil
	s := row(l, "Subject:")
	l.GotoLine(s, len(l.Lines()[s]))
	l.Complete()
	if got != nil {
		t.Errorf("completion on the Subject line")
	}
}
