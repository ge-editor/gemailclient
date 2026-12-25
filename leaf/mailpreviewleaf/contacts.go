package mailpreviewleaf

import (
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/contactui"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

// contactCandidates は登録の候補（contactui.Candidates）。
func contactCandidates(env mailcore.Envelope) []mailcore.Address { return contactui.Candidates(env) }

// SplitTags は「a, b、c」をタグに分ける（contactui.SplitTags）。
func SplitTags(s string) []string { return contactui.SplitTags(s) }

// AddContact（C-c C-b、mail-contact-add）は、このメールの差出人・宛先をアドレス帳に登録する。
// アドレスが 2 つ以上あれば選ばせ（Tab で補完、既定は差出人）、新しい連絡先なら名前を、
// それからタグ（グループ。, 区切り、Tab で補完）を聞く。もう登録してあればタグを足すだけ。
func (l *Leaf) AddContact() {
	if l.msg == nil {
		ui.Echo(i18n.T("contact.choose.message"))
		return
	}
	contactui.Add(l.msg.Summary.Envelope)
}
