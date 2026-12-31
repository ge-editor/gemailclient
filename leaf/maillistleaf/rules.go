package maillistleaf

import (
	"context"

	"github.com/ge-editor/gemailclient/autosort"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// ApplyRules（R、mail-apply-rules）は振り分けの規則（rules.toml）を今あるメールに当てる：印があれば印を付けたもの、
// 無ければ表示しているメールボックスの全部。何通をどこへ動かすかを見せて、y で動かす。
func (l *Leaf) ApplyRules() {
	if l.search != "" {
		ui.Echo(i18n.T("list.rules.search"))
		return
	}
	if l.mailbox == "" {
		return
	}
	box := l.mailbox
	var marked []mailcore.Summary
	if len(l.marked) > 0 {
		marked = l.targets()
	}
	op := i18n.T("list.op.rules")
	ui.Echo(i18n.T("list.rules.checking"))
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		if env.Rules == nil {
			return func() { ui.Echo(i18n.T("list.rules.none", "path", env.RulesPath)) }
		}
		r, rerr := env.Rules()
		if r.Len() == 0 {
			return func() {
				if rerr != nil {
					l.handleErr(op, rerr)
					return
				}
				ui.Echo(i18n.T("list.rules.none", "path", env.RulesPath))
			}
		}
		mb, err := env.Core.Mailbox(ctx, box)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		items := marked
		if items == nil {
			items, err = allMessages(ctx, env.Core, box)
			if err != nil {
				return func() { l.handleErr(op, err) }
			}
		}
		plan, err := autosort.MakePlan(ctx, env.Core, r, mb.Account, items)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		return func() {
			if rerr != nil {
				ui.Echo(i18n.T("autosort.rules.bad", "error", rerr.Error()))
			}
			if len(plan.Items) == 0 {
				ui.Echo(i18n.Tn("list.rules.nomatch", plan.Checked))
				return
			}
			sum := plan.Summarize()
			ui.ConfirmLong(ui.Confirmation{
				Full:    i18n.Tn("list.rules.confirm", len(plan.Items), "checked", plan.Checked, "detail", sum.Detail()),
				Short:   i18n.Tn("list.rules.confirm.short", len(plan.Items), "checked", plan.Checked),
				Details: rulesDetails(sum),
				Yes: func() {
					l.marked = map[mailcore.MessageID]bool{}
					rec := mailenv.Moves.Begin(op)
					l.Go(func(ctx context.Context) func() {
						defer rec.End()
						env, err := mailenv.Wait(ctx)
						if err != nil {
							return func() { l.handleErr(op, err) }
						}
						res := autosort.Apply(ctx, rec.Core(env.Core), plan)
						name := mailenv.AccountName(ctx, env.Core, mb.Account)
						return func() { ui.Echo(ResultText(name, plan, res, i18n.T("autosort.existing"))) }
					})
				}})
		}
	})
}

// allMessages はメールボックスの全部のメール（到着順）。
func allMessages(ctx context.Context, c mailcore.Core, box mailcore.MailboxID) ([]mailcore.Summary, error) {
	return allWith(ctx, c, box, mailcore.ListQuery{Sort: mailcore.SortArrival})
}

// allWith は q の並び・絞り込みで全部のメール。
func allWith(ctx context.Context, c mailcore.Core, box mailcore.MailboxID, q mailcore.ListQuery) ([]mailcore.Summary, error) {
	var out []mailcore.Summary
	q.Limit = 500
	for off := 0; ; {
		q.Offset = off
		p, err := c.List(ctx, box, q)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Items...)
		off += len(p.Items)
		if len(p.Items) == 0 || off >= p.Total {
			return out, nil
		}
	}
}

// rulesDetails は確かめるポップアップの内訳：行き先ごとの数と、既読・フラグ・キーワードを変える数。
func rulesDetails(s autosort.Summary) []string {
	out := s.MoveList()
	if n := s.FlagCount(); n > 0 {
		out = append(out, i18n.Tn("list.rules.flags", n))
	}
	return out
}

// ResultText は振り分けの結果の文を、エコー行の幅に収める（収まらなければ行き先を「ほか N か所」にまとめ、
// それでも長ければ末尾を …。1 通ずつの行き先は gemail.log にある）。
func ResultText(account string, p autosort.Plan, r autosort.Result, what string) string {
	w := ui.EchoWidth() - 1
	return ui.Truncate(autosort.MessageWithin(account, p, r, what, w, ui.Width), w)
}
