package maildirleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 設定の更新の案内を一覧の上とエコー行に出し、見本のままの注意をアカウントの行とモード行に出す。
// Core を作り直したら、新しい Core で読み直す。
func TestNoticeWarningsAndReload(t *testing.T) {
	e := leaftest.Setup(t, 90, 14)
	e.Core.AddAccount("home", "自宅", "me@example.jp")
	e.Core.AddMailbox("home", "INBOX", mailcore.UseInbox)
	e.Core.AddMailbox("home", "2026年", "")
	ui.SetKeyHints(true)
	defer ui.SetKeyHints(false)
	e.Env.Warnings = map[mailcore.AccountID][]string{"home": {"address が見本のまま（me@example.jp）"}}
	l := newLeaf(t, e)
	l.Resume()
	e.Until(l, "mailboxes", func() bool { return strings.Contains(e.Text(), "2026年") })
	if r := e.Row(0); !strings.Contains(r, "自宅") || !strings.HasSuffix(strings.TrimRight(r, " "), "注意 1 件") {
		t.Errorf("account row %q", r)
	}
	if ml := e.Text(); !strings.Contains(ml, "自宅の注意：address が見本のまま（me@example.jp）") {
		t.Errorf("mode line lacks the warning:\n%s", ml)
	}

	const notice = "設定が変わりました（ESC x mail-reload-config で読み直し）"
	mailenv.SetNotice(notice)
	defer mailenv.SetNotice("")
	e.Until(l, "notice", func() bool { return strings.Contains(e.Row(0), notice) })
	if h := e.Row(13); !strings.HasPrefix(h, " ESC x mail-reload-config 設定を読み直す") {
		t.Errorf("hint row %q", h)
	}
	if !strings.Contains(e.Row(1), "自宅") || e.LastEcho() != notice {
		t.Errorf("row1 %q echo %q", e.Row(1), e.LastEcho())
	}

	// 狭い窓では 2 行に分ける
	l.Resize(screen.Rect{Width: 30, Height: 14})
	e.Until(l, "narrow notice", func() bool { return strings.HasPrefix(e.Row(1), " ESC x mail-reload-config") })
	if strings.TrimSpace(e.Row(0)[:30]) != "設定が変わりました" {
		t.Errorf("narrow row0 %q", e.Row(0))
	}
	l.Resize(screen.Rect{Width: 90, Height: 14})

	// Core を作り直す（別の Core に別のアカウント）。案内を消し、結果をエコー行に出す
	c2 := fakecore.New()
	c2.AddAccount("work", "会社", "taro@company.co.jp")
	c2.AddMailbox("work", "INBOX", mailcore.UseInbox)
	if err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) {
		n := *old
		n.Core, n.Warnings = c2, nil
		return &n, true, nil
	}); err != nil {
		t.Fatal(err)
	}
	mailenv.SetNotice("")
	mailenv.Announce("設定を読み直しました")
	e.Until(l, "new core", func() bool { return strings.Contains(e.Text(), "会社") && !strings.Contains(e.Text(), "自宅") })
	if strings.Contains(e.Text(), notice) || strings.Contains(e.Text(), "注意") {
		t.Errorf("notice or warning remains:\n%s", e.Text())
	}
	e.Until(l, "echo", func() bool { return e.LastEcho() == "設定を読み直しました" })
	// 新しい Core の変更通知を受ける
	c2.AddMailbox("work", "新しい箱", "")
	c2.Emit(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: "work"})
	e.Until(l, "event from the new core", func() bool { return strings.Contains(e.Text(), "新しい箱") })
}
