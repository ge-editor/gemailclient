// Package i18n は gemail の多国語化：画面の文言のカタログ、言語の決め方、日付・件数・大きさの書式。
//
// 文言はメッセージ ID で引く。カタログは言語ごとの Go のファイル（ja.go・en.go の map）で、全部の
// ID と引数の名前が言語の間で揃っていることをテストで確かめる。引数は名前付き（{name}）で、言語に
// よって順序を変えられる。
//
//	i18n.T("quote.header", "date", d, "who", who)          // 引数は名前と値の組
//	i18n.F("quote.header", map[string]any{"who": who})     // map で渡す
//	i18n.Tn("list.count", n)                                // 件数で単数形・複数形を選ぶ（{count} に n）
//
// 言語は SetLang で決める（gemail は accounts.toml の [ui] language > LC_ALL > LC_MESSAGES > LANG > en
// の順で Detect したものを設定を読むたびに入れる）。決める前は ja（今までの表示）。
//
// ログと mailcore・Provider のエラーの本文は訳さない（英語。調べやすいように）。
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// Lang は言語。
type Lang string

const (
	Japanese Lang = "ja"
	English  Lang = "en"
)

// Langs は対応している言語。
var Langs = []Lang{Japanese, English}

// catalogs は言語ごとのカタログ（ID → 文）。複数形は ID に "#one" を付けたもの（1 のとき使う。無ければ
// ID のもの）。
var catalogs = map[Lang]map[string]string{Japanese: ja, English: en}

var current atomic.Value // Lang

func init() { current.Store(Japanese) }

// Current は今の言語。
func Current() Lang { return current.Load().(Lang) }

// SetLang は言語を決める（知らない言語は ja のまま）。
func SetLang(l Lang) {
	if _, ok := catalogs[l]; ok {
		current.Store(l)
	}
}

// Parse は "ja"・"ja_JP.UTF-8"・"en-US" などを言語にする。分からなければ ok が偽。
func Parse(s string) (Lang, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "_-.@"); i >= 0 {
		s = s[:i]
	}
	for _, l := range Langs {
		if s == string(l) {
			return l, true
		}
	}
	return "", false
}

// Getenv は環境変数を読む（テストで差し替える）。
var Getenv = os.Getenv

// Detect は言語を決める：configured（accounts.toml の [ui] language）が空でなければそれ、無ければ
// LC_ALL・LC_MESSAGES・LANG の順に最初に値のあるもの（POSIX と同じ）が ja… なら ja、ほかは en。
// "C"・"POSIX" は en。
func Detect(configured string) Lang {
	if l, ok := Parse(configured); ok {
		return l
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := Getenv(k)
		if v == "" {
			continue
		}
		if l, ok := Parse(v); ok {
			return l
		}
		return English
	}
	return English
}

// lookup は今の言語の文（無ければ en、それも無ければ ID）。
func lookup(id string) string {
	if s, ok := catalogs[Current()][id]; ok {
		return s
	}
	if s, ok := en[id]; ok {
		return s
	}
	return id
}

// T は id の文の {名前} を args（名前と値の組）で埋める。
func T(id string, args ...any) string {
	return expand(lookup(id), pairs(args))
}

// F は id の文の {名前} を m で埋める。
func F(id string, m map[string]any) string { return expand(lookup(id), m) }

// Tn は件数 n の文：n が 1 で id+"#one" があればそれ、ほかは id。{count} に n が入る。
func Tn(id string, n int, args ...any) string {
	m := pairs(args)
	m["count"] = n
	s := lookup(id)
	if n == 1 {
		if one, ok := catalogs[Current()][id+"#one"]; ok {
			s = one
		}
	}
	return expand(s, m)
}

func pairs(args []any) map[string]any {
	m := make(map[string]any, len(args)/2+1)
	for i := 0; i+1 < len(args); i += 2 {
		m[fmt.Sprint(args[i])] = args[i+1]
	}
	return m
}

// expand は s の {名前} を m の値にする。m に無い名前と、"{{" "}}"（{ と } そのもの）はそのまま
// 残す・1 つにする。
func expand(s string, m map[string]any) string {
	if !strings.Contains(s, "{") {
		return strings.ReplaceAll(s, "}}", "}")
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '{' && i+1 < len(s) && s[i+1] == '{':
			b.WriteByte('{')
			i++
		case c == '}' && i+1 < len(s) && s[i+1] == '}':
			b.WriteByte('}')
			i++
		case c == '{':
			j := strings.IndexByte(s[i:], '}')
			if j < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			name := s[i+1 : i+j]
			if v, ok := m[name]; ok {
				b.WriteString(fmt.Sprint(v))
			} else {
				b.WriteString(s[i : i+j+1])
			}
			i += j
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// placeholders は s の {名前} の一覧（テスト用）。
func placeholders(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '{' && i+1 < len(s) && s[i+1] == '{':
			i++
		case s[i] == '{':
			j := strings.IndexByte(s[i:], '}')
			if j < 0 {
				return out
			}
			out = append(out, s[i+1:i+j])
			i += j
		}
	}
	return out
}

// TIn は言語 l の文（引数なし。無ければ en、それも無ければ ID）。どの言語で書かれても読む所
// （アドレス帳の簡単な形式の項目の名前など）で使う。
func TIn(l Lang, id string) string {
	if s, ok := catalogs[l][id]; ok {
		return s
	}
	if s, ok := en[id]; ok {
		return s
	}
	return id
}
