package mailcomposeleaf

import (
	"errors"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

func addr(s string) mailcore.Address { return mailcore.Address{Address: s} }

// autoSetup は home と work に別々の自動の値と署名を決める。
func autoSetup(t *testing.T) (*leaftest.Env, *fakeCompose, *fakeSender, *Leaf) {
	e, fc, fs, l := setup(t)
	text := func(s string) func() (string, error) { return func() (string, error) { return s, nil } }
	e.Env.Signatures = []mailcore.Signature{
		{ID: "home-sig", Name: "自宅", Text: text("私\nme@example.jp\n")},
		{ID: "work-sig", Name: "会社", Text: text("======\n会社 太郎\n")},
		{ID: "en", Name: "英語", Text: text("-- \nTaro\n")},
		{ID: "broken", Name: "壊れた", Text: func() (string, error) { return "", errors.New("no file") }},
	}
	e.Env.Compose = map[mailcore.AccountID]mailcore.ComposeDefaults{
		"home": {Bcc: []mailcore.Address{addr("log@example.jp"), addr("all@example.jp")}, Importance: "low", Signature: "home-sig"},
		"work": {Cc: []mailcore.Address{{Name: "上司", Address: "boss@company.example"}}, Bcc: []mailcore.Address{addr("all@example.jp")},
			Importance: "high", ReadReceipt: true, Signature: "work-sig"},
	}
	return e, fc, fs, l
}

func start(e *leaftest.Env, l *Leaf, req mailcore.ComposeRequest) {
	e.Until(l, "idle", func() bool { return true })
	l.Start(req)
	e.Until(l, "draft", func() bool { return l.ready })
}

const homeNew = "From: 私 <me@example.jp>\nTo: \nCc: \nBcc: log@example.jp, all@example.jp\nSubject: \nImportance: low\n\n\n\n-- \n私\nme@example.jp\n"

// 新しいメール：自動の値が見える形で入り、触らなければ「作成中」でない。
func TestDefaultsNew(t *testing.T) {
	e, _, fs, l := autoSetup(t)
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	if l.Text() != homeNew {
		t.Errorf("draft\n%s", l.Text())
	}
	if l.busy() {
		t.Error("busy before any edit")
	}
	if n := l.CursorRowIndex(); n != row(l, "To:") {
		t.Errorf("cursor %d", n)
	}
	edit(t, l, "To: ", "To: a@example.jp")
	e.Prompt.Yes = true
	l.Send()
	e.Until(l, "submitted", func() bool { return l.job != nil })
	d := fs.submitted[0]
	if len(d.Bcc) != 2 || d.Importance != "low" || d.ReceiptTo.Address != "" || !strings.HasSuffix(d.Body, "\n-- \n私\nme@example.jp") {
		t.Errorf("sent %+v", d)
	}
}

// 設定が無ければ、下書きは今までと同じ。
func TestNoDefaults(t *testing.T) {
	e, _, _, l := setup(t)
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	d, _ := (&fakeCompose{}).ReplyDraft(t.Context(), "home:INBOX#1", false)
	if l.Text() != formatDraft(d) {
		t.Errorf("draft\n%s", l.Text())
	}
	edit(t, l, "From: me@example.jp", "From: taro@company.example")
	want := l.Text()
	e.Until(l, "switched", func() bool { return l.meta.Auto.Account == "work" })
	if l.Text() != want {
		t.Errorf("changed\n%s", l.Text())
	}
}

// 返信：書く行の下、引用の前に署名。もうある宛先は足さない。
func TestDefaultsReply(t *testing.T) {
	e, _, _, l := autoSetup(t)
	c := e.Env.Compose["home"]
	c.Cc = []mailcore.Address{addr("Yamada@Example.jp")}
	e.Env.Compose["home"] = c
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	if s := l.Text(); !strings.Contains(s, "\nCc: \n") || !strings.HasSuffix(s, "\n\n\n\n-- \n私\nme@example.jp\n\n山田 さんは書きました:\n> 明日の件\n") {
		t.Errorf("draft\n%s", s)
	}
}

// From でアカウントを替えると、入れたままの値が替わる。元に戻す（C-_）で戻り、また替わったりしない。
func TestDefaultsFollowFrom(t *testing.T) {
	e, _, _, l := autoSetup(t)
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	edit(t, l, "From: 私 <me@example.jp>", "From: 太郎 <taro@company.example>")
	l.GotoLine(row(l, "Subject:"), 3)
	e.Until(l, "switched", func() bool { return l.meta.Auto.Account == "work" })
	want := "From: 太郎 <taro@company.example>\nTo: \nCc: 上司 <boss@company.example>\nBcc: all@example.jp\nSubject: \nImportance: high\n" +
		"Disposition-Notification-To: 太郎 <taro@company.example>\n\n\n\n-- \n======\n会社 太郎\n"
	if l.Text() != want {
		t.Errorf("draft\n%s", l.Text())
	}
	if n := l.CursorRowIndex(); n != row(l, "Subject:") {
		t.Errorf("cursor %d", n)
	}
	m, err := readMeta(l.path)
	if err != nil || m.Auto == nil || m.Auto.Account != "work" {
		t.Errorf("meta %+v %v", m.Auto, err)
	}
	// 戻せば元どおり
	edit(t, l, "From: 太郎 <taro@company.example>", "From: 私 <me@example.jp>")
	e.Until(l, "back", func() bool { return l.meta.Auto.Account == "home" })
	if s := strings.Replace(homeNew, "log@example.jp, all@example.jp", "all@example.jp, log@example.jp", 1); l.Text() != s {
		t.Errorf("back\n%s", l.Text())
	}
	// 書きかけ（どのアカウントにも無い）では替えない
	edit(t, l, "me@example.jp>", "me@exam>")
	want = l.Text()
	for range 3 {
		e.Until(l, "draw", func() bool { return true })
	}
	if l.Text() != want {
		t.Errorf("changed on an unknown address\n%s", l.Text())
	}
}

// 手で直した・消した・足したものは、アカウントを替えても残る。
func TestManualEditsStay(t *testing.T) {
	e, _, _, l := autoSetup(t)
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	edit(t, l, "Bcc: log@example.jp, all@example.jp", "Bcc: log@example.jp, mine@example.jp") // all を消し、mine を足す
	edit(t, l, "Importance: low\n", "")
	edit(t, l, "-- \n私\n", "-- \n私（自宅）\n")
	edit(t, l, "From: 私 <me@example.jp>", "From: taro@company.example")
	e.Until(l, "switched", func() bool { return l.meta.Auto.Account == "work" })
	s := l.Text()
	for _, w := range []string{"\nBcc: mine@example.jp\n", "\nCc: 上司 <boss@company.example>\n", "-- \n私（自宅）\nme@example.jp\n"} {
		if !strings.Contains(s, w) {
			t.Errorf("%q not in\n%s", w, s)
		}
	}
	if strings.Contains(s, "Importance") || strings.Contains(s, "会社 太郎") {
		t.Errorf("draft\n%s", s)
	}
}

// Drafts から開いた下書きには何も足さず、アカウントを替えても替えない。
func TestLoadedDraftUntouched(t *testing.T) {
	e, fc, _, l := autoSetup(t)
	fc.saved = map[mailcore.MessageID]mailcore.Draft{"home:Drafts#1": {Account: "home", From: addr("me@example.jp"), Importance: "high",
		ReceiptTo: addr("me@example.jp"), Body: "本文"}}
	start(e, l, mailcore.ComposeRequest{Draft: "home:Drafts#1"})
	want := "From: me@example.jp\nTo: \nCc: \nBcc: \nSubject: \nImportance: high\nDisposition-Notification-To: me@example.jp\n\n本文\n"
	if l.Text() != want {
		t.Errorf("draft\n%s", l.Text())
	}
	edit(t, l, "From: me@example.jp", "From: taro@company.example")
	for range 3 {
		e.Until(l, "draw", func() bool { return true })
	}
	if l.Text() != strings.Replace(want, "From: me@example.jp", "From: taro@company.example", 1) {
		t.Errorf("changed\n%s", l.Text())
	}
}

// C-c C-w：一覧から選ぶと入れ替わり、アカウントを替えても選んだものが残る。
func TestInsertSignature(t *testing.T) {
	e, _, _, l := autoSetup(t)
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	keys(l, "Ctrl+C", "Ctrl+W")
	if got := strings.Join(e.Picker.Labels(""), "|"); got != "自宅  私|会社  会社 太郎|英語  Taro|壊れた|（署名なし）" {
		t.Fatalf("labels %q", got)
	}
	if err := e.Picker.Choose("", "壊れた"); err == nil {
		t.Error("a broken signature can be chosen")
	}
	if err := e.Picker.Choose("英", "英語"); err != nil {
		t.Fatal(err)
	}
	if s := l.Text(); !strings.HasSuffix(s, "Importance: low\n\n\n\n-- \nTaro\n") {
		t.Errorf("draft\n%s", s)
	}
	edit(t, l, "From: 私 <me@example.jp>", "From: taro@company.example")
	e.Until(l, "switched", func() bool { return l.meta.Auto.Account == "work" })
	if s := l.Text(); !strings.HasSuffix(s, "\n\n-- \nTaro\n") || !strings.Contains(s, "Importance: high") {
		t.Errorf("after the switch\n%s", s)
	}
	// カーソルがヘッダなら、入っている署名の場所で入れ替える
	edit(t, l, "-- \nTaro\n", "-- \nTaro\n\n追伸\n")
	l.GotoLine(0, 0)
	l.InsertSignature()
	e.Picker.Choose("", "自宅")
	if s := l.Text(); !strings.HasSuffix(s, "-- \n私\nme@example.jp\n\n追伸\n") {
		t.Errorf("replaced in place\n%s", s)
	}
	l.InsertSignature()
	e.Picker.Choose("", "署名なし")
	if s := l.Text(); strings.Contains(s, "-- ") || !strings.Contains(s, "追伸") {
		t.Errorf("removed\n%s", s)
	}
	// 設定が無ければ知らせるだけ
	e.Env.Signatures = nil
	n := len(e.Picker.Requests)
	l.InsertSignature()
	if len(e.Picker.Requests) != n || !strings.Contains(e.LastEcho(), "署名の設定がありません") {
		t.Errorf("echo %q", e.LastEcho())
	}
}

// 署名が読めなくても下書きはでき、理由を知らせる。
func TestBrokenSignature(t *testing.T) {
	e, _, _, l := autoSetup(t)
	c := e.Env.Compose["home"]
	c.Signature = "broken"
	e.Env.Compose["home"] = c
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftNew, Account: "home"})
	if !strings.Contains(l.Text(), "Importance: low") || strings.Contains(l.Text(), "-- ") || !strings.Contains(e.LastEcho(), "no file") {
		t.Errorf("echo %q\n%s", e.LastEcho(), l.Text())
	}
}

// 引用の中と、一部だけ同じ行は署名とみなさない。
func TestFindSignature(t *testing.T) {
	b := "-- \nTaro"
	for body, want := range map[string]int{"x\n-- \nTaro\n": 2, "> -- \n> Taro\n": -1, "-- \nTaro Yamada\n": -1, "-- \nTaro": 0,
		"-- \nTaro\n-- \nTaro\n": 9, "-- \nTaro\n-- \nTaroo": 0} {
		if got := findSignature(body, b); got != want {
			t.Errorf("%q: %d, want %d", body, got, want)
		}
	}
}

// ヘッダの誤り。
func TestAutoHeaderErrors(t *testing.T) {
	for text, want := range map[string]string{
		"Importance: urgent\n\n":                          "high・normal・low",
		"Importance: low\nImportance: low\n\n":            "2 つ",
		"Disposition-Notification-To: a@b.jp, c@d.jp\n\n": "1 つだけ",
	} {
		if _, herr := parseDraft(text, meta{}, nil, false); herr == nil || !strings.Contains(herr.Msg, want) {
			t.Errorf("%q: %v", text, herr)
		}
	}
	if _, herr := parseDraft("From: a@b.jp\nDisposition-Notification-To: x\n\n", meta{}, nil, true); herr == nil {
		t.Error("a bad receipt address was accepted")
	}
}

// 続きの行のあるヘッダは、触らなければそのまま。
func TestDraftTextKeepsLines(t *testing.T) {
	const s = "From: a@b.jp\nTo: x@y.jp,\n  z@y.jp\nSubject: a\n b\n\n本文\n\n2\n"
	e, ok := newDraftText(s)
	if !ok || e.String() != s {
		t.Errorf("%q", e.String())
	}
	e.addAddress("to", addr("n@y.jp"))
	e.removeAddress("to", "z@y.jp")
	if got := e.heads[1].text; got != "To: x@y.jp, n@y.jp" {
		t.Errorf("%q", got)
	}
}

// 署名はカーソルの所に入り、前の署名は外れる。カーソルは書いていた行に残る。
func TestSignatureAt(t *testing.T) {
	const sig = "-- \nS"
	for _, c := range []struct {
		name, body string
		row, col   int
		old, want  string
		wantRow    int
	}{
		{"文の後", "a\nb\nc", 1, 1, "", "a\nb\n\n-- \nS\n\nc", 1},
		{"文の途中では切らない", "abc\n", 0, 1, "", "abc\n\n-- \nS\n", 0},
		{"行の頭", "a\n\nb\n> q\n", 2, 0, "", "a\n\n-- \nS\n\nb\n> q\n", 5},
		{"空行", "a\n\n\n> q\n", 1, 0, "", "a\n\n-- \nS\n\n> q\n", 1},
		{"書く前", "\n\nq:\n> q\n", 0, 0, "", "\n\n-- \nS\n\nq:\n> q\n", 0},
		{"前の署名が下", "a\n\n-- \nOLD\n\nq:\n> q\n", 0, 1, "-- \nOLD", "a\n\n-- \nS\n\nq:\n> q\n", 0},
		{"前の署名の中", "a\n\n-- \nOLD\n\nq:\n", 3, 2, "-- \nOLD", "a\n\n-- \nS\n\nq:\n", 2},
		{"引用の下へ移す", "a\n\n-- \nOLD\n\nq:\n> q\n", 6, 3, "-- \nOLD", "a\n\nq:\n> q\n\n-- \nS\n", 3},
		{"署名の下の空行", "a\n\n-- \nOLD\n", 4, 0, "-- \nOLD", "a\n\n-- \nS\n", 1},
	} {
		a, b := signatureLines(c.body, c.old)
		got, row := signatureAt(strings.Split(c.body, "\n"), c.row, c.col, a, b, sig)
		if got != c.want || row != c.wantRow {
			t.Errorf("%s: %q row %d, want %q row %d", c.name, got, row, c.want, c.wantRow)
		}
	}
}

// 返信：カーソルの所に入る。ヘッダにあれば引用の前。アカウントを替えると引用の前のまま替わる。
func TestReplySignaturePlace(t *testing.T) {
	e, _, _, l := autoSetup(t)
	c := e.Env.Compose["home"]
	c.Signature = ""
	e.Env.Compose["home"] = c
	start(e, l, mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	base := l.Text()
	edit(t, l, "\n\n\n山田 さん", "\n了解です。\n\n山田 さん")
	l.GotoLine(1, 0)
	l.InsertSignature()
	e.Picker.Choose("", "英語")
	if s := l.Text(); !strings.HasSuffix(s, "\n了解です。\n\n-- \nTaro\n\n山田 さんは書きました:\n> 明日の件\n") {
		t.Errorf("from a header\n%s", s)
	}
	l.GotoLine(row(l, "> 明日の件"), 3)
	l.InsertSignature()
	e.Picker.Choose("", "英語")
	if s := l.Text(); !strings.HasSuffix(s, "\n了解です。\n\n山田 さんは書きました:\n> 明日の件\n\n-- \nTaro\n") || l.CursorRowIndex() != row(l, "> 明日の件") {
		t.Errorf("at the cursor\n%s", s)
	}
	// 自動の署名：無いアカウントからあるアカウントへ替えると、引用の前に入る
	l.ReplaceAllBytes([]byte(strings.Replace(base, "From: me@example.jp", "From: taro@company.example", 1)))
	st := *l.meta.Auto
	st.Chosen, st.Signature = false, ""
	l.meta.Auto = &st
	e.Until(l, "switched", func() bool { return l.meta.Auto.Account == "work" })
	if s := l.Text(); !strings.HasSuffix(s, "-- \n======\n会社 太郎\n\n山田 さんは書きました:\n> 明日の件\n") {
		t.Errorf("switched\n%s", s)
	}
}

// 引用の前に署名があっても、引用の後に書いた文の「添付」は見る。
func TestAttachmentMentionAfterSignature(t *testing.T) {
	if mentionsAttachment("a\n\n-- \n添付太郎\n") || !mentionsAttachment("a\n\n-- \nS\n\nq:\n> q\n添付します\n") {
		t.Error("mentionsAttachment")
	}
}
