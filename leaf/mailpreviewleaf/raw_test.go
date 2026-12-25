package mailpreviewleaf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func TestCutText(t *testing.T) {
	if s, n := cutText("abc", 10); s != "abc" || n != 0 {
		t.Errorf("%q %d", s, n)
	}
	s, n := cutText("一行目\n二行目です", 14) // 改行の後で切る
	if s != "一行目\n" || n != len("二行目です") {
		t.Errorf("%q %d", s, n)
	}
	s, _ = cutText(strings.Repeat("あ", 5000), 10) // 文字の途中では切らない
	if s != "あああ" {
		t.Errorf("%q", s)
	}
}

func TestRawText(t *testing.T) {
	b64 := strings.Repeat("QUJD", 19)
	raw := "Subject: x\r\nX-Bad: \xff\xfe\r\n\r\n" + strings.Repeat(b64+"\r\n", 10) + "end"
	got := rawText([]byte(raw), true)
	if !strings.Contains(got, "X-Bad: \\xFF\\xFE\n") || !strings.Contains(got, "[base64 10 行・") || strings.Contains(got, b64) || !strings.HasSuffix(got, "end") {
		t.Errorf("folded:\n%s", got)
	}
	if got := rawText([]byte(raw), false); strings.Count(got, b64) != 10 {
		t.Errorf("unfolded:\n%s", got)
	}
}

// 上限を超えた本文は先頭だけ出して、省いたことを最後に出す。C-c C-l で全部。原文は C-c C-v。
func TestBodyLimitAndRaw(t *testing.T) {
	e, _, _ := setup(t)
	old1, old2, old3 := ui.Limits()
	ui.SetLimits(100, 100, 50)
	t.Cleanup(func() { ui.SetLimits(old1, old2, old3) })
	inbox := e.Core.Boxes["home"][0].ID
	body := strings.Repeat("0123456789\n", 30)
	id := e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "大きい"}},
		Text: body, Raw: "Subject: 大きい\r\n\r\n" + body})
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	if !strings.Contains(l.Text(), "残り 2") || strings.Count(l.Text(), "0123456789") != 9 {
		t.Fatalf("limited body:\n%s", l.Text())
	}
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+L"))
	e.Until(l, "all", func() bool { return !l.loading && strings.Count(l.Text(), "0123456789") == 30 })
	if strings.Contains(l.Text(), "省きました") {
		t.Errorf("still limited")
	}
	calls := strings.Join(e.Core.Calls(), "\n")
	if !strings.Contains(calls, "TextPrefix "+string(id)+" 65636") || !strings.Contains(calls, "Text "+string(id)+" 1") {
		t.Errorf("calls:\n%s", calls)
	}

	var title, text string
	old := showText
	showText = func(ti, tx string) error { title, text = ti, tx; return nil }
	t.Cleanup(func() { showText = old })
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+V"))
	e.Until(l, "raw", func() bool { return text != "" })
	if !strings.Contains(strings.Join(e.Core.Calls(), "\n"), "OpenRawPrefix "+string(id)+" 51") {
		t.Errorf("raw not fetched by prefix")
	}
	if title != "原文: 大きい" || !strings.HasPrefix(text, "Subject: 大きい\n") || !strings.Contains(text, "先頭の 50B だけ") {
		t.Errorf("raw %q:\n%s", title, text)
	}
}

// サーバーから先頭だけ読んだとき（TextPrefix が切った）も、省いた大きさに残りを足して知らせる。
func TestBodyPrefixFetch(t *testing.T) {
	e, _, _ := setup(t)
	old1, old2, old3 := ui.Limits()
	ui.SetLimits(1000, 1000, 1000)
	t.Cleanup(func() { ui.SetLimits(old1, old2, old3) })
	inbox := e.Core.Boxes["home"][0].ID
	body := strings.Repeat("0123456789\n", 20000) // 220 KB
	id := e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "巨大"}}, Text: body})
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	if l.omitted != len(body)-990 || !strings.Contains(l.Text(), "残り 214") {
		t.Errorf("omitted %d:\n%s", l.omitted, l.Text()[len(l.Text())-200:])
	}
}

// メール全体を .eml に保存する：C-c C-s、添付の行の外で M-s（空で Enter）、添付の無いメールで M-s。
func TestSaveEML(t *testing.T) {
	e, text, _ := setup(t)
	dir := t.TempDir()
	SaveDir = dir
	t.Cleanup(func() { SaveDir = "" })
	e.Core.Mail(text).Raw = "From: a@example.jp\r\nSubject: x\r\n\r\nbody\r\n"
	l := newLeaf(t, e)
	l.Show(text)
	e.Until(l, "message", func() bool { return l.msg != nil })
	path := filepath.Join(dir, "a.eml")
	e.Prompt.Answers = []string{path}
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+S"))
	e.Until(l, "saved", func() bool { b, _ := os.ReadFile(path); return string(b) == e.Core.Mail(text).Raw })
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if !strings.Contains(strings.Join(e.Core.Calls(), "\n"), "OpenRaw "+string(text)) {
		t.Errorf("not fetched in full")
	}
	// 添付の行の外で M-s：番号を聞き、空なら .eml
	l.GotoLine(0, 0)
	path2 := filepath.Join(dir, "b.eml")
	e.Prompt.Answers = []string{"", path2}
	l.DispatchKey(leaftest.Key("Alt+s"))
	e.Until(l, "saved by M-s", func() bool { _, err := os.Stat(path2); return err == nil })
	if a := e.Prompt.Asked; len(a) < 2 || !strings.Contains(a[len(a)-2], "空で Enter ならメール全体を .eml") || !strings.HasPrefix(a[len(a)-1], ".eml の保存先: [") || !strings.HasSuffix(a[len(a)-1], "/見積書の送付.eml]") {
		t.Errorf("asked %q", a)
	}
	// ディレクトリを指定したら件名から作った名前で
	sub := filepath.Join(dir, "sub")
	os.Mkdir(sub, 0o700)
	e.Prompt.Answers = []string{sub}
	l.SaveEML()
	want := filepath.Join(sub, emlName(l.msg.Summary.Envelope.Subject))
	e.Until(l, "saved in dir", func() bool { _, err := os.Stat(want); return err == nil })
}

func TestEMLName(t *testing.T) {
	for in, want := range map[string]string{
		"見積書の件": "見積書の件.eml", "": "mail.eml", "a/b\\c": "a_b_c.eml", " ..隠し ": "隠し.eml",
		strings.Repeat("長", 100): strings.Repeat("長", 80) + ".eml",
	} {
		if got := emlName(in); got != want {
			t.Errorf("emlName(%q) = %q, want %q", in, got, want)
		}
	}
}

// mail-save-eml は全体の Ex コマンド：原文のバッファを見せたら記録し、どちらの窓でもなければ知らせる。
func TestSaveEMLCommand(t *testing.T) {
	e, text, _ := setup(t)
	old := showText
	showText = func(string, string) error { return nil }
	t.Cleanup(func() { showText = old })
	l := newLeaf(t, e)
	l.Show(text)
	e.Until(l, "message", func() bool { return l.msg != nil })
	l.ShowRaw(false)
	e.Until(l, "raw", func() bool { _, ok := rawViews["*原文: 見積書の送付*"]; return ok })
	if rv := rawViews["*原文: 見積書の送付*"]; rv.id != text || rv.leaf != l {
		t.Errorf("raw view %+v", rv)
	}
	cs := GlobalCommands()
	if len(cs) != 1 || cs[0].Name() != "mail-save-eml" {
		t.Fatalf("commands %v", cs)
	}
	cs[0].Execute(context.Background(), nil)
	if !strings.Contains(e.LastEcho(), "本文の窓か原文のバッファで") {
		t.Errorf("echo %q", e.LastEcho())
	}
}
