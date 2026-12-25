package i18n

import (
	"sort"
	"strings"
	"testing"
	"time"
)

// 全部の言語に全部の ID があり、{名前} が揃っている（#one は en のような複数形のある言語だけ）。
func TestCatalogsMatch(t *testing.T) {
	ids := map[string]bool{}
	for _, c := range catalogs {
		for id := range c {
			ids[strings.TrimSuffix(id, "#one")] = true
		}
	}
	for l, c := range catalogs {
		for id := range ids {
			if _, ok := c[id]; !ok {
				t.Errorf("%s: no %q", l, id)
			}
		}
	}
	for id := range ids {
		want := names(ja[id])
		for l, c := range catalogs {
			for _, k := range []string{id, id + "#one"} {
				s, ok := c[k]
				if !ok {
					continue
				}
				if got := names(s); got != want {
					t.Errorf("%s %s: placeholders %q, ja has %q", l, k, got, want)
				}
			}
		}
	}
}

func names(s string) string {
	p := placeholders(s)
	sort.Strings(p)
	return strings.Join(p, ",")
}

func TestT(t *testing.T) {
	defer SetLang(Current())
	SetLang(Japanese)
	if got := T("quote.header", "date", "2026/12/21 15:04", "who", "山田"); got != "2026/12/21 15:04 山田 さんは書きました:" {
		t.Errorf("ja %q", got)
	}
	SetLang(English)
	if got := F("quote.header", map[string]any{"date": "2026-12-21 15:04", "who": "Yamada"}); got != "On 2026-12-21 15:04, Yamada wrote:" {
		t.Errorf("en %q", got)
	}
	if got := Tn("count.messages", 1); got != "1 message" {
		t.Errorf("one %q", got)
	}
	if got := Count(3); got != "3 messages" {
		t.Errorf("other %q", got)
	}
	SetLang(Japanese)
	if got := Count(1); got != "1 件" {
		t.Errorf("ja one %q", got)
	}
	// 知らない ID はそのまま、知らない名前と {{ }} は残す
	if got := T("no.such"); got != "no.such" {
		t.Errorf("unknown id %q", got)
	}
	if got := expand("{a} {b} {{x}}", map[string]any{"a": 1}); got != "1 {b} {x}" {
		t.Errorf("expand %q", got)
	}
	SetLang("fr") // 知らない言語は変えない
	if Current() != Japanese {
		t.Errorf("lang %s", Current())
	}
}

func TestDetect(t *testing.T) {
	defer func(f func(string) string) { Getenv = f }(Getenv)
	env := map[string]string{}
	Getenv = func(k string) string { return env[k] }
	for _, c := range []struct {
		conf               string
		lcAll, lcMsg, lang string
		want               Lang
	}{
		{"", "", "", "", English},
		{"", "", "", "ja_JP.UTF-8", Japanese},
		{"", "", "", "C", English},
		{"", "", "en_US.UTF-8", "ja_JP.UTF-8", English},
		{"", "ja_JP.UTF-8", "en_US.UTF-8", "C", Japanese},
		{"", "C.UTF-8", "", "ja_JP.UTF-8", English}, // LC_ALL が勝つ
		{"en", "ja_JP.UTF-8", "", "", English},      // 設定が勝つ
		{"ja", "", "", "en_US.UTF-8", Japanese},
		{"xx", "", "", "ja_JP.eucJP", Japanese}, // 知らない設定は無いのと同じ
	} {
		env["LC_ALL"], env["LC_MESSAGES"], env["LANG"] = c.lcAll, c.lcMsg, c.lang
		if got := Detect(c.conf); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestDates(t *testing.T) {
	defer SetLang(Current())
	jst := time.FixedZone("JST", 9*3600)
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = jst
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, jst)
	SetLang(Japanese)
	for in, want := range map[time.Time]string{
		time.Date(2026, 12, 21, 9, 5, 0, 0, jst): "09:05",
		time.Date(2026, 12, 12, 9, 0, 0, 0, jst): "12/12 09:00",
		time.Date(2025, 1, 2, 9, 0, 0, 0, jst):   "2025/01/02",
	} {
		if got := ShortDate(in, now); got != want {
			t.Errorf("ja short %v: %q", in, got)
		}
	}
	if got := LongDate(time.Date(2026, 12, 21, 15, 4, 0, 0, jst)); got != "2026/12/21（月）15:04 (+0900)" {
		t.Errorf("ja long %q", got)
	}
	// 元の時差がローカルと違えば添える
	if got := LongDate(time.Date(2026, 12, 21, 7, 4, 0, 0, time.FixedZone("", 1*3600))); got != "2026/12/21（月）15:04 (+0100)" {
		t.Errorf("ja long other zone %q", got)
	}
	if got := MediumDate(time.Date(2026, 12, 21, 15, 4, 0, 0, jst)); got != "2026/12/21 15:04" {
		t.Errorf("ja medium %q", got)
	}
	SetLang(English)
	if got := ShortDate(time.Date(2026, 12, 12, 9, 0, 0, 0, jst), now); got != "Dec 12 09:00" {
		t.Errorf("en short %q", got)
	}
	if got := ShortDate(time.Date(2025, 1, 2, 9, 0, 0, 0, jst), now); got != "2025-01-02" {
		t.Errorf("en older %q", got)
	}
	if got := LongDate(time.Date(2026, 12, 21, 15, 4, 0, 0, jst)); got != "Mon, 2026-12-21 15:04 (+0900)" {
		t.Errorf("en long %q", got)
	}
	if ShortDate(time.Time{}, now) != "" || LongDate(time.Time{}) != "" || MediumDate(time.Time{}) != "" {
		t.Error("zero time")
	}
	for n, want := range map[int64]string{0: "", 999: "999B", 1536: "1.5K", 5 << 20: "5.0M", 15 << 20: "15M"} {
		if got := Size(n); got != want {
			t.Errorf("size %d: %q", n, got)
		}
	}
}

func TestShortDateWidth(t *testing.T) {
	defer SetLang(Japanese)
	if w := ShortDateWidth(); w != 11 {
		t.Errorf("ja %d", w)
	}
	SetLang(English)
	if w := ShortDateWidth(); w != 12 {
		t.Errorf("en %d", w)
	}
}
