package maildirleaf

import (
	"context"
	"slices"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
)

// MoveMailbox は選んだメールボックスを、子ごと別のメールボックスの下か最上位へ移す。移動先は同じ
// アカウントの中からポップアップで選ぶ（ほかのアカウントへは移せない）。
func (l *Leaf) MoveMailbox() {
	acct, sel := l.Selected()
	if sel == nil {
		ui.Echo(i18n.T("dir.choose.mailbox"))
		return
	}
	if sel.Use == mailcore.UseInbox {
		ui.Echo(i18n.T("dir.inbox.nomove"))
		return
	}
	mb := *sel
	name := string(acct)
	if a := l.account(acct); a != nil && a.DisplayName != "" {
		name = a.DisplayName
	}
	boxes := slices.Clone(l.boxes[acct]) // 購読のみなどの表示にかかわらず全部
	ui.SortMailboxes(boxes)
	ui.Pick.Pick(ui.PickRequest{
		Prompt: i18n.T("dir.move.prompt", "name", ui.MailboxPath(mb)),
		Items:  func(f string) []ui.PickItem { return moveItems(name, boxes, f, mb) },
		Done: func(it ui.PickItem) {
			to := it.Value.(mailcore.MailboxID)
			var parent []string
			for _, b := range boxes {
				if b.ID == to {
					parent = b.Path
				}
			}
			if mb.Use == mailcore.UseNone {
				l.moveTo(mb, to, parent)
				return
			}
			// ゴミ箱・送信済みなどは名前で役割が決まるサーバーがあり、移すと使われなくなることがある
			ui.ConfirmLong(ui.Confirmation{
				Full:    i18n.T("dir.move.special", "name", ui.MailboxLabel(mb)),
				Short:   i18n.T("dir.move.special.short"),
				Details: []string{i18n.T("dir.move.special", "name", ui.MailboxLabel(mb))},
				Yes:     func() { l.moveTo(mb, to, parent) },
			})
		},
	})
}

// moveItems は移動先の行。アカウントの行は最上位。自分とその下、今の親、同じ名前の子があるところは選べない。
func moveItems(account string, boxes []mailcore.Mailbox, filter string, mb mailcore.Mailbox) []ui.PickItem {
	parent := mb.Path[:len(mb.Path)-1]
	taken := map[string]bool{} // 同じ名前の子がある親
	for _, b := range boxes {
		if b.ID != mb.ID && len(b.Path) > 0 && b.Name() == mb.Name() {
			taken[strings.Join(b.Path[:len(b.Path)-1], "\x00")] = true
		}
	}
	at := func(path []string) (mark, disabled string) {
		switch {
		case slices.Equal(path, parent):
			return i18n.T("dir.move.current.mark"), i18n.T("dir.move.current")
		case len(path) >= len(mb.Path) && slices.Equal(path[:len(mb.Path)], mb.Path):
			return "", i18n.T("dir.move.self")
		case taken[strings.Join(path, "\x00")]:
			return "", i18n.T("dir.move.exists", "name", mb.Name())
		}
		return "", ""
	}
	mark, disabled := at(nil)
	if mark == "" {
		mark = i18n.T("dir.move.top.mark")
	}
	if strings.TrimSpace(filter) != "" {
		// 絞り込んで Enter を押したときに、合ったものでなく最上位へ移さない
		disabled = i18n.T("dir.move.top.filtered")
	}
	top := ui.PickItem{Label: account + mark, Disabled: disabled, Value: mailcore.MailboxID("")}
	return ui.MailboxItems(top, boxes, filter, i18n.T("dir.move.middle"),
		func(b mailcore.Mailbox) (string, string) { return at(b.Path) })
}

// moveTo は mb を to（階層は parent。空なら最上位）の下へ移し、移した先を開いて見えるようにする。
func (l *Leaf) moveTo(mb mailcore.Mailbox, to mailcore.MailboxID, parent []string) {
	op := i18n.T("dir.op.move")
	l.Go(func(ctx context.Context) func() {
		env, err := mailenv.Wait(ctx)
		if err == nil {
			err = env.Core.MoveMailbox(ctx, mb.ID, to)
		}
		rulesMsg := ""
		if err == nil {
			rulesMsg = followRules(env, mb, append(slices.Clone(parent), mb.Name()))
		}
		return func() {
			if err != nil {
				ui.ShowError(op, err)
				l.Reload()
				return
			}
			msg := i18n.T("dir.moved.top", "name", mb.Name())
			if len(parent) > 0 {
				msg = i18n.T("dir.moved", "name", mb.Name(), "parent", strings.Join(parent, "/"))
			}
			msg += rulesMsg
			ui.Echo(msg)
			l.reveal(mb.Account, parent)
			l.Reload()
		}
	})
}

// followRules は振り分けの規則（rules.toml）の移動先を、mb を to に移したのに合わせて書き換え、結果の
// 文（何もしなければ空）を返す。書き換えないと、次に合ったメールで元の場所にまた作られる。
func followRules(env *mailenv.Env, mb mailcore.Mailbox, to []string) string {
	accts := env.SameStore[mb.Account]
	if len(accts) == 0 {
		accts = []string{string(mb.Account)}
	}
	res, err := rules.Relocate(env.RulesPath, accts, mb.Path, to)
	if err != nil {
		return i18n.T("dir.moved.rules.failed", "error", err.Error())
	}
	msg := ""
	if res.Changed > 0 {
		msg += i18n.Tn("dir.moved.rules", res.Changed)
	}
	if res.Shared > 0 {
		msg += i18n.Tn("dir.moved.rules.shared", res.Shared)
	}
	return msg
}

// reveal は path までの階層を開く。
func (l *Leaf) reveal(acct mailcore.AccountID, path []string) {
	delete(l.collapsed, "a:"+string(acct))
	for d := 1; d <= len(path); d++ {
		delete(l.collapsed, "p:"+string(acct)+":"+strings.Join(path[:d], "\x00"))
	}
	for _, b := range l.boxes[acct] {
		if len(b.Path) <= len(path) && slices.Equal(b.Path, path[:len(b.Path)]) {
			delete(l.collapsed, "m:"+string(b.ID))
		}
	}
}
