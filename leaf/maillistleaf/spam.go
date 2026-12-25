package maillistleaf

import (
	"context"
	"fmt"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/junk"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/spam"
)

// 手元の迷惑メールのフィルタ（spam）の操作：まとめて学ばせる（mail-spam-train）、判定の理由を見る
// （mail-spam-why）。1 通ずつの学習は J（junk.go）。

// spamOff は、フィルタを使っていないときの文（使っていれば空）。
func spamOff(f *spam.Filter) string {
	_, on, err := f.Config()
	switch {
	case on:
		return ""
	case err != nil:
		return i18n.T("list.spam.bad", "error", err.Error())
	}
	return i18n.T("list.spam.off", "path", f.Path())
}

// TrainSpam は印のメール（なければ今のメールボックスの全部）を、迷惑か正常かを選んで学ばせる。
func (l *Leaf) TrainSpam() {
	var items []mailcore.Summary
	if len(l.marked) > 0 {
		items = l.targets()
	} else if l.search != "" || l.mailbox == "" {
		ui.Echo(i18n.T("list.spam.train.where"))
		return
	}
	box := l.mailbox
	op := i18n.T("list.op.spam.train")
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		if off := spamOff(env.Spam); off != "" {
			return func() { ui.Echo(off) }
		}
		if items == nil {
			if items, err = allMessages(ctx, env.Core, box); err != nil {
				return func() { l.handleErr(op, err) }
			}
		}
		if len(items) == 0 {
			return func() { ui.Echo(i18n.T("list.empty")) }
		}
		in, err := junk.InJunk(ctx, env.Core, items[0].Mailbox)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		choices := []ui.PickItem{
			{Label: i18n.T("list.spam.train.ham"), Value: false},
			{Label: i18n.T("list.spam.train.spam"), Value: true},
		}
		if in {
			choices[0], choices[1] = choices[1], choices[0]
		}
		return func() {
			ui.Pick.Pick(ui.PickRequest{
				Prompt: i18n.Tn("list.spam.train.prompt", len(items)),
				Items: func(filter string) []ui.PickItem {
					var out []ui.PickItem
					for _, c := range choices {
						if strings.Contains(strings.ToLower(c.Label), strings.ToLower(filter)) {
							out = append(out, c)
						}
					}
					return out
				},
				Done: func(it ui.PickItem) {
					l.marked = map[mailcore.MessageID]bool{}
					l.train(items, it.Value.(bool))
				},
			})
		}
	})
}

// trainable は学ばせるか：利用者が反対の答えを出したもの、フィルタが迷惑と判定したまま答えの出て
// いないもの（正常として学ばせるとき）、下書き、削除の印のあるものは飛ばす。
func trainable(s mailcore.Summary, isSpam bool) bool {
	if s.Has(mailcore.FlagDraft) || s.Has(mailcore.FlagDeleted) {
		return false
	}
	if isSpam {
		return !s.Has(mailcore.KeywordNotJunk)
	}
	return !s.Has(mailcore.KeywordJunk) && !s.Has(mailcore.KeywordAutoJunk)
}

func (l *Leaf) train(items []mailcore.Summary, isSpam bool) {
	op := i18n.T("list.op.spam.train")
	ui.Echo(i18n.Tn("list.spam.train.start", len(items)))
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		learned, same, skipped, failed := 0, 0, 0, 0
		var firstErr error
		for i, s := range items {
			if !trainable(s, isSpam) {
				skipped++
				continue
			}
			ok, err := env.Spam.LearnMessage(ctx, env.Core, s.ID, isSpam)
			switch {
			case ctx.Err() != nil:
				return func() {}
			case err != nil:
				failed++
				if firstErr == nil {
					firstErr = err
				}
			case ok:
				learned++
			default:
				same++
			}
			if (i+1)%100 == 0 {
				mailenv.Announce(i18n.T("list.spam.train.progress", "done", i+1, "count", len(items)))
			}
		}
		nspam, nham, err := env.Spam.Learned(ctx)
		if firstErr == nil {
			firstErr = err
		}
		return func() {
			if learned+same == 0 && firstErr != nil {
				l.handleErr(op, firstErr)
				return
			}
			msg := i18n.Tn("list.spam.train.done", learned, "spam", nspam, "ham", nham)
			if same+skipped > 0 {
				msg += i18n.T("list.spam.train.rest", "same", same, "skipped", skipped)
			}
			if failed > 0 {
				msg += i18n.T("list.spam.train.failed", "failed", failed, "error", firstErr.Error())
			}
			ui.Echo(msg)
		}
	})
}

// WhySpam は選んだメールを判定し、点数と効いた語を読み取り専用の窓に出す（印や置き場所は変えない）。
func (l *Leaf) WhySpam() {
	s, ok := l.current()
	if !ok {
		ui.Echo(i18n.T("list.choose.message"))
		return
	}
	op := i18n.T("list.op.spam.why")
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { l.handleErr(op, err) }
		}
		if off := spamOff(env.Spam); off != "" {
			return func() { ui.Echo(off) }
		}
		r, err := env.Spam.ExplainMessage(ctx, env.Core, s.ID)
		return func() {
			if err == nil {
				err = ui.ShowTextBeside(i18n.T("list.spam.why.title"), spamReport(s, r))
			}
			if err != nil {
				l.handleErr(op, err)
			}
		}
	})
}

// maxReportClues は理由に出す語の数。
const maxReportClues = 40

func spamReport(s mailcore.Summary, r spam.Report) string {
	var b strings.Builder
	line := func(key string, args ...any) { b.WriteString(i18n.T(key, args...) + "\n") }
	line("list.spam.why.subject", "subject", s.Envelope.Subject)
	line("list.spam.why.from", "from", fromText(s))
	b.WriteString("\n")
	line("list.spam.why.result", "class", i18n.T("list.spam.class."+r.Class.String()), "score", fmt.Sprintf("%.4f", r.Score))
	line("list.spam.why.learned", "spam", r.Spam, "ham", r.Ham, "min", r.MinMessages)
	line("list.spam.why.tokens", "tokens", r.Tokens, "used", len(r.Clues))
	b.WriteString("\n")
	if len(r.Clues) == 0 {
		line("list.spam.why.none")
		return b.String()
	}
	line("list.spam.why.head")
	for i, c := range r.Clues {
		if i == maxReportClues {
			line("list.spam.why.more", "count", len(r.Clues)-i)
			break
		}
		fmt.Fprintf(&b, "  %.4f  %5d  %5d  %s\n", c.P, c.Spam, c.Ham, c.Token)
	}
	b.WriteString("\n")
	line("list.spam.why.legend")
	return b.String()
}
