// Package mutf7 は IMAP の修正 UTF-7（RFC 3501 5.1.3）と UTF-8 の変換。
// Maildir++ のディレクトリ名（例: 「仕事」→ "&TtVOiw-"）と IMAP のメールボックス名に使う。
package mutf7

import (
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf16"
)

// 修正 BASE64（RFC 3501）: "/" の代わりに ","、パディングなし。
var b64 = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,").WithPadding(base64.NoPadding)

// ErrInvalid は修正 UTF-7 として正しくない文字列。
var ErrInvalid = errors.New("mutf7: invalid modified UTF-7")

// Encode は UTF-8 の文字列を修正 UTF-7 にする。
// 0x20〜0x7e は "&" 以外そのまま、"&" は "&-"、それ以外は UTF-16BE を修正 BASE64 で "&…-" に入れる。
// s が正しい UTF-8 でなければ、不正なバイトは U+FFFD として扱う（range の規則どおり）。
func Encode(s string) string {
	var sb strings.Builder
	var pending []rune
	flush := func() {
		if len(pending) == 0 {
			return
		}
		u := utf16.Encode(pending)
		b := make([]byte, 2*len(u))
		for i, c := range u {
			b[2*i] = byte(c >> 8)
			b[2*i+1] = byte(c)
		}
		sb.WriteByte('&')
		sb.WriteString(b64.EncodeToString(b))
		sb.WriteByte('-')
		pending = pending[:0]
	}
	for _, r := range s {
		switch {
		case r == '&':
			flush()
			sb.WriteString("&-")
		case r >= 0x20 && r <= 0x7e:
			flush()
			sb.WriteRune(r)
		default:
			pending = append(pending, r)
		}
	}
	flush()
	return sb.String()
}

// Decode は修正 UTF-7 を UTF-8 にする。RFC 3501 に合わない入力
// （8 ビット文字、閉じていない "&"、BASE64 で表した ASCII、余分なビット、不正なサロゲート）は ErrInvalid。
func Decode(s string) (string, error) {
	var sb strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			return "", ErrInvalid
		}
		if c != '&' {
			sb.WriteByte(c)
			i++
			continue
		}
		end := strings.IndexByte(s[i+1:], '-')
		if end < 0 {
			return "", ErrInvalid
		}
		enc := s[i+1 : i+1+end]
		i += end + 2
		if enc == "" {
			sb.WriteByte('&')
			continue
		}
		b, err := b64.Strict().DecodeString(enc)
		if err != nil || len(b)%2 != 0 {
			return "", ErrInvalid
		}
		u := make([]uint16, len(b)/2)
		for j := range u {
			u[j] = uint16(b[2*j])<<8 | uint16(b[2*j+1])
		}
		for j := 0; j < len(u); j++ {
			var r rune
			switch c := u[j]; {
			case c >= 0xd800 && c < 0xdc00: // 上位サロゲート
				if j+1 >= len(u) || u[j+1] < 0xdc00 || u[j+1] >= 0xe000 {
					return "", ErrInvalid
				}
				r = utf16.DecodeRune(rune(c), rune(u[j+1]))
				j++
			case c >= 0xdc00 && c < 0xe000: // 対になっていない下位サロゲート
				return "", ErrInvalid
			default:
				r = rune(c)
			}
			if r >= 0x20 && r <= 0x7e {
				return "", ErrInvalid // ASCII を BASE64 にしてはいけない
			}
			sb.WriteRune(r)
		}
	}
	return sb.String(), nil
}
