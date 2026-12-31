package compose

import "strings"

// DomainOf はアドレスのドメイン（小文字）。無ければ ""。
func DomainOf(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 {
		return strings.ToLower(strings.TrimSpace(addr[i+1:]))
	}
	return ""
}

// SameOrg は 2 つのドメインが同じか、一方が他方のサブドメインなら true。
func SameOrg(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// SameAddress は 2 つのアドレスが同じなら true（大文字・小文字と、国際化ドメイン名の書き方の違いは無視する）。
func SameAddress(a, b string) bool { return addrKey(a) == addrKey(b) }
