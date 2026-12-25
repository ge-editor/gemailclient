package mailcomposeleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/editorleaf"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// From の行の補完：アカウントのアドレスを候補に出し、選ぶと差出人を置き換える。
func TestFromCompletion(t *testing.T) {
	testBook(t)
	var got *editorleaf.CompletionRequest
	editorleaf.SetLanguageService(WrapLanguageService(nil))
	editorleaf.SetCompletionPicker(func(req editorleaf.CompletionRequest) { got = &req })
	t.Cleanup(func() { editorleaf.SetLanguageService(nil); editorleaf.SetCompletionPicker(nil) })

	e, _, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	labels := func() string {
		if got == nil {
			return ""
		}
		var s []string
		for _, it := range got.Items {
			s = append(s, it.Label)
		}
		return strings.Join(s, "|")
	}

	// アカウントが 2 つ：F3 でもう一方に替わる。カーソルは行のどこでもよい
	r := row(l, "From:")
	for _, col := range []int{0, 8, len(l.Lines()[r])} {
		l.GotoLine(r, col)
		l.DispatchKey(leaftest.Key("F3"))
		if line := l.Lines()[r]; line != "From: 会社 <taro@company.example>" || got != nil {
			t.Fatalf("col %d: %q (picker %v)", col, line, got != nil)
		}
		edit(t, l, "From: 会社 <taro@company.example>\n", "From: 私 <me@example.jp>\n")
	}

	// 3 つ以上：今の差出人を除いて全部を出す。一覧は直前の単語で絞られるので、どれもそれを含む
	e.Core.AddAccount("club", "同好会", "me@club.example")
	l.GotoLine(r, len("From: 私 <me@example.jp"))
	l.Complete()
	if labels() != "会社 <taro@company.example>|同好会 <me@club.example>" || got.Prefix != "jp" {
		t.Fatalf("items %q", labels())
	}
	for _, it := range got.Items {
		if !strings.Contains(it.Filter, got.Prefix) {
			t.Errorf("%q would be hidden by the prefix %q", it.Filter, got.Prefix)
		}
	}
	got.Accept(got.Items[1])
	if line := l.Lines()[r]; line != "From: 同好会 <me@club.example>" {
		t.Errorf("From after choosing: %q", line)
	}

	// 書きかけ：合うものだけ（アカウントの表示名でも）。空・合うものが無ければ全部
	for _, c := range []struct{ typed, want string }{
		{"me", "自宅 <me@example.jp>|同好会 <me@club.example>"},
		{"", "自宅 <me@example.jp>|会社 <taro@company.example>|同好会 <me@club.example>"},
		{"nobody@else.example", "自宅 <me@example.jp>|会社 <taro@company.example>|同好会 <me@club.example>"},
	} {
		text := l.Lines()[r]
		edit(t, l, text+"\n", "From: "+c.typed+"\n")
		l.GotoLine(r, len("From: "+c.typed))
		got = nil
		l.Complete()
		if labels() != c.want {
			t.Errorf("%q: items %q", c.typed, labels())
		}
	}
	edit(t, l, "From: nobody@else.example\n", "From:会社\n")
	l.GotoLine(r, len("From:会社"))
	l.Complete()
	if line := l.Lines()[r]; line != "From: 会社 <taro@company.example>" {
		t.Errorf("by the account name: %q", line)
	}

	// 「@」で自動で出る。アカウントに合わなければ出さない
	edit(t, l, "From: 会社 <taro@company.example>\n", "From: me\n")
	l.GotoLine(r, len("From: me"))
	got = nil
	l.DispatchKey(leaftest.Key("@"))
	if got == nil || !got.Auto || labels() != "自宅 <me@example.jp>|同好会 <me@club.example>" {
		t.Errorf("after '@': %q", labels())
	}
	edit(t, l, "From: me@\n", "From: other\n")
	l.GotoLine(r, len("From: other"))
	got = nil
	l.DispatchKey(leaftest.Key("@"))
	if got != nil {
		t.Errorf("after 'other@': %q", labels())
	}
}

// 送信・下書きの保存のアカウントは、窓が覚えている一覧が古くても、今の設定で From から決める。
func TestSendAccountFollowsFrom(t *testing.T) {
	e, fc, _, l := setup(t)
	home, work := &fakeSender{}, &fakeSender{}
	e.Env.Senders["home"], e.Env.Senders["work"] = home, work
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	e.Until(l, "reply draft", func() bool { return l.ready })
	edit(t, l, "From: me@example.jp\n", "From: Taro@Company.Example\n")
	l.accounts = nil // 復元した下書きを開いた直後
	l.SaveDraft()
	e.Until(l, "saved", func() bool { return l.meta.Draft != "" && !l.saving })
	fc.mu.Lock()
	d := fc.saved[l.meta.Draft]
	fc.mu.Unlock()
	if d.Account != "work" {
		t.Errorf("draft saved to %s", d.Account)
	}
	e.Prompt.Yes = true
	l.Send()
	e.Until(l, "submitted", func() bool { return l.job != nil })
	if len(home.submitted) != 0 || len(work.submitted) != 1 || work.submitted[0].Account != "work" {
		t.Errorf("home %d work %d", len(home.submitted), len(work.submitted))
	}
}

// 2 つのアカウントが同じアドレスなら、下書きのアカウントのまま。
func TestSameAddressKeepsAccount(t *testing.T) {
	accts := []mailcore.Account{{ID: "a", Address: mailcore.Address{Address: "x@example.jp"}}, {ID: "b", Address: mailcore.Address{Address: "x@example.jp"}}}
	d, herr := parseDraft("From: x@example.jp\n\n", meta{Account: "b"}, accts, false)
	if herr != nil || d.Account != "b" {
		t.Errorf("account %s %v", d.Account, herr)
	}
}

// From がどのアカウントにも無いアドレスなら、送信の確認で注意する（いいえ なら送らない）。
func TestUnknownFromWarning(t *testing.T) {
	e, _, fs, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	e.Until(l, "reply draft", func() bool { return l.ready })
	send := func() string {
		n := len(e.Prompt.Asked)
		l.Send()
		if len(e.Prompt.Asked) == n {
			t.Fatalf("no confirmation (echo %q)", e.LastEcho())
		}
		return e.Prompt.Asked[len(e.Prompt.Asked)-1]
	}
	if p := send(); strings.Contains(p, "どのアカウントにも") {
		t.Errorf("warned about an account address: %q", p)
	}
	edit(t, l, "From: me@example.jp\n", "From: Taro@Company.Example\n")
	if p := send(); strings.Contains(p, "どのアカウントにも") {
		t.Errorf("warned about another account: %q", p)
	}
	edit(t, l, "From: Taro@Company.Example\n", "From: mee@home.arpa\n")
	d, _ := l.parse(true)
	c := check(&d)
	c.UnknownFrom = unknownFrom(l.accounts, d)
	if w := strings.Join(warnings(d, c), "/"); !strings.Contains(w, "差出人 mee@home.arpa はどのアカウントにも無い（自宅 の SMTP で送る）") {
		t.Errorf("warnings %q", w)
	}
	if p := send(); !strings.Contains(p, "注意") {
		t.Errorf("prompt %q", p)
	}
	if len(fs.submitted) != 0 {
		t.Error("submitted without a yes")
	}
}
