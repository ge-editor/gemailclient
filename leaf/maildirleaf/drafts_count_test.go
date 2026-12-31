package maildirleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

func rowOf(e *leaftest.Env, name string) string {
	for _, r := range strings.Split(e.Text(), "\n") {
		if strings.Contains(r, name) {
			return strings.TrimRight(r, " ")
		}
	}
	return ""
}

func seenMail() *fakecore.Mail {
	return &fakecore.Mail{Summary: mailcore.Summary{Flags: []mailcore.Flag{mailcore.FlagSeen, mailcore.FlagDraft}}}
}

// 下書きには既読でも総数を出す。0 なら出さず、アカウントの未読の合計には混ぜない。
func TestDraftsTotal(t *testing.T) {
	e, _ := setup(t)
	drafts := e.Core.AddMailbox("home", "Drafts", mailcore.UseDrafts)
	e.Core.AddMail(drafts, seenMail())
	e.Core.AddMail(drafts, seenMail())
	l := newLeaf(t, e)
	e.Until(l, "total", func() bool { return strings.HasSuffix(rowOf(e, "Drafts"), " 2") })
	status := func(n int) {
		e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxStatus, Account: "home", Mailbox: drafts, Status: &mailcore.MailboxStatus{Messages: n}})
	}
	status(3)
	e.Until(l, "saved", func() bool { return strings.HasSuffix(rowOf(e, "Drafts"), " 3") })
	l.collapsed["a:home"] = true
	l.rebuild()
	e.Until(l, "account total", func() bool { return strings.HasSuffix(rowOf(e, "自宅"), " (1)") }) // INBOX の 1 通だけ
	l.collapsed["a:home"] = false
	status(0)
	e.Until(l, "empty", func() bool { return strings.HasSuffix(rowOf(e, "Drafts"), "Drafts") })
}

// 同じ Maildir を使う隠したアカウントで下書きが増えたら、窓のアカウントの総数も変わる。
func TestDraftsTotalSharedAccount(t *testing.T) {
	e, _ := setup(t)
	shown := e.Core.AddMailbox("home", "Drafts", mailcore.UseDrafts)
	e.Core.AddAccount("work", "会社", "taro@company.co.jp")
	hidden := e.Core.AddMailbox("work", "Drafts", mailcore.UseDrafts)
	e.Env.HiddenAccounts = map[mailcore.AccountID]bool{"work": true}
	e.Env.SharedMailboxes = map[mailcore.AccountID]mailcore.AccountID{"work": "home"}
	l := newLeaf(t, e)
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "2026年") && !l.loading })
	e.Core.AddMail(shown, seenMail()) // 中身は共通だが、home には通知が届かない
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMailboxStatus, Account: "work", Mailbox: hidden, Status: &mailcore.MailboxStatus{Messages: 1}})
	e.Until(l, "shared", func() bool { return strings.HasSuffix(rowOf(e, "Drafts"), " 1") })
}
