package mailcomposeleaf

import (
	"errors"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

func TestInsertTemplate(t *testing.T) {
	e, _, _, l := autoSetup(t)
	text := func(s string) func() (string, error) { return func() (string, error) { return s, nil } }
	e.Env.Templates = []mailcore.Template{
		{Name: "発送", Subject: "発送のお知らせ", Text: text("様\r\n\r\n発送しました。\r\n\r\n")},
		{Name: "入金", Subject: "入金の確認", Text: text("様\n入金を確認しました。\n")},
		{Name: "一言", Text: text("よろしくお願いします。\n")},
		{Name: "壊れた", Text: func() (string, error) { return "", errors.New("no file") }},
	}
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	before := l.Text()
	l.GotoLine(0, 0)
	keys(l, "Ctrl+C", "Ctrl+T")
	if got := strings.Join(e.Picker.Labels(""), "|"); got != "発送  発送のお知らせ|入金  入金の確認|一言  よろしくお願いします。|壊れた" {
		t.Fatalf("labels %q", got)
	}
	if err := e.Picker.Choose("", "壊れた"); err == nil {
		t.Error("a broken template can be chosen")
	}
	// カーソルがヘッダなら本文の始め。件名も入り、署名と区切りは増えない
	if err := e.Picker.Choose("", "発送"); err != nil {
		t.Fatal(err)
	}
	s := l.Text()
	if !strings.Contains(s, "Subject: 発送のお知らせ\nImportance: low\n\n様\n\n発送しました。\n\n-- \n私\n") || strings.Count(s, "-- \n") != 1 {
		t.Errorf("draft\n%s", s)
	}
	if l.CursorRowIndex() != row(l, "様") {
		t.Errorf("cursor at %d", l.CursorRowIndex())
	}
	// 本文と件名が 1 回で戻る
	l.Undo()
	if l.Text() != before {
		t.Errorf("undo\n%s", l.Text())
	}
	l.InsertTemplate()
	e.Picker.Choose("", "発送")
	// ほかの定型文の件名のままなら替える
	l.InsertTemplate()
	e.Picker.Choose("", "入金")
	if s := l.Text(); !strings.Contains(s, "Subject: 入金の確認\n") || strings.Contains(s, "Subject: 発送") {
		t.Errorf("second template\n%s", s)
	}
	// 手で書いた件名は残し、その前に付ける
	edit(t, l, "Subject: 入金の確認", "Subject: Re: 注文")
	l.InsertTemplate()
	e.Picker.Choose("", "発送")
	if s := l.Text(); !strings.Contains(s, "Subject: 発送のお知らせ; Re: 注文\n") || !strings.Contains(e.LastEcho(), "定型文「発送」を入れました") {
		t.Errorf("echo %q\n%s", e.LastEcho(), s)
	}
	// 件名の無い定型文は件名に触れない
	l.InsertTemplate()
	e.Picker.Choose("", "一言")
	if !strings.Contains(l.Text(), "Subject: 発送のお知らせ; Re: 注文\n") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// 件名の行を消してあれば足し、カーソルもずれない
	edit(t, l, "Subject: 発送のお知らせ; Re: 注文\n", "")
	l.GotoLine(row(l, "-- ")-1, 0)
	l.InsertTemplate()
	e.Picker.Choose("", "入金")
	lines := strings.Split(l.Text(), "\n")
	if r := l.CursorRowIndex(); !strings.Contains(l.Text(), "Subject: 入金の確認\n") || lines[r] != "様" || lines[r+1] != "入金を確認しました。" || lines[r+2] != "-- " {
		t.Errorf("cursor %d\n%s", r, l.Text())
	}
	// 設定が無ければ知らせるだけ
	e.Env.Templates = nil
	n := len(e.Picker.Requests)
	l.InsertTemplate()
	if len(e.Picker.Requests) != n || !strings.Contains(e.LastEcho(), "定型文の設定がありません") {
		t.Errorf("echo %q", e.LastEcho())
	}
}

func TestJoinSubject(t *testing.T) {
	all := []string{"A", "A; B", "C"}
	for _, c := range [][3]string{
		{"A", "", "A"},
		{"A", "Re: x", "A; Re: x"},
		{"A", "A; Re: x", "A; Re: x"},
		{"C", "A; Re: x", "C; Re: x"},
		{"C", "A; B; Re: x", "C; Re: x"},
		{"C", "A; B", "C"},
		{"C", "Ax", "C; Ax"},
		{"C", "Re: A; x", "C; Re: A; x"},
	} {
		if got := joinSubject(c[0], c[1], all); got != c[2] {
			t.Errorf("%q + %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestTemplateAt(t *testing.T) {
	for _, c := range []struct {
		body       string
		row, col   int
		text       string
		want       string
		wrow, wcol int
	}{
		{"", 0, 0, "a\nb", "a\nb", 0, 0},
		{"\n\n> q", 0, 0, "a\nb", "a\nb\n\n> q", 0, 0},
		{"xy", 0, 1, "ab", "xaby", 0, 3},
		{"xy", 0, 1, "a\nb", "x\na\nb\ny", 1, 0},
		{"xy", 0, 0, "a\nb", "a\nb\nxy", 0, 0},
		{"xy\nz", 0, 2, "a\nb", "xy\na\nb\nz", 1, 0},
		{"  \nz", 0, 2, "a\nb", "a\nb\nz", 0, 0},
		{"x", 9, 9, "a", "xa", 0, 2},
	} {
		if s, r, cl := templateAt(c.body, c.row, c.col, c.text); s != c.want || r != c.wrow || cl != c.wcol {
			t.Errorf("%q %d:%d %q: %q %d:%d", c.body, c.row, c.col, c.text, s, r, cl)
		}
	}
}
