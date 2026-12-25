package smtp

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/text/encoding/japanese"
)

// Charset は送るメールの文字コード（アカウントの send_charset）。
type Charset string

const (
	CharsetUTF8      Charset = "utf-8"       // 既定
	CharsetISO2022JP Charset = "iso-2022-jp" // 日本の古いメールソフト・携帯向け（JIS X 0208 で表せる文字だけ）
)

// ParseCharset は設定の値を読む（空は UTF-8）。
func ParseCharset(s string) (Charset, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "utf-8", "utf8":
		return CharsetUTF8, nil
	case "iso-2022-jp", "jis":
		return CharsetISO2022JP, nil
	}
	return "", fmt.Errorf("unknown send_charset %q (utf-8, iso-2022-jp)", s)
}

// toJIS は s を ISO-2022-JP にする。表せない文字があれば、その最初の文字と false。
func toJIS(s string) (string, rune, bool) {
	for _, r := range s {
		if r < 0x80 {
			continue
		}
		if _, err := japanese.ISO2022JP.NewEncoder().String(string(r)); err != nil {
			return "", r, false
		}
	}
	out, err := japanese.ISO2022JP.NewEncoder().String(s)
	if err != nil {
		return "", utf8.RuneError, false
	}
	return out, 0, true
}

// unsupportedJIS は ISO-2022-JP で表せない最初の文字（無ければ 0）。
func unsupportedJIS(texts ...string) rune {
	for _, s := range texts {
		if _, r, ok := toJIS(s); !ok {
			return r
		}
	}
	return 0
}

// encodeWordJIS は RFC 2047 の encoded-word（ISO-2022-JP、B エンコード）。ASCII だけならそのまま。
// 1 語ごとに切り替えの ESC を閉じる（RFC 1468）ので、文字の区切りで 15 文字ずつに分ける。
func encodeWordJIS(s string) string {
	if isASCII(s) {
		return s
	}
	var words []string
	rs := []rune(s)
	for len(rs) > 0 {
		n := min(15, len(rs))
		j, _, _ := toJIS(string(rs[:n]))
		words = append(words, "=?ISO-2022-JP?B?"+base64.StdEncoding.EncodeToString([]byte(j))+"?=")
		rs = rs[n:]
	}
	return strings.Join(words, " ")
}

// addressListJIS はアドレスの並びのヘッダの値（名前は ISO-2022-JP の encoded-word）。
func addressListJIS(l []*gomail.Address) string {
	parts := make([]string, len(l))
	for i, a := range l {
		if a.Name == "" {
			parts[i] = "<" + a.Address + ">"
			continue
		}
		name := a.Name
		if isASCII(name) {
			name = quoteName(name)
		} else {
			name = encodeWordJIS(name)
		}
		parts[i] = name + " <" + a.Address + ">"
	}
	return strings.Join(parts, ", ")
}

// quoteName は ASCII の名前を、特別な文字があれば quoted-string にする。
func quoteName(s string) string {
	if !strings.ContainsAny(s, "()<>[]:;@\\,.\"") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
