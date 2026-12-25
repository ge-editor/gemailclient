package gemail

import (
	"net/mail"
	"strings"

	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/contactsleaf"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// registerContactCommands はアドレス帳の Ex コマンドを登録する。
//
//   - mail-contacts [絞り込み]：アドレス帳の窓（contactsleaf）を開く。「#タグ」で絞り込み
//   - mail-contact-edit：連絡先を選び（Tab で補完）、簡単な形式で開く。アドレス帳に無い
//     「名前 <アドレス>」を入れると、作ってから開く（vCard をそのまま開くのはアドレス帳の窓の E）
//
// 登録は本文・一覧の窓（C-c C-b、mail-contact-add）、グループの挿入は作成の窓（C-c C-r、mail-insert-group）。
func registerContactCommands() {
	addGlobal(ui.Command{N: "mail-contacts", D: "gemail.cmd.contacts",
		Run: func(args []string) error {
			// ESC x は入力そのまま（「mail-contacts 山田」）を渡すので、名前を外す
			q := strings.TrimSpace(strings.Join(args, " "))
			if rest, ok := strings.CutPrefix(q, "mail-contacts"); ok && (rest == "" || rest[0] == ' ') {
				q = strings.TrimSpace(rest)
			}
			ShowContacts(q)
			return nil
		}})
	addGlobal(ui.Command{N: "mail-contact-edit", D: "gemail.cmd.contactedit",
		Run: func([]string) error { EditContact(); return nil }})
}

// ShowContacts はアドレス帳の窓を開く（あればそれに出す）。q は最初の絞り込み。
func ShowContacts(q string) {
	ui.Dispatch(contactsleaf.Name, "show", tree.ActiveOrFirstLeaf, contactsleaf.ShowRequest{Filter: q}, func(bool, error) {})
}

// contactLabel は選ぶときの「名前 <アドレス>」。
func contactLabel(c addressbook.Contact) string {
	return compose.FormatAddress(mailcore.Address{Name: c.DisplayName(), Address: c.Primary()})
}

// EditContact は連絡先を選んで、簡単な形式で開く。
func EditContact() {
	book, err := mailenv.Contacts()
	if book == nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	cs := book.All()
	labels := make([]string, len(cs))
	for i, c := range cs {
		labels[i] = contactLabel(c)
	}
	ui.AskChoice(i18n.T("gemail.contactedit.prompt"), "", labels, false, func(s string) {
		if s == "" {
			return
		}
		for i, lb := range labels {
			if s == lb {
				contactsleaf.EditForm(cs[i])
				return
			}
		}
		if m := book.Search(s); len(m) == 1 {
			contactsleaf.EditForm(m[0])
			return
		}
		a, err := mail.ParseAddress(s)
		if err != nil {
			ui.Echo(i18n.T("gemail.contactedit.notfound", "text", s))
			return
		}
		who := compose.FormatAddress(mailcore.Address{Name: a.Name, Address: a.Address})
		ui.ConfirmLong(ui.Confirmation{Full: i18n.T("gemail.contactedit.create", "who", who), Short: i18n.T("gemail.contactedit.create.short"), Details: []string{who}, Yes: func() {
			ui.AskChoice(i18n.T("gemail.contactedit.tags"), "", book.Tags(), true, func(t string) {
				c, _, err := book.Add(a.Name, a.Address, mailpreviewleaf.SplitTags(t)...)
				if err != nil {
					ui.ShowError(i18n.T("contact.op"), err)
					return
				}
				contactsleaf.Changed()
				contactsleaf.EditForm(c)
			})
		}})
	})
}
