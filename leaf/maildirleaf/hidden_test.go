package maildirleaf

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// setHidden は設定を読み直したときと同じ道で、隠すアカウントを変える（Core はそのまま）。
func setHidden(t *testing.T, ids ...mailcore.AccountID) {
	t.Helper()
	if err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) {
		n := *old
		n.HiddenAccounts = map[mailcore.AccountID]bool{}
		for _, id := range ids {
			n.HiddenAccounts[id] = true
		}
		return &n, false, nil
	}); err != nil {
		t.Fatal(err)
	}
}

// hide_mailboxes のアカウントは窓に出さない。読み直しで出し入れでき、Core の通知でも戻らない。
func TestHiddenAccount(t *testing.T) {
	e, _ := setup(t)
	e.Core.AddAccount("work", "会社", "taro@company.co.jp")
	workInbox := e.Core.AddMailbox("work", "INBOX", mailcore.UseInbox)
	e.Core.AddMailbox("work", "見積", "")
	e.Env.HiddenAccounts = map[mailcore.AccountID]bool{"home": true}
	l := newLeaf(t, e)
	// 前回の画面の選択が、隠したアカウントのメールボックス
	b, _ := json.Marshal(workspaceData{Selected: "home:none"})
	if err := l.UnmarshalWorkspaceData(b); err != nil {
		t.Fatal(err)
	}
	l.Resume()
	e.Until(l, "work", func() bool { return strings.Contains(e.Text(), "見積") })
	if strings.Contains(e.Text(), "自宅") || strings.Contains(e.Text(), "2026年") {
		t.Errorf("hidden account shown:\n%s", e.Text())
	}
	if accts, _ := e.Core.Accounts(context.Background()); len(accts) != 2 {
		t.Errorf("core accounts %d", len(accts))
	}
	// 隠したアカウントの通知
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventAccountState, Account: "home"})
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: "home"})
	e.Core.AddMailbox("work", "新しい箱", "")
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: "work"})
	e.Until(l, "event", func() bool { return strings.Contains(e.Text(), "新しい箱") })
	if strings.Contains(e.Text(), "自宅") {
		t.Errorf("hidden account came back:\n%s", e.Text())
	}

	// 表示に戻す
	setHidden(t)
	e.Until(l, "home shown", func() bool { return strings.Contains(e.Text(), "2026年") })

	// 選んでいるアカウントを隠すと先頭の行に移る（同じ行番号の別のメールボックスを開かない）
	for i, r := range l.rows {
		if r.box != nil && r.account == "home" {
			l.cur.Sel = i
		}
	}
	setHidden(t, "home")
	e.Until(l, "home hidden", func() bool { return !strings.Contains(e.Text(), "自宅") })
	if r, ok := l.current(); !ok || r.box != nil || r.account != "work" {
		t.Errorf("selected %+v", r)
	}
	l.DispatchKey(leaftest.Key("Down"))
	if _, mb := l.Selected(); mb == nil || mb.ID != workInbox {
		t.Errorf("after Down: %+v", mb)
	}

	// 全部を隠す
	setHidden(t, "home", "work")
	e.Until(l, "all hidden", func() bool { return strings.Contains(e.Text(), "全部のアカウントが hide_mailboxes です") })
	for _, k := range []string{"Down", "Enter", "Alt+c", "Right"} { // 行が無くても落ちない
		l.DispatchKey(leaftest.Key(k))
		l.Draw(context.Background())
	}
	setHidden(t)
	e.Until(l, "back", func() bool { return strings.Contains(e.Text(), "自宅") && strings.Contains(e.Text(), "会社") })
}
