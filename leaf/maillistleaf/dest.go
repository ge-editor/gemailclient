package maillistleaf

import (
	"context"
	"fmt"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// destItems は移動・コピーの行き先のポップアップの行。メールボックスの窓と同じ見た目：
// 頭にアカウント（▾ 名前）、その下に階層を 2 桁ずつ字下げし、子のあるものに ▾、未読数を右に揃える。
// 絞り込み（メールボックスの窓と同じ一致：パスに含む）のときは合ったものをパス（親/子）で並べる。
// アカウントの行・中間の階層・メールを置けないもの・今のメールボックスは選べない（今のものは
// 「（今のメールボックス）」を付けて残す）。boxes は ui.SortMailboxes で並べたもの。
func destItems(account string, boxes []mailcore.Mailbox, filter string, current mailcore.MailboxID) []ui.PickItem {
	type line struct {
		head, badge string
		item        ui.PickItem
	}
	f := strings.TrimSpace(filter)
	lines := []line{{head: "▾ " + account, item: ui.PickItem{Disabled: i18n.T("list.dest.account")}}}
	seen := map[string]bool{}
	for i := range boxes {
		mb := boxes[i]
		if f != "" && !ui.MatchMailbox(mb, f) {
			continue
		}
		depth, name := len(mb.Path), ui.MailboxLabel(mb)
		if f != "" {
			depth, name = 1, ui.MailboxPath(mb)
		} else {
			for d := 1; d < len(mb.Path); d++ { // 中間の階層（LIST に無い親）
				p := strings.Join(mb.Path[:d], "\x00")
				if !seen[p] {
					seen[p] = true
					lines = append(lines, line{head: strings.Repeat("  ", d) + "▾ " + mb.Path[d-1],
						item: ui.PickItem{Disabled: i18n.T("list.dest.middle")}})
				}
			}
			seen[strings.Join(mb.Path, "\x00")] = true
		}
		mark := "  "
		if f == "" && (mb.HasChildren || ui.HasChildAfter(boxes, i)) {
			mark = "▾ "
		}
		l := line{head: strings.Repeat("  ", depth) + mark + name, item: ui.PickItem{Value: mb.ID}}
		if mb.Status != nil && mb.Status.Unseen > 0 {
			l.badge = fmt.Sprintf("%d", mb.Status.Unseen)
		}
		switch {
		case mb.ID == current:
			l.head += i18n.T("list.dest.current.mark")
			l.item.Disabled = i18n.T("list.dest.current")
		case !mb.Selectable:
			l.item.Disabled = i18n.T("list.dest.noselect")
		}
		lines = append(lines, l)
	}
	w := 0
	for _, l := range lines {
		w = max(w, ui.Width(l.head))
	}
	out := make([]ui.PickItem, len(lines))
	for i, l := range lines {
		l.item.Label = l.head
		if l.badge != "" {
			l.item.Label += strings.Repeat(" ", w-ui.Width(l.head)+2) + l.badge
		}
		out[i] = l.item
	}
	return out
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
