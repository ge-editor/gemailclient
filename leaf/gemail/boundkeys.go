package gemail

import (
	"github.com/ge-editor/gemailclient/leaf/contactsleaf"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailcomposeleaf"
	"github.com/ge-editor/gemailclient/leaf/maildirleaf"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
)

// BoundKeys は窓の名前ごとの、メールの窓が割り当てるキー（keychord の書き方。続けて押すキーは空白区切り）。
// cmd/gemail/check-keys.sh が、ge が窓より先に受け取るキーと重ならないことを確かめるのに使う。
func BoundKeys() map[string][]string {
	return map[string][]string{
		maildirleaf.Name:     maildirleaf.BoundKeys(),
		maillistleaf.Name:    maillistleaf.BoundKeys(),
		mailpreviewleaf.Name: mailpreviewleaf.BoundKeys(),
		mailcomposeleaf.Name: mailcomposeleaf.BoundKeys(),
		contactsleaf.Name:    contactsleaf.BoundKeys(),
	}
}

// PromptKeys はメールの 1 行の入力欄が割り当てるキー（BoundKeys と同じ書き方）。
func PromptKeys() []string { return ui.LineEditingKeys() }
