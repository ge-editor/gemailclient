package maillistleaf

import (
	"context"
	"fmt"

	"github.com/ge-editor/gemailclient/dedupe"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Dedupe（mail-dedupe）は重複したメールを 1 通を残して削除する：印があれば印を付けたものの中、無ければ
// 表示しているメールボックスの全部の中で探し、件数を見せて、y で削除する。
func (l *Leaf) Dedupe() { l.dedupe(false) }

// DedupeAccount（mail-dedupe-account）は、アカウントのメールボックスを 1 つずつ Dedupe と同じように調べ、
// まとめて削除する。別のメールボックスにある写しは重複とみなさない。ゴミ箱（消すと戻せない）と下書きは除く。
func (l *Leaf) DedupeAccount() { l.dedupe(true) }

func (l *Leaf) dedupe(account bool) {
	if l.search != "" {
		ui.Echo(i18n.T("list.dedupe.search"))
		return
	}
	if l.mailbox == "" {
		ui.Echo(i18n.T("list.choose.mailbox.first"))
		return
	}
	box := l.mailbox
	var marked []mailcore.Summary
	if !account && len(l.marked) > 0 {
		marked = l.targets()
	}
	op := i18n.T("list.op.dedupe")
	ui.Echo(i18n.T("list.dedupe.checking"))
	l.Go(func(ctx context.Context) func() {
		var plan dedupe.Plan
		var details []string
		inTrash := false
		env, err := mailenv.Wait(ctx)
		if err == nil {
			var mb mailcore.Mailbox
			mb, err = env.Core.Mailbox(ctx, box)
			switch {
			case err != nil:
			case account:
				plan, details, err = findInAccount(ctx, env.Core, mb.Account)
			default:
				inTrash = mb.Use == mailcore.UseTrash
				items := marked
				if items == nil {
					items, err = allMessages(ctx, env.Core, box)
				}
				if err == nil {
					plan, err = dedupe.Find(ctx, env.Core, mb, items)
				}
			}
		}
		return func() {
			if err != nil {
				l.handleErr(op, err)
				return
			}
			n := plan.Count()
			if n == 0 {
				ui.Echo(i18n.Tn("list.dedupe.none", plan.Checked))
				return
			}
			if v := plan.Variants(); v > 0 {
				details = append([]string{i18n.Tn("list.dedupe.variants", v)}, details...)
			}
			key := "list.dedupe.confirm"
			if inTrash {
				key = "list.dedupe.confirm.trash"
			}
			ui.ConfirmLong(ui.Confirmation{
				Full:    i18n.Tn(key, n, "checked", plan.Checked, "detail", detailText(details)),
				Short:   i18n.Tn(key+".short", n, "checked", plan.Checked),
				Details: details,
				Yes:     func() { l.applyDedupe(op, plan) },
			})
		}
	})
}

// detailText は内訳を問いの文に入れる形にする（無ければ空）。
func detailText(details []string) string {
	s := ""
	for _, d := range details {
		s += i18n.T("list.dedupe.detail", "text", d)
	}
	return s
}

// findInAccount はアカウントのメールボックスを 1 つずつ調べる。details は重複のあったメールボックスと数。
func findInAccount(ctx context.Context, c mailcore.Core, a mailcore.AccountID) (dedupe.Plan, []string, error) {
	var plan dedupe.Plan
	var details []string
	boxes, err := c.Mailboxes(ctx, a, mailcore.MailboxListOptions{})
	if err != nil {
		return plan, nil, err
	}
	for _, mb := range boxes {
		if !mb.Selectable || mb.Use == mailcore.UseTrash || mb.Use == mailcore.UseDrafts {
			continue
		}
		items, err := allMessages(ctx, c, mb.ID)
		if err != nil {
			return plan, nil, err
		}
		p, err := dedupe.Find(ctx, c, mb, items)
		if err != nil {
			return plan, nil, err
		}
		if n := p.Count(); n > 0 {
			details = append(details, fmt.Sprintf("%s %d", ui.MailboxPath(mb), n))
		}
		plan.Add(p)
	}
	return plan, details, nil
}

func (l *Leaf) applyDedupe(op string, plan dedupe.Plan) {
	l.marked = map[mailcore.MessageID]bool{}
	rec := mailenv.Moves.Begin(op)
	l.Go(func(ctx context.Context) func() {
		defer rec.End()
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		res := dedupe.Apply(ctx, rec.Core(env.Core), plan)
		return func() {
			key := "list.dedupe.done"
			if res.Gone > 0 || res.Deleted == 0 {
				key = "list.dedupe.done.gone"
			}
			text := i18n.Tn(key, res.Deleted)
			if res.Skipped > 0 {
				text += i18n.Tn("list.dedupe.skipped", res.Skipped)
			}
			if res.Failed > 0 {
				text += i18n.Tn("list.dedupe.failed", res.Failed, "error", ui.ErrorText(op, res.Err))
				l.Reload()
			}
			ui.Echo(text)
		}
	})
}
