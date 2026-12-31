package maildirleaf

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/i18n"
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

func setup(t *testing.T) (*leaftest.Env, mailcore.MailboxID) {
	e := leaftest.Setup(t, 50, 12)
	c := e.Core
	c.AddAccount("home", "自宅", "me@example.jp")
	inbox := c.AddMailbox("home", "INBOX", mailcore.UseInbox)
	c.AddMailbox("home", "Trash", mailcore.UseTrash)
	c.AddMailbox("home", "仕事", "")
	c.AddMailbox("home", "仕事/2026年", "")
	c.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "x"}}})
	return e, inbox
}

func TestShowSelectAndIDsOnly(t *testing.T) {
	e, inbox := setup(t)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "mailboxes", func() bool { return strings.Contains(e.Text(), "2026年") })
	text := e.Text()
	for _, want := range []string{"▾ 自宅", "INBOX", "Trash", "▾ 仕事", "    ", "2026年", "[メール]"} {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
	// INBOX が先頭、Trash（特別な用途）が 仕事 より前
	if strings.Index(text, "INBOX") > strings.Index(text, "Trash") || strings.Index(text, "Trash") > strings.Index(text, "仕事") {
		t.Errorf("order:\n%s", text)
	}
	// 未読数
	if !strings.Contains(e.Row(1), "1") {
		t.Errorf("unread count missing: %q", e.Row(1))
	}
	l.DispatchKey(leaftest.Key("Down"))
	l.DispatchKey(leaftest.Key("Enter"))
	reqs := e.Requests()
	if len(reqs) != 1 || reqs[0].Dest != "maillistleaf" || reqs[0].Behavior != "select-mailbox" {
		t.Fatalf("requests %+v", reqs)
	}
	// 渡すのは識別子だけ
	if r, ok := reqs[0].Data.(mailcore.ShowMailboxRequest); !ok || r != (mailcore.ShowMailboxRequest{Mailbox: inbox}) {
		t.Errorf("data %#v", reqs[0].Data)
	}
}

func TestNotBlockingUI(t *testing.T) {
	e, _ := setup(t)
	e.Core.Gate = make(chan struct{})
	l := newLeaf(t, e)
	done := make(chan struct{})
	go func() {
		l.Resume() // Core は Gate で止まっているが、UI 側はすぐ戻る
		l.Draw(context.Background())
		l.DispatchKey(leaftest.Key("Down"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UI goroutine was blocked by Core")
	}
	if !strings.Contains(e.Text(), "読み込み中") {
		t.Errorf("no loading state:\n%s", e.Text())
	}
	close(e.Core.Gate) // 通す
	e.Until(l, "loaded", func() bool { return strings.Contains(e.Text(), "INBOX") })
}

func TestOperationsAndFilter(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "loaded", func() bool { return strings.Contains(e.Text(), "2026年") })

	// 仕事 を選んで子を作る
	for l.rows[l.cur.Sel].label != "仕事" {
		l.Move(1)
	}
	e.Prompt.Answers = []string{"新規"}
	l.DispatchKey(leaftest.Key("Insert"))
	e.Until(l, "created", func() bool { return strings.Contains(e.Text(), "新規") })
	if !hasCall(e, "CreateMailbox home:仕事 新規") {
		t.Errorf("calls %v", e.Core.Calls())
	}
	// 折りたたみ
	l.DispatchKey(leaftest.Key("-"))
	if strings.Contains(e.Text(), "新規") {
		l.Draw(context.Background())
	}
	l.Draw(context.Background())
	if strings.Contains(e.Text(), "2026年") {
		t.Errorf("not collapsed:\n%s", e.Text())
	}
	l.DispatchKey(leaftest.Key("+"))
	l.Draw(context.Background())
	// 改名・購読・削除
	e.Prompt.Answers = []string{"業務"}
	l.RenameMailbox()
	e.Until(l, "renamed", func() bool { return strings.Contains(e.Text(), "業務") })
	l.ToggleSubscribed()
	e.Until(l, "unsubscribed", func() bool { return hasCall(e, "SetSubscribed home:仕事 false") })
	e.Prompt.Yes = true
	for l.rows[l.cur.Sel].label != "Trash" {
		l.Move(-1)
	}
	l.DispatchKey(leaftest.Key("Delete"))
	e.Until(l, "deleted", func() bool { return !strings.Contains(e.Text(), "Trash") })
	// INBOX は削除しない
	l.Move(-100)
	l.Move(1)
	l.DeleteMailbox()
	if !strings.Contains(e.LastEcho(), "INBOX は削除できません") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// 文字だけでは絞り込まない。f で入力に入って絞り込む
	for _, r := range "2026" {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
	if l.filter != "" || !strings.Contains(e.Text(), "INBOX") {
		t.Errorf("filtered without f:\n%s", e.Text())
	}
	l.DispatchKey(leaftest.Key("f"))
	for _, r := range "2026" {
		l.DispatchKey(leaftest.Key(string(r)))
	}
	l.Draw(context.Background())
	if strings.Contains(e.Text(), "INBOX") || !strings.Contains(e.Text(), "/2026年") {
		t.Errorf("filter:\n%s", e.Text())
	}
}

func TestEventsAndWorkspace(t *testing.T) {
	e, inbox := setup(t)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "loaded", func() bool { return strings.Contains(e.Text(), "INBOX") })
	// 件数の通知で未読数が変わる
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxStatus, Account: "home", Mailbox: inbox, Status: &mailcore.MailboxStatus{Messages: 9, Unseen: 7}})
	e.Until(l, "status", func() bool { return strings.Contains(e.Row(1), "7") })
	// メールボックスの変更で取り直す
	e.Core.AddMailbox("home", "Archive", mailcore.UseArchive)
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: "home"})
	e.Until(l, "reload", func() bool { return strings.Contains(e.Text(), "Archive") })

	l.Move(1)
	l.collapsed["m:home:仕事"] = true
	b, err := l.MarshalWorkspaceData()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	if m["selected"] != string(inbox) {
		t.Errorf("saved %s", b)
	}
	l2 := newLeaf(t, e)
	if err := l2.UnmarshalWorkspaceData(b); err != nil {
		t.Fatal(err)
	}
	// ge は選ばれていない Leaf の Resume を呼ばないことがある：最初の描画で読み込みを始める
	e.Until(l2, "restored", func() bool { _, mb := l2.Selected(); return mb != nil })
	if _, mb := l2.Selected(); mb == nil || mb.ID != inbox {
		t.Errorf("restored selection %+v", mb)
	}
	if !l2.collapsed["m:home:仕事"] {
		t.Error("collapsed state not restored")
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

func TestDefaultKeysValid(t *testing.T) {
	ui.KeyErrors = nil
	New(NewLeafType(nil), DefaultKeys)
	if len(ui.KeyErrors) > 0 {
		t.Errorf("invalid keys: %v", ui.KeyErrors)
	}
}

// 応答しないアカウントがあっても他のアカウントは表示され、接続状態は通知を受けた最新の値
// （理由と次の再接続まで）で表示される。Alt+c で今すぐ接続し直す。
func TestAccountStateDisplay(t *testing.T) {
	e := leaftest.Setup(t, 110, 12)
	c := e.Core
	c.AddAccount("home", "自宅", "me@example.jp")
	c.AddMailbox("home", "INBOX", mailcore.UseInbox)
	c.AddAccount("slow", "遅い", "me@slow.example")
	c.AddMailbox("slow", "INBOX", mailcore.UseInbox)
	slow := make(chan struct{})
	c.Slow = map[mailcore.AccountID]chan struct{}{"slow": slow}
	defer close(slow)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	old := Now
	Now = func() time.Time { return now }
	defer func() { Now = old }()

	l := newLeaf(t, e)
	l.Resume()
	// slow のメールボックスは返ってこないが、home は表示される
	e.Until(l, "home loaded", func() bool { return strings.Contains(e.Text(), "INBOX") && strings.Contains(e.Text(), "遅い") })

	refused := &mailcore.Error{Kind: mailcore.KindUnavailable, Op: "Connect",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}}
	c.SetAccountState("slow", mailcore.AccountOffline, refused, now.Add(12*time.Second))
	l.Move(1 << 30) // slow の行を選ぶとモード行に全文が出る
	for l.rows[l.cur.Sel].key != "a:slow" {
		l.Move(-1)
	}
	e.Until(l, "offline with the reason", func() bool {
		return strings.Contains(e.Text(), "オフライン 12秒後に再接続") && strings.Contains(e.Text(), "遅い：connection refused")
	})
	now = now.Add(5 * time.Second)
	e.Until(l, "countdown", func() bool { return strings.Contains(e.Text(), "オフライン 7秒後に再接続") })

	c.SetAccountState("slow", mailcore.AccountError, &mailcore.Error{Kind: mailcore.KindAuth, Err: errors.New("authentication failed")}, time.Time{})
	e.Until(l, "auth error", func() bool {
		return strings.Contains(e.Text(), "認証エラー") && strings.Contains(e.Text(), "遅い：authentication failed（Alt+c で再接続）")
	})

	l.DispatchKey(leaftest.Key("Alt+c"))
	e.Until(l, "connect", func() bool { return hasCall(e, "Connect slow") })
}

// [ui] special_names（既定）では役割のあるメールボックスを画面の言語の名前で出し、サーバーの名前でも絞り込める。
func TestSpecialNames(t *testing.T) {
	e, _ := setup(t)
	ui.SpecialNames.Store(true)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "受信箱") })
	if text := e.Text(); !strings.Contains(text, "ゴミ箱") || strings.Contains(text, "INBOX") || !strings.Contains(text, "仕事") {
		t.Errorf("screen:\n%s", text)
	}
	i18n.SetLang(i18n.English)
	t.Cleanup(func() { i18n.SetLang(i18n.Japanese) })
	for _, f := range []string{"inbox", "INBOX"} {
		l.DispatchKey(leaftest.Key("f"))
		l.DispatchKey(leaftest.Key("Ctrl+U"))
		typeText(l, f)
		l.DispatchKey(leaftest.Key("Enter"))
		l.Draw(context.Background())
		if text := e.Text(); !strings.Contains(text, "Inbox") || strings.Contains(text, "Trash") {
			t.Errorf("filter %q:\n%s", f, text)
		}
	}
}

// 作る所の案内と接続の知らせには、アカウントの id でなく名前を出す。
func TestAccountNameShown(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "mailboxes", func() bool { return strings.Contains(e.Text(), "2026年") })
	l.cur.Sel = 0 // アカウントの行
	l.CreateMailbox()
	if n := len(e.Prompt.Asked); n == 0 || !strings.Contains(e.Prompt.Asked[n-1], "自宅 の最上位") {
		t.Errorf("asked %q", e.Prompt.Asked)
	}
	l.ConnectSelected()
	if got := e.LastEcho(); got != "自宅 に接続しています…" {
		t.Errorf("echo %q", got)
	}
}
