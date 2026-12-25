package mailcomposeleaf

import (
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// sendCheck は送信前の確認の内容。
type sendCheck struct {
	Removed  []string // 重複して除いたアドレス（"x@y（Cc）"）
	External []string // From と違うドメインの宛先
	NoAttach bool     // 本文に「添付」とあるのに添付が無い
	NoSubj   bool     // 件名が無い
	// ExampleFrom は差出人が例示用のドメイン（example.jp など。設定の address が見本のまま）。
	ExampleFrom bool
	// UnknownFrom は差出人のアドレスがどのアカウントにも無いとき、送るのに使うアカウントの名前（あれば空）。
	UnknownFrom string
}

// dedupe は To・Cc・Bcc の重複するアドレス（大文字・小文字を区別しない）を、最初の 1 つを
// 残して除く。除いたものを返す。
func dedupe(d *mailcore.Draft) []string {
	seen := map[string]bool{}
	var removed []string
	pass := func(list []mailcore.Address, field string) []mailcore.Address {
		var out []mailcore.Address
		for _, a := range list {
			k := strings.ToLower(strings.TrimSpace(a.Address))
			if seen[k] {
				removed = append(removed, i18n.T("compose.removed.item", "address", a.Address, "field", field))
				continue
			}
			seen[k] = true
			out = append(out, a)
		}
		return out
	}
	d.To = pass(d.To, "To")
	d.Cc = pass(d.Cc, "Cc")
	d.Bcc = pass(d.Bcc, "Bcc")
	return removed
}

func domainOf(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 {
		return strings.ToLower(strings.TrimSpace(addr[i+1:]))
	}
	return ""
}

// sameOrg は 2 つのドメインが同じか、一方が他方のサブドメインなら true。
func sameOrg(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// attachWords は本文にあれば添付を確かめる言葉（小文字で比べる）。
var attachWords = []string{"添付", "attach", "同封"}

// mentionsAttachment は本文（引用の行を除く）に添付のことが書いてあれば true。
func mentionsAttachment(body string) bool {
	sig := false
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, ">") {
			sig = false // 署名の後に引用があれば、その間や後に書いた文は見る
			continue
		}
		if t == "--" {
			sig = true
		}
		if sig {
			continue // 署名は見ない
		}
		low := strings.ToLower(t)
		for _, w := range attachWords {
			if strings.Contains(low, w) {
				return true
			}
		}
	}
	return false
}

// check は送信前の確認をする（d の重複は除く）。
func check(d *mailcore.Draft) sendCheck {
	c := sendCheck{Removed: dedupe(d), NoSubj: strings.TrimSpace(d.Subject) == ""}
	if from := domainOf(d.From.Address); from != "" {
		for _, list := range [][]mailcore.Address{d.To, d.Cc, d.Bcc} {
			for _, a := range list {
				if dom := domainOf(a.Address); dom != "" && !sameOrg(dom, from) {
					c.External = append(c.External, a.Address)
				}
			}
		}
	}
	c.NoAttach = len(d.Attachments) == 0 && mentionsAttachment(d.Body)
	c.ExampleFrom = mailcore.IsExampleAddress(d.From.Address)
	return c
}

// unknownFrom は d の差出人のアドレスがどのアカウントにも無ければ、送るのに使うアカウント（d.Account）の
// 表示名（無ければ ID）を返す。アカウントが分からないとき（accounts が空）は確かめない。
func unknownFrom(accounts []mailcore.Account, d mailcore.Draft) string {
	if len(accounts) == 0 {
		return ""
	}
	if _, ok := compose.AccountByAddress(accounts, d.From.Address, d.Account); ok {
		return ""
	}
	for _, a := range accounts {
		if a.ID == d.Account && a.DisplayName != "" {
			return a.DisplayName
		}
	}
	return string(d.Account)
}

// recipientsLine は宛先の一覧（"To: a, b / Cc: c"）。欄ごとに max 件を超えると「他 N 件」。
func recipientsLine(d mailcore.Draft, max int) string {
	var parts []string
	for _, f := range []struct {
		name string
		list []mailcore.Address
	}{{"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		if len(f.list) == 0 {
			continue
		}
		var as []string
		for _, a := range f.list {
			as = append(as, a.Address)
		}
		parts = append(parts, f.name+": "+strings.Join(firstN(as, max), ", "))
	}
	return strings.Join(parts, " / ")
}

// confirmPrompt は送信の確認の文（ミニバッファで y/n）。ミニバッファは 1 行で、長いと後ろが
// 切れるので、問いと件数を先に、宛先の一覧と注意を後に置く。
func confirmPrompt(d mailcore.Draft, c sendCheck) string {
	n := len(d.To) + len(d.Cc) + len(d.Bcc)
	s := i18n.Tn("compose.confirm", n, "recipients", recipientsLine(d, 3))
	warn := warnings(d, c)
	if len(warn) > 0 {
		s += " " + i18n.T("compose.warn", "warnings", strings.Join(warn, i18n.T("key.sep")))
	}
	return s + " "
}

// sendConfirmation は送信の確認。窓の幅に収まらなければ、件数と注意の数だけを問いにし、
// 宛先の全部と注意をポップアップの内訳に出す（注意が端で切れて見えなくならないように）。
func sendConfirmation(d mailcore.Draft, c sendCheck, yes func()) ui.Confirmation {
	n := len(d.To) + len(d.Cc) + len(d.Bcc)
	warn := warnings(d, c)
	short := i18n.Tn("compose.confirm.short", n)
	if len(warn) > 0 {
		short = i18n.Tn("compose.confirm.short.warn", n, "warnings", len(warn))
	}
	var details []string
	for _, w := range warn {
		details = append(details, i18n.T("compose.warn", "warnings", w))
	}
	for _, f := range []struct {
		name string
		list []mailcore.Address
	}{{"To", d.To}, {"Cc", d.Cc}, {"Bcc", d.Bcc}} {
		for _, a := range f.list {
			details = append(details, f.name+": "+compose.FormatAddress(a))
		}
	}
	return ui.Confirmation{Full: confirmPrompt(d, c), Short: short, Details: details, Yes: yes}
}

// warnings は送信の前に知らせる注意。
func warnings(d mailcore.Draft, c sendCheck) []string {
	var warn []string
	if c.ExampleFrom {
		warn = append(warn, i18n.T("compose.warn.examplefrom", "address", d.From.Address))
	}
	if c.UnknownFrom != "" {
		warn = append(warn, i18n.T("compose.warn.unknownfrom", "address", d.From.Address, "account", c.UnknownFrom))
	}
	if c.NoSubj {
		warn = append(warn, i18n.T("compose.warn.nosubject"))
	}
	if c.NoAttach {
		warn = append(warn, i18n.T("compose.warn.noattach"))
	}
	if len(c.External) > 0 {
		warn = append(warn, i18n.Tn("compose.warn.external", len(c.External), "domains", strings.Join(firstN(c.External, 3), ", ")))
	}
	if len(c.Removed) > 0 {
		warn = append(warn, i18n.T("compose.warn.dedupe", "list", strings.Join(c.Removed, ", ")))
	}
	return warn
}

func firstN(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(append([]string(nil), s[:n]...), i18n.Tn("compose.more", len(s)-n))
}
