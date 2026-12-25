// Package idn は国際化ドメイン名（IDN、「例え.jp」）のメールアドレスを扱う。
//
// 送るときはドメインを ASCII（punycode、xn--）にし（SMTP とヘッダは ASCII だけ）、見せるときは
// Unicode に戻す。ローカル部（@ の前）の非 ASCII は SMTPUTF8 が要るので扱わない（ASCII はエラー）。
package idn

import (
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// ErrLocalPart はローカル部に非 ASCII があること（SMTPUTF8 には対応していない）。
var ErrLocalPart = errors.New("non-ASCII local part (SMTPUTF8) is not supported")

var (
	toASCII   = idna.Lookup
	toUnicode = idna.Display
)

func split(addr string) (local, domain string, ok bool) {
	at := strings.LastIndexByte(addr, '@')
	if at <= 0 || at == len(addr)-1 {
		return "", "", false
	}
	return addr[:at], addr[at+1:], true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// ASCII は送る形：ドメインが非 ASCII なら punycode にする（「a@例え.jp」→「a@xn--r8jz45g.jp」）。
// ASCII だけのアドレスはそのまま返す。
func ASCII(addr string) (string, error) {
	if isASCII(addr) {
		return addr, nil
	}
	local, domain, ok := split(addr)
	if !ok {
		return addr, nil // 形は呼ぶ側が確かめる
	}
	if !isASCII(local) {
		return "", ErrLocalPart
	}
	d, err := toASCII.ToASCII(domain)
	if err != nil {
		return "", err
	}
	return local + "@" + d, nil
}

// Unicode は見せる形：punycode のドメインを Unicode に戻す（戻せなければそのまま）。
func Unicode(addr string) string {
	if !strings.Contains(strings.ToLower(addr), "xn--") {
		return addr
	}
	local, domain, ok := split(addr)
	if !ok {
		return addr
	}
	d, err := toUnicode.ToUnicode(domain)
	if err != nil {
		return addr
	}
	return local + "@" + d
}
