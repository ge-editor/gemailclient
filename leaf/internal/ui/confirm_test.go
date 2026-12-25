package ui

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/i18n"
)

// 狭い窓（幅 40）でも、短い問いはミニバッファに、内訳はポップアップの 1 行ずつに切れずに収まる。
// 幅 80 でふつうの長さの問いはそのまま y/n で聞く。
func TestConfirmFitsNarrow(t *testing.T) {
	defer i18n.SetLang(i18n.Current())
	shorts := []struct {
		key  string
		args []any
	}{
		{"list.rules.confirm.short", []any{"checked", 1234}},
		{"compose.confirm.short", nil},
		{"compose.confirm.short.warn", []any{"warnings", 5}},
		{"compose.addcontacts.confirm.short", nil},
		{"contacts.delete.confirm.short", nil},
		{"dir.delete.confirm.short.n", nil},
	}
	plain := []string{"dir.delete.confirm.short", "preview.overwrite.short", "preview.open.risky.short",
		"gemail.contactedit.create.short", "compose.retry.ask.force.short"}
	for _, lang := range []i18n.Lang{i18n.Japanese, i18n.English} {
		i18n.SetLang(lang)
		for _, w := range []int{40, 80} {
			for _, s := range shorts {
				q := i18n.Tn(s.key, 123, s.args...)
				if !ConfirmFits(q, w) || ShortPrompt(q, w) != q {
					t.Errorf("%s w=%d: %q (width %d) does not fit", lang, w, q, Width(q))
				}
			}
			for _, k := range plain {
				if q := i18n.T(k); !ConfirmFits(q, w) {
					t.Errorf("%s w=%d: %q (width %d) does not fit", lang, w, q, Width(q))
				}
			}
		}
		c := Confirmation{
			Full:  i18n.Tn("list.rules.confirm", 15, "checked", 120, "detail", "仕事/請求 9, ML/dev 3, 取引先/株式会社サンプル商事/見積もり 2, 個人 1"),
			Short: i18n.Tn("list.rules.confirm.short", 15, "checked", 120),
			Details: []string{"仕事/請求 9", "ML/dev 3", "取引先/株式会社サンプル商事/見積もり/2026年度/第4四半期 2",
				"/home/user/ダウンロード/とても/長い/パスの/名前の/添付ファイル.pdf"},
		}
		if ConfirmFits(c.Full, 40) {
			t.Fatalf("%s: long question fits in 40?", lang)
		}
		for _, w := range []int{40, 80} {
			items := ConfirmItems(c, w)
			if len(items) < 3 || items[0].Disabled != "" || items[1].Disabled != "" || items[2].Disabled == "" {
				t.Fatalf("%s w=%d: items %+v", lang, w, items)
			}
			var all strings.Builder
			for _, it := range items {
				if Width(it.Label) > PopupLabelWidth(w) {
					t.Errorf("%s w=%d: popup line %q too wide (%d)", lang, w, it.Label, Width(it.Label))
				}
				all.WriteString(strings.TrimSpace(it.Label))
			}
			// 折り返しても内訳の文字は全部ある
			for _, d := range c.Details {
				if !strings.Contains(all.String(), d) {
					t.Errorf("%s w=%d: detail %q lost", lang, w, d)
				}
			}
		}
	}
	if !ConfirmFits("3 通のうち 1 通を振り分けますか（仕事/請求 1, フラグなど 1 通）? ", 80) {
		t.Error("an ordinary question should stay a y/n question at width 80")
	}
}

func TestTruncateAndFitEcho(t *testing.T) {
	if got := Truncate("あいうえおかきくけこ", 9); !strings.HasPrefix(got, "あいう") || !strings.HasSuffix(got, "…") || Width(got) > 9 {
		t.Errorf("truncate %q", got)
	}
	if got := Truncate("abc", 5); got != "abc" {
		t.Errorf("short %q", got)
	}
	if got := FitEcho("とても長い文です。とても長い文です。", "短い文", 20); got != "短い文" {
		t.Errorf("fit %q", got)
	}
}
