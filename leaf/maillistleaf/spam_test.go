package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/internal/spamtest"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// mail-spam-train：迷惑か正常かを選んで、メールボックスの全部を学ばせる。下書きと、フィルタが迷惑とした
// ものは正常として学ばせない。
func TestTrainSpam(t *testing.T) {
	e, inbox, _ := setup(t)
	for i, f := range []mailcore.Flag{mailcore.KeywordMaybeJunk, mailcore.KeywordAutoJunk} {
		m := mail("印", "鈴木", 14+i, f, mailcore.FlagSeen)
		m.Raw = spamtest.Ham(i)
		e.Core.AddMail(inbox, m)
	}
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 5 })
	// 一覧の印：迷惑と判定したものは J、不明は ?
	if a, b := e.Row(1), e.Row(2); !strings.HasPrefix(a, "     J") || !strings.HasPrefix(b, "     ?") {
		t.Errorf("rows %q %q", a, b)
	}

	// 使っていないとき
	l.TrainSpam()
	e.Until(l, "off", func() bool { return strings.Contains(e.LastEcho(), "使っていません") })
	l.WhySpam()
	l.Run.Wait()
	if e.Picker.Last() != nil {
		t.Error("asked without the filter")
	}

	e.Env.Spam = spamtest.New(t, "", 0)
	l.TrainSpam()
	e.Until(l, "picker", func() bool { return e.Picker.Last() != nil })
	if got := e.Picker.Labels(""); len(got) != 2 || got[0] != "正常なメールとして学ばせる" {
		t.Fatalf("choices %q", got)
	}
	if err := e.Picker.Choose("", "正常"); err != nil {
		t.Fatal(err)
	}
	// 会議のお知らせと見積書は同じ原文（"raw"）なので 1 通と数える
	e.Until(l, "trained", func() bool { return strings.Contains(e.LastEcho(), "合計 迷惑 0・正常 2") })
	if s := e.LastEcho(); !strings.Contains(s, "2 通を新しく学びました") || !strings.Contains(s, "学習済み 1・対象外 2") {
		t.Errorf("echo %q", s)
	}
}

// J は学ばせ、結果の文でも知らせる。mail-spam-why は点数と効いた語を見せる。
func TestSpamJunkAndWhy(t *testing.T) {
	e, inbox, _ := setup(t)
	e.Core.AddMailbox("home", "Junk", mailcore.UseJunk)
	m := mail("winner", "x", 15, mailcore.KeywordMaybeJunk)
	m.Raw = spamtest.Spam(100)
	e.Core.AddMail(inbox, m)
	e.Env.Spam = spamtest.New(t, "min_messages = 5\n", 5)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 4 })
	s, _ := l.current()
	r, err := e.Env.Spam.ExplainMessage(t.Context(), e.Core, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := spamReport(s, r)
	for _, want := range []string{"件名: winner", "判定: 迷惑メール　点数 1.0000", "迷惑 5 通・正常 5 通", "b:無料", "u:prize.home.arpa"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	l.DispatchKey(leaftest.Key("J"))
	e.Until(l, "junk", func() bool { return len(l.items) == 3 && strings.Contains(e.LastEcho(), "学習しました") })
	if a, _, err := e.Env.Spam.Learned(t.Context()); a != 6 || err != nil {
		t.Errorf("learned %d %v", a, err)
	}
}
