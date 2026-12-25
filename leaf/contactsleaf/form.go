package contactsleaf

import (
	"fmt"
	"net/mail"
	"strings"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore/idn"
)

// 連絡先の簡単な形式（Enter で開く編集の形）。vCard をそのまま編集すると書式を崩しやすいので、
// 「名前: / メール: / 組織: / 電話: / タグ: / メモ:」の行で編集し、保存したときに vCard に書き戻す。
//
//	# … （# で始まる行は説明）
//	名前: 山田 太郎
//	メール: yamada@example.jp, t.yamada@example.com
//	組織: 例社
//	電話: 03-0000-0000
//	タグ: 営業部/1課, 取引先
//	メモ: 1 行目
//	  2 行目（行の頭の空白で続ける）
//
// 項目の名前は画面の言語のものを書くが、読むときはどの言語のものでも受ける（ja・en）。
// vCard のほかの項目（住所・写真など）はそのまま残す。

// field は簡単な形式の項目。
type field int

const (
	fName field = iota
	fEmail
	fOrg
	fTel
	fTags
	fNote
	nFields
)

var fieldIDs = [nFields]string{"contact.form.name", "contact.form.email", "contact.form.org", "contact.form.tel", "contact.form.tags", "contact.form.note"}

// fieldOf は項目の名前（どの言語でも、大文字・小文字を区別しない）の項目。
func fieldOf(name string) (field, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for f := field(0); f < nFields; f++ {
		for _, lang := range i18n.Langs {
			if strings.ToLower(i18n.TIn(lang, fieldIDs[f])) == name {
				return f, true
			}
		}
	}
	return 0, false
}

// FormatForm は c を簡単な形式のテキストにする。
func FormatForm(c addressbook.Contact) string {
	var b strings.Builder
	for _, l := range strings.Split(i18n.T("contact.form.help"), "\n") {
		b.WriteString("# " + l + "\n")
	}
	var emails []string
	if p := c.Primary(); p != "" {
		emails = append(emails, p)
	}
	for _, e := range c.Emails {
		if e.Address != c.Primary() {
			emails = append(emails, e.Address)
		}
	}
	name := c.Name
	if c.DisplayName() == "" {
		name = ""
	}
	vals := [nFields]string{name, strings.Join(emails, ", "), c.Org, strings.Join(c.Tel, ", "), strings.Join(c.Categories, ", "), c.Note}
	for f := field(0); f < nFields; f++ {
		v := strings.ReplaceAll(vals[f], "\n", "\n  ")
		b.WriteString(strings.TrimRight(i18n.T(fieldIDs[f])+": "+v, " ") + "\n")
	}
	return b.String()
}

// FormError は形式の誤り（Line は 0 から数えた行）。
type FormError struct {
	Line int
	Msg  string
}

func (e *FormError) Error() string { return fmt.Sprintf("%d: %s", e.Line+1, e.Msg) }

// ParseForm は簡単な形式を読み、base（編集前の連絡先）に当てはめた連絡先を返す。
func ParseForm(text string, base addressbook.Contact) (addressbook.Contact, error) {
	var vals [nFields]string
	var seen [nFields]bool
	cur := field(-1)
	emailLine := -1
	for i, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(ln, "#") || strings.TrimSpace(ln) == "" {
			continue
		}
		if ln[0] == ' ' || ln[0] == '\t' {
			if cur < 0 {
				return base, &FormError{i, i18n.T("contact.form.err.cont")}
			}
			sep := " "
			if cur == fNote {
				sep = "\n"
			}
			vals[cur] += sep + strings.TrimSpace(ln)
			continue
		}
		name, value, ok := strings.Cut(ln, ":")
		if !ok {
			name, value, ok = strings.Cut(ln, "：")
		}
		f, known := fieldOf(name)
		if !ok || !known {
			return base, &FormError{i, i18n.T("contact.form.err.field", "line", strings.TrimSpace(ln))}
		}
		if seen[f] {
			return base, &FormError{i, i18n.T("contact.form.err.twice", "field", strings.TrimSpace(name))}
		}
		seen[f], cur = true, f
		vals[f] = strings.TrimSpace(value)
		if f == fEmail {
			emailLine = i
		}
	}
	c := base
	split := func(s string) []string {
		var out []string
		for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '、' || r == ';' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	var emails []addressbook.Email
	for _, a := range split(vals[fEmail]) {
		ascii, err := idn.ASCII(a)
		if err == nil {
			var p *mail.Address
			p, err = mail.ParseAddress(ascii)
			if err == nil && (p.Name != "" || p.Address != ascii) {
				err = fmt.Errorf("%q", a)
			}
		}
		if err != nil {
			return base, &FormError{max(emailLine, 0), i18n.T("contact.form.err.address", "address", a)}
		}
		e := addressbook.Email{Address: a}
		for _, old := range base.Emails {
			if strings.EqualFold(old.Address, a) {
				e.Type = old.Type // 種類（work・home）は残す
			}
		}
		emails = append(emails, e)
	}
	if len(emails) == 0 {
		return base, &FormError{max(emailLine, 0), i18n.T("contact.form.err.noaddress")}
	}
	if len(emails) > 1 {
		emails[0].Pref = 1 // 最初のものを優先
	}
	c.Emails = emails
	c.Name = vals[fName]
	if c.Name == "" {
		c.Name = emails[0].Address
	}
	c.Org = vals[fOrg]
	c.Tel = split(vals[fTel])
	c.Categories = nil
	c.AddTags(split(vals[fTags])...)
	c.Note = vals[fNote]
	return c, nil
}
