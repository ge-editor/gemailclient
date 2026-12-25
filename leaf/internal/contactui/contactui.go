// Package contactui はアドレス帳への登録の操作（本文の窓の C-c C-b と一覧の窓の C-c C-b で共通）。
package contactui

import (
	"net/mail"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// Candidates は登録の候補：差出人・Reply-To・宛先・Cc のアドレス（同じものは 1 つ）。
func Candidates(env mailcore.Envelope) []mailcore.Address {
	var out []mailcore.Address
	seen := map[string]bool{}
	for _, list := range [][]mailcore.Address{env.From, env.ReplyTo, env.To, env.Cc} {
		for _, a := range list {
			k := strings.ToLower(strings.TrimSpace(a.Address))
			if k == "" || !strings.Contains(k, "@") || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}

// SplitTags は「a, b、c」をタグに分ける（, と 、 で区切る）。
func SplitTags(s string) []string {
	var out []string
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '、' }) {
		if t = strings.Trim(strings.TrimSpace(t), "/"); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Add は、メール（env）の差出人・宛先をアドレス帳に登録する。
// アドレスが 2 つ以上あれば選ばせ（Tab で補完、既定は差出人）、新しい連絡先なら名前を、
// それからタグ（グループ。, 区切り、Tab で補完）を聞く。もう登録してあればタグを足すだけ。
func Add(env mailcore.Envelope) {
	cands := Candidates(env)
	if len(cands) == 0 {
		ui.Echo(i18n.T("contact.none"))
		return
	}
	if len(cands) == 1 {
		addContact(cands[0])
		return
	}
	labels := make([]string, len(cands))
	for i, a := range cands {
		labels[i] = compose.FormatAddress(a)
	}
	ui.AskChoice(i18n.T("contact.prompt.address"), labels[0], labels, false, func(s string) {
		if s == "" {
			return
		}
		for i, lb := range labels {
			if s == lb {
				addContact(cands[i])
				return
			}
		}
		a, err := mail.ParseAddress(s)
		if err != nil {
			ui.Echo(i18n.T("contact.notaddress", "text", s))
			return
		}
		addContact(mailcore.Address{Name: a.Name, Address: a.Address})
	})
}

func addContact(a mailcore.Address) {
	book, err := mailenv.Contacts()
	if book == nil {
		ui.ShowError(i18n.T("contact.op"), err)
		return
	}
	if err != nil {
		ui.ShowError(i18n.T("contact.op.skipped"), err)
	}
	tags := book.Tags()
	askTags := func(name string, existing []string) {
		prompt := i18n.T("contact.prompt.tags")
		if existing != nil {
			prompt = i18n.T("contact.prompt.moretags", "tags", strings.Join(existing, ", "))
		}
		ui.AskChoice(prompt, "", tags, true, func(s string) {
			c, created, err := book.Add(name, a.Address, SplitTags(s)...)
			if err != nil {
				ui.ShowError(i18n.T("contact.op"), err)
				return
			}
			mailenv.ContactsChanged()
			what := "contact.added"
			if !created {
				what = "contact.updated"
			}
			msg := i18n.T(what, "who", compose.FormatAddress(mailcore.Address{Name: c.Name, Address: a.Address}))
			if len(c.Categories) > 0 {
				msg += i18n.T("contact.tags", "tags", strings.Join(c.Categories, ", "))
			}
			ui.Echo(msg)
		})
	}
	if c, ok := book.Find(a.Address); ok {
		existing := c.Categories
		if existing == nil {
			existing = []string{}
		}
		askTags(c.Name, existing)
		return
	}
	name := strings.TrimSpace(a.Name)
	ui.Prompt.Ask(i18n.T("contact.prompt.name"), name, func(s string) {
		if s == "" {
			s = name
		}
		askTags(s, nil)
	})
}
