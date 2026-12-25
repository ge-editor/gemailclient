package maillistleaf

import (
	"context"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/junk"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// ToggleJunk は印のメール（なければ選んだメール）を迷惑メールに指定する。1 通目が迷惑メールの
// メールボックスにあれば、指定を解除して受信箱に戻す。1 通目がほかのメールボックスにあって、フィルタの
// 迷惑の印（一覧の J）が付いていれば、解除して印を外す（junk.Mark は動かさない）。
func (l *Leaf) ToggleJunk() {
	t := l.targets()
	if len(t) == 0 {
		return
	}
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		var in bool
		if err == nil {
			in, err = junk.InJunk(ctx, env.Core, t[0].Mailbox)
		}
		return func() {
			if err != nil {
				l.handleErr(i18n.T("list.op.junk"), err)
				return
			}
			l.markJunk(t, !in && !t[0].Has(mailcore.KeywordAutoJunk))
		}
	})
}

// MarkJunk は印のメール（なければ選んだメール）を迷惑メールに指定する（spam）・指定を解除する。
func (l *Leaf) MarkJunk(spam bool) { l.markJunk(l.targets(), spam) }

// markJunk は t を迷惑メールに指定する・解除する。複数なら確かめる。
func (l *Leaf) markJunk(t []mailcore.Summary, spam bool) {
	if len(t) == 0 {
		return
	}
	op, msg := "list.op.junk", "list.junk.on"
	if !spam {
		op, msg = "list.op.notjunk", "list.junk.off"
	}
	do := func() {
		l.marked = map[mailcore.MessageID]bool{}
		rec := mailenv.Moves.Begin(i18n.T(op))
		l.Go(func(ctx context.Context) func() {
			defer rec.End()
			env, err := mailenv.Wait(ctx)
			var res junk.Result
			if err == nil {
				res, err = junk.Mark(ctx, rec.Core(env.Core), t, spam, env.Spam)
				rec.Learned(res.Lessons)
			}
			path := ""
			if err == nil && res.To != "" {
				if mb, e := env.Core.Mailbox(ctx, res.To); e == nil {
					path = ui.MailboxPath(mb)
				}
			}
			return func() {
				if err != nil {
					l.handleErr(i18n.T(op), err)
					return
				}
				text := i18n.Tn(msg+".stay", len(t))
				if path != "" {
					text = i18n.Tn(msg, len(t), "path", path)
				}
				switch {
				case res.LearnErr != nil:
					text += i18n.T("list.junk.learn.failed", "error", res.LearnErr.Error())
				case res.Learned > 0:
					text += i18n.T("list.junk.learned")
				}
				ui.Echo(text)
			}
		})
	}
	if len(t) == 1 {
		do()
		return
	}
	ui.Prompt.Confirm(i18n.Tn(msg+".confirm", len(t)), do)
}
