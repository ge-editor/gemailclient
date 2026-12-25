// Package textenc はメールの文字コードを UTF-8 にする（ヘッダと本文）。日本語のメールを想定して、charset の
// 指定が無い・違うときは推測する。Core の表示と迷惑メールの判定（spam）が同じ変換を使う。
package textenc

import (
	"bytes"
	"io"
	"mime"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

// Normalize は別名をそろえる（cp932 → shift_jis など）。
func Normalize(cs string) string {
	cs = strings.ToLower(strings.Trim(strings.TrimSpace(cs), `"'`))
	switch cs {
	case "cp932", "ms932", "windows-31j", "x-sjis", "sjis", "shift-jis", "x-shift_jis", "ms_kanji":
		return "shift_jis"
	case "iso-2022-jp-1", "iso-2022-jp-2", "iso-2022-jp-3", "iso-2022-jp-ms", "csiso2022jp", "jis":
		return "iso-2022-jp"
	case "x-euc-jp", "eucjp", "euc_jp", "cseucpkdfmtjapanese", "eucjp-ms", "euc-jp-ms":
		return "euc-jp"
	case "utf8", "x-utf-8":
		return "utf-8"
	}
	return cs
}

// Guess は charset の指定が無い・分からないときに推測する（日本語のメールを想定）。
func Guess(b []byte) string {
	if bytes.Contains(b, []byte("\x1b$B")) || bytes.Contains(b, []byte("\x1b$@")) || bytes.Contains(b, []byte("\x1b(J")) {
		return "iso-2022-jp"
	}
	if utf8.Valid(b) {
		return "utf-8"
	}
	// EUC-JP は 2 バイトとも 0xA1–0xFE（半角カナは 0x8E + 0xA1–0xDF）。外れれば Shift_JIS
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c < 0x80 {
			continue
		}
		if i+1 >= len(b) {
			return "shift_jis"
		}
		d := b[i+1]
		switch {
		case c >= 0xA1 && c <= 0xFE && d >= 0xA1 && d <= 0xFE:
		case c == 0x8E && d >= 0xA1 && d <= 0xDF:
		default:
			return "shift_jis"
		}
		i++
	}
	return "euc-jp"
}

func lookupEncoding(cs string) encoding.Encoding {
	switch cs {
	case "iso-2022-jp":
		return japanese.ISO2022JP
	case "shift_jis":
		return japanese.ShiftJIS
	case "euc-jp":
		return japanese.EUCJP
	}
	if e, err := htmlindex.Get(cs); err == nil {
		return e
	}
	return nil
}

// Decode は b を UTF-8 にする。戻り値は使った charset と、置き換えた文字があったか。
func Decode(b []byte, cs string) (string, string, bool) {
	cs = Normalize(cs)
	if cs == "" || cs == "us-ascii" && !isASCII(b) {
		cs = Guess(b)
	}
	if cs == "us-ascii" {
		cs = "utf-8"
	}
	if cs == "utf-8" {
		if utf8.Valid(b) {
			return string(b), cs, false
		}
		return strings.ToValidUTF8(string(b), "�"), cs, true
	}
	enc := lookupEncoding(cs)
	if enc == nil {
		g := Guess(b)
		if g == "utf-8" && utf8.Valid(b) {
			return string(b), cs, false
		}
		enc = lookupEncoding(g)
	}
	out, _, err := transform.Bytes(enc.NewDecoder(), b)
	if err != nil {
		return strings.ToValidUTF8(string(b), "�"), cs, true
	}
	s := string(out)
	return s, cs, strings.ContainsRune(s, utf8.RuneError) && !bytes.Contains(b, []byte("\xef\xbf\xbd"))
}

var metaCharsetRe = regexp.MustCompile(`(?i)<meta[^>]*\bcharset\s*=\s*["']?\s*([a-z0-9_:.-]+)`)

// Meta は HTML の先頭の <meta> にある charset。知らないもの・中身と合わない utf-8 なら空
// （Guess に任せる）。
func Meta(b []byte) string {
	m := metaCharsetRe.FindSubmatch(b[:min(len(b), 4096)])
	if m == nil {
		return ""
	}
	cs := Normalize(string(m[1]))
	if strings.HasPrefix(cs, "utf-16") || lookupEncoding(cs) == nil || cs == "utf-8" && !utf8.Valid(b) {
		return ""
	}
	return cs
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

var wordDecoder = &mime.WordDecoder{CharsetReader: func(cs string, r io.Reader) (io.Reader, error) {
	if e := lookupEncoding(Normalize(cs)); e != nil {
		return transform.NewReader(r, e.NewDecoder()), nil
	}
	return charset.Reader(cs, r)
}}

// Header はヘッダの値を UTF-8 にする（RFC 2047 と、符号化されていない生の 8 ビット）。
func Header(s string) string {
	if !utf8.ValidString(s) {
		s, _, _ = Decode([]byte(s), "")
	}
	if strings.Contains(s, "\x1b") {
		s, _, _ = Decode([]byte(s), "iso-2022-jp")
	}
	if strings.Contains(s, "=?") {
		if d, err := wordDecoder.DecodeHeader(s); err == nil {
			s = d
		}
	}
	return s
}
