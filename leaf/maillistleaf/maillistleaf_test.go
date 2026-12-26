package maillistleaf

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func newLeaf(t *testing.T, e *leaftest.Env) *Leaf {
	l := New(NewLeafType(nil), DefaultKeys)
	w, h := e.Screen.Size()
	l.Resize(screen.Rect{Width: w, Height: h})
	l.Active(true)
	t.Cleanup(func() { l.WillClose(); l.Run.Wait() }) // 残った処理が終わってから ui の差し替えを戻す
	return l
}

func mail(subject, from string, day int, flags ...mailcore.Flag) *fakecore.Mail {
	return &fakecore.Mail{Summary: mailcore.Summary{
		Envelope:     mailcore.Envelope{Subject: subject, From: []mailcore.Address{{Name: from, Address: "x@example.jp"}}, Date: time.Date(2026, 12, day, 9, 0, 0, 0, time.Local)},
		Flags:        flags,
		InternalDate: time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC),
		Size:         1500,
	}, Text: "本文 " + subject}
}

func setup(t *testing.T) (*leaftest.Env, mailcore.MailboxID, mailcore.MailboxID) {
	Now = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	t.Cleanup(func() { Now = time.Now })
	e := leaftest.Setup(t, 80, 12)
	e.Core.AddAccount("home", "自宅", "me@example.jp")
	inbox := e.Core.AddMailbox("home", "INBOX", mailcore.UseInbox)
	arch := e.Core.AddMailbox("home", "Archive/2026", "")
	e.Core.AddMail(inbox, mail("会議のお知らせ", "山田", 10, mailcore.FlagSeen))
	m := mail("見積書", "佐藤", 12)
	m.Summary.HasAttachments = true
	e.Core.AddMail(inbox, m)
	e.Core.AddMail(inbox, mail("下書きのメモ", "自分", 13, mailcore.FlagDraft, mailcore.FlagSeen))
	return e, inbox, arch
}

// HTML の印：H は HTML だけ、h はテキスト版もある、空白はテキストだけ。
func TestListHTMLMark(t *testing.T) {
	e, inbox, _ := setup(t)
	add := func(subject string, day int, text, html, att bool, flags ...mailcore.Flag) {
		m := mail(subject, "店", day, flags...)
		m.Summary.HasText, m.Summary.HasHTML, m.Summary.HasAttachments = text, html, att
		e.Core.AddMail(inbox, m)
	}
	add("html-only", 14, false, true, false)
	add("both", 15, true, true, true)
	add("text-only", 16, true, false, false)
	add("deleted", 17, false, true, true, mailcore.FlagFlagged, mailcore.FlagDeleted)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "html-only") })
	for subject, want := range map[string]string{
		"html-only": " N  H 12/14 09:00", "both": " N @h 12/15 09:00", "text-only": " N    12/16 09:00", "deleted": " N!@HD12/17 09:00",
	} {
		found := false
		for _, row := range strings.Split(e.Text(), "\n") {
			found = found || strings.HasPrefix(row, want) && strings.Contains(row, subject)
		}
		if !found {
			t.Errorf("no row %q %q:\n%s", want, subject, e.Text())
		}
	}
}

func TestListShowAndIDsOnly(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	text := e.Text()
	for _, want := range []string{"home: INBOX", " N @  12/12", "佐藤", "見積書", "12/12 09:00", "1.5K", "[一覧] 到着順", "1/3"} {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
	// 到着順の新しい順: 下書き、見積書、会議
	if !(strings.Index(text, "下書き") < strings.Index(text, "見積書") && strings.Index(text, "見積書") < strings.Index(text, "会議")) {
		t.Errorf("order:\n%s", text)
	}
	l.DispatchKey(leaftest.Key("Down")) // 見積書
	l.DispatchKey(leaftest.Key("Enter"))
	reqs := e.Requests()
	if len(reqs) != 1 || reqs[0].Dest != "mailpreviewleaf" || reqs[0].Behavior != "show-message" {
		t.Fatalf("requests %+v", reqs)
	}
	if r, ok := reqs[0].Data.(mailcore.ShowMessageRequest); !ok || !strings.HasSuffix(string(r.Message), "#2") {
		t.Errorf("data %#v", reqs[0].Data)
	}
	// 下書きは mailcomposeleaf で開く
	l.Move(-1)
	l.Open()
	reqs = e.Requests()
	if r, ok := reqs[1].Data.(mailcore.ComposeRequest); !ok || reqs[1].Dest != "mailcomposeleaf" || r.Draft == "" {
		t.Errorf("draft open %+v", reqs[1])
	}
}

func TestPagingSortAndFilter(t *testing.T) {
	old := PageSize
	PageSize = 5
	t.Cleanup(func() { PageSize = old })
	e, inbox, _ := setup(t)
	for i := 0; i < 20; i++ {
		e.Core.AddMail(inbox, mail(fmt.Sprintf("通知 %02d", i), "bot", 1, mailcore.FlagSeen))
	}
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "first page", func() bool { return len(l.items) == 5 })
	if l.total != 23 || !strings.Contains(e.Text(), "（5 件読込済）") {
		t.Errorf("total %d\n%s", l.total, e.Text())
	}
	for i := 0; i < 12; i++ {
		l.DispatchKey(leaftest.Key("Down"))
		l.Draw(context.Background())
	}
	e.Until(l, "more pages", func() bool { return len(l.items) >= 15 })
	if !hasCall(e, "List home:INBOX 5+5") {
		t.Errorf("calls %v", e.Core.Calls())
	}
	// 件名順
	l.CycleSort()
	l.CycleSort()
	l.CycleSort() // 件名順
	e.Until(l, "sorted", func() bool { return strings.Contains(e.Text(), "件名順") && len(l.items) > 0 && !l.loading })
	// 絞り込みは読んである行だけ（f で入力に入る）
	l.DispatchKey(leaftest.Key("f"))
	for _, r := range "通知 1" {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
	v := l.visible()
	if len(v) == 0 {
		t.Error("filter matched nothing")
	}
	for _, s := range v {
		if !strings.Contains(s.Envelope.Subject, "通知 1") {
			t.Errorf("filter %+v", s.Envelope.Subject)
		}
	}
	if !strings.Contains(e.Text(), "絞り込み: 通知 1") {
		t.Errorf("mode line:\n%s", e.Text())
	}
	l.ClearFilter()
}

func TestOperationsAndEvents(t *testing.T) {
	e, inbox, arch := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	l.Move(1) // 見積書（未読）
	id := l.Current()
	l.ToggleSeen()
	e.Until(l, "seen", func() bool {
		s, _ := l.current()
		return s.ID == id && s.Has(mailcore.FlagSeen)
	})
	l.ToggleFlagged()
	e.Until(l, "flagged", func() bool { return hasCallPrefix(e, "SetFlags ["+string(id)+"] +[\\Flagged]") })
	// 移動（行き先をポップアップで選ぶ）
	l.Transfer(false)
	choose(t, e, l, "2026", "Archive/2026")
	e.Until(l, "moved", func() bool { return !strings.Contains(e.Text(), "見積書") })
	if !hasCallPrefix(e, "Move ["+string(id)+"] "+string(arch)) {
		t.Errorf("calls %v", e.Core.Calls())
	}
	// 印を付けて複数削除（確かめる）
	l.Move(-10)
	l.ToggleMark()
	l.ToggleMark()
	if len(l.marked) != 2 {
		t.Fatalf("marked %v", l.marked)
	}
	e.Prompt.Yes = true
	l.DispatchKey(leaftest.Key("d"))
	e.Until(l, "deleted", func() bool { return len(l.items) == 0 })
	// 追加の通知で取り直す
	e.Core.AddMail(inbox, mail("新着", "鈴木", 18))
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMessagesAdded, Mailbox: inbox})
	e.Until(l, "added", func() bool {
		return strings.Contains(e.Text(), "新着") && strings.Contains(e.Text(), "12:00") == false
	})
	// KindStale では取り直す
	n := len(e.Core.Calls())
	l.handleErr("x", &mailcore.Error{Kind: mailcore.KindStale})
	e.Until(l, "reload on stale", func() bool { return len(e.Core.Calls()) > n && !l.loading })
}

func TestSearchAndBack(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	e.Prompt.Answers = []string{"会議"}
	l.Search(false)
	e.Until(l, "search", func() bool { return strings.Contains(e.Text(), "検索: 会議") && len(l.items) == 1 })
	if !hasCallPrefix(e, "Search [home:INBOX] \"会議\"") {
		t.Errorf("calls %v", e.Core.Calls())
	}
	l.Back()
	e.Until(l, "back", func() bool { return len(l.items) == 3 })
	if !hasCall(e, "CloseSearch 会議") {
		t.Errorf("search not closed: %v", e.Core.Calls())
	}
}

func TestNotBlockingAndWorkspace(t *testing.T) {
	e, inbox, _ := setup(t)
	e.Core.Gate = make(chan struct{})
	l := newLeaf(t, e)
	done := make(chan struct{})
	go func() {
		l.ShowMailbox(inbox)
		l.Draw(context.Background())
		l.DispatchKey(leaftest.Key("Down"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UI goroutine was blocked by Core")
	}
	close(e.Core.Gate)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	l.Move(1)
	l.CycleSort()
	e.Until(l, "resorted", func() bool { return len(l.items) == 3 && !l.loading })
	b, err := l.MarshalWorkspaceData()
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	json.Unmarshal(b, &d)
	if d["mailbox"] != string(inbox) || d["sort"] != float64(mailcore.SortDate) {
		t.Errorf("saved %s", b)
	}
	sel := l.Current()
	l2 := newLeaf(t, e)
	if err := l2.UnmarshalWorkspaceData(b); err != nil {
		t.Fatal(err)
	}
	// ge は選ばれていない Leaf の Resume を呼ばないことがある：最初の描画で読み込みを始める
	e.Until(l2, "restored", func() bool { return len(l2.items) == 3 })
	if l2.Current() != sel || l2.sortKey != mailcore.SortDate || !l2.desc {
		t.Errorf("restored %s sort %v", l2.Current(), l2.sortKey)
	}
}

func hasCall(e *leaftest.Env, c string) bool {
	for _, x := range e.Core.Calls() {
		if x == c {
			return true
		}
	}
	return false
}

func hasCallPrefix(e *leaftest.Env, c string) bool {
	for _, x := range e.Core.Calls() {
		if strings.HasPrefix(x, c) {
			return true
		}
	}
	return false
}

func TestDefaultKeysValid(t *testing.T) {
	ui.KeyErrors = nil
	New(NewLeafType(nil), DefaultKeys)
	if len(ui.KeyErrors) > 0 {
		t.Errorf("invalid keys: %v", ui.KeyErrors)
	}
}

// 前回の画面の記録のアカウントが設定に無い（id を変えた）ときは、エラーでなく選ぶよう促し、記録からも消す。
func TestRestoreMissingAccount(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	if err := l.UnmarshalWorkspaceData(json.RawMessage(`{"mailbox":"gone:INBOX","selected":"gone:INBOX#1.12","sort":1}`)); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "forgotten", func() bool { return l.mailbox == "" && !l.loading })
	l.Draw(context.Background())
	if l.loadErr != nil {
		t.Errorf("error shown: %v", l.loadErr)
	}
	if b, _ := l.MarshalWorkspaceData(); strings.Contains(string(b), "gone") {
		t.Errorf("saved %s", b)
	}
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })

	// アカウントはあってメールボックスだけ無いときは、今までどおりエラー
	l2 := newLeaf(t, e)
	l2.UnmarshalWorkspaceData(json.RawMessage(`{"mailbox":"home:none"}`))
	e.Until(l2, "error", func() bool { return l2.loadErr != nil })
}
