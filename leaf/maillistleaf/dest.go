package maillistleaf

import (
	"context"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// destItems は移動・コピーの行き先のポップアップの行（ui.MailboxItems）。アカウントの行・中間の階層・
// メールを置けないもの・今のメールボックスは選べない（今のものは「（今のメールボックス）」を付けて残す）。
func destItems(account string, boxes []mailcore.Mailbox, filter string, current mailcore.MailboxID) []ui.PickItem {
	return ui.MailboxItems(ui.PickItem{Label: account, Disabled: i18n.T("list.dest.account")}, boxes, filter, i18n.T("list.dest.middle"),
		func(mb mailcore.Mailbox) (mark, disabled string) {
			switch {
			case mb.ID == current:
				return i18n.T("list.dest.current.mark"), i18n.T("list.dest.current")
			case !mb.Selectable:
				return "", i18n.T("list.dest.noselect")
			}
			return "", ""
		})
}

// Transfer は印のメール（なければ選んだメール）を移動・コピーする。行き先は同じアカウントの
// メールボックスをポップアップで絞り込んで選ぶ（ほかのアカウントへの移動は Core が扱わない）。
func (l *Leaf) Transfer(copy bool) {
	t := l.targets()
	if len(t) == 0 {
		return
	}
	verb := "move"
	if copy {
		verb = "copy"
	}
	list := ids(t)
	from := t[0].Mailbox
	current := from // 全部が同じメールボックスのときだけ、そこを選べなくする（検索結果は混ざることがある）
	for _, s := range t {
		if s.Mailbox != from {
			current = ""
		}
	}
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var (
			boxes []mailcore.Mailbox
			name  string
		)
		if err == nil {
			var mb mailcore.Mailbox
			if mb, err = env.Core.Mailbox(ctx, from); err == nil {
				boxes, err = env.Core.Mailboxes(ctx, mb.Account, mailcore.MailboxListOptions{WithStatus: true})
				name = string(mb.Account)
				if accts, aerr := env.Core.Accounts(ctx); aerr == nil {
					for _, a := range accts {
						if a.ID == mb.Account && a.DisplayName != "" {
							name = a.DisplayName
						}
					}
				}
			}
		}
		return func() {
			if err != nil {
				ui.ShowError(i18n.T("list.dest.op."+verb), err)
				return
			}
			ui.SortMailboxes(boxes)
			ui.Pick.Pick(ui.PickRequest{
				Prompt: i18n.Tn("list.dest.prompt."+verb, len(list)),
				Items:  func(f string) []ui.PickItem { return destItems(name, boxes, f, current) },
				Done: func(it ui.PickItem) {
					to := it.Value.(mailcore.MailboxID)
					path := to
					for _, b := range boxes {
						if b.ID == to {
							path = mailcore.MailboxID(ui.MailboxPath(b))
						}
					}
					l.marked = map[mailcore.MessageID]bool{}
					change := l.changeMoving
					if copy {
						change = l.change
					}
					change(i18n.T("list.verb."+verb), func(ctx context.Context, c mailcore.Core) error {
						var err error
						if copy {
							_, err = c.Copy(ctx, list, to)
						} else {
							_, err = c.Move(ctx, list, to)
						}
						return err
					}, i18n.Tn(map[string]string{"move": "list.moved", "copy": "list.copied"}[verb], len(list), "path", string(path)))
				},
			})
		}
	})
}
