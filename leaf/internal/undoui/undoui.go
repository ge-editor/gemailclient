// Package undoui はメールを動かした操作を元に戻す操作（一覧の窓の z・C-/ と本文の窓の C-/ で共通）。
package undoui

import (
	"context"
	"errors"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/undo"
)

// Undo は最後の操作を元に戻し、結果をエコー行に出す。run は Leaf の Go。
func Undo(run func(func(context.Context) func())) {
	op := i18n.T("undo.op")
	run(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err != nil {
			return func() { ui.ShowError(op, err) }
		}
		res, err := mailenv.Moves.Undo(ctx, env.Core, env.Spam)
		if errors.Is(err, undo.ErrNothing) {
			return func() { ui.Echo(i18n.T("undo.nothing")) }
		}
		if err != nil {
			return func() { ui.ShowError(op, err) }
		}
		text := message(ctx, env.Core, res)
		return func() { ui.Echo(text) }
	})
}

// message は結果の文。
func message(ctx context.Context, c mailcore.Core, res undo.Result) string {
	var s string
	switch {
	case res.Restored > 0 && len(res.To) == 1:
		path := ""
		if mb, err := c.Mailbox(ctx, res.To[0]); err == nil {
			path = ui.MailboxPath(mb)
		}
		s = i18n.Tn("undo.done.to", res.Restored, "op", res.Label, "path", path)
	case res.Restored > 0:
		s = i18n.Tn("undo.done", res.Restored, "op", res.Label)
	default:
		s = i18n.T("undo.none", "op", res.Label)
	}
	if res.Unlearned > 0 {
		s += i18n.T("undo.unlearned")
	}
	if res.Gone > 0 {
		s += i18n.Tn("undo.gone", res.Gone)
	}
	if res.Missing > 0 {
		s += i18n.Tn("undo.missing", res.Missing)
	}
	if res.Failed > 0 {
		s += i18n.Tn("undo.failed", res.Failed, "error", ui.ErrorText(res.Label, res.Err))
		if res.Again {
			s += i18n.T("undo.again")
		}
	}
	if res.LearnErr != nil {
		s += i18n.T("undo.learn.failed", "error", res.LearnErr.Error())
	}
	return s
}
