package rules

import (
	"strings"

	_ "github.com/emersion/go-message/charset" // ISO-2022-JP・Shift_JIS などの件名と表示名を読むため
	"github.com/emersion/go-message/mail"
)

// FromHeader はメールのヘッダから Message を作る（imapprovider が POP3 で取り込んだメールなど）。
// 件名と表示名は RFC 2047 を復号する。読めないアドレスの欄は空にする（他の欄の条件は使える）。
func FromHeader(account string, h mail.Header) Message {
	m := Message{Account: account}
	m.From = addrs(h, "From")
	m.To = addrs(h, "To")
	m.Cc = addrs(h, "Cc")
	if s, err := h.Subject(); err == nil {
		m.Subject = s
	} else {
		m.Subject = h.Get("Subject")
	}
	m.Header = func(name string) []string {
		var out []string
		for _, v := range h.Values(name) {
			if d, err := h.Text(name); err == nil && len(h.Values(name)) == 1 {
				v = d
			}
			out = append(out, strings.TrimSpace(v))
		}
		return out
	}
	return m
}

func addrs(h mail.Header, key string) []Address {
	l, err := h.AddressList(key)
	if err != nil {
		return nil
	}
	out := make([]Address, 0, len(l))
	for _, a := range l {
		out = append(out, Address{Name: a.Name, Address: a.Address})
	}
	return out
}
