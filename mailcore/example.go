package mailcore

import (
	"net"
	"strings"
)

// exampleSuffixes は例示用に予約されたドメイン（RFC 2606・6761 と JPRS の example.jp など）。
// 名前がこれと同じか、これのサブドメインなら見本のドメイン。
var exampleSuffixes = []string{
	"example.com", "example.net", "example.org", "example.edu",
	"example.jp", "example.co.jp", "example.ne.jp", "example.or.jp", "example.ac.jp",
	"example.ad.jp", "example.go.jp", "example.gr.jp", "example.ed.jp", "example.lg.jp",
	// 予約されたトップレベルドメイン
	"example", "test", "invalid", "localhost",
}

// IsExampleDomain は host（ドメイン名。末尾の "." と大文字は無視する）が例示用に予約された
// ドメインなら true。IP アドレスは false。
func IsExampleDomain(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || net.ParseIP(h) != nil {
		return false
	}
	for _, s := range exampleSuffixes {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

// IsExampleAddress はメールアドレスのドメインが例示用のドメインなら true。
func IsExampleAddress(addr string) bool {
	i := strings.LastIndexByte(addr, '@')
	return i >= 0 && IsExampleDomain(addr[i+1:])
}
