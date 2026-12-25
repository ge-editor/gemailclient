package compose

import (
	"context"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/idn"
)

// addrKey はアドレスを比べる形（大文字・小文字と、国際化ドメインの Unicode・punycode の別をなくす）。
func addrKey(s string) string {
	s = strings.TrimSpace(s)
	if a, err := idn.ASCII(s); err == nil {
		s = a
	}
	return strings.ToLower(s)
}

// AddressKey はアドレスを比べる形（addrKey）。
func AddressKey(s string) string { return addrKey(s) }

// AccountByAddress は addr をアドレスに持つアカウントを返す。同じアドレスのアカウントが
// 複数あれば prefer、それが無ければ設定の順で最初のもの。
func AccountByAddress(accounts []mailcore.Account, addr string, prefer mailcore.AccountID) (mailcore.Account, bool) {
	k := addrKey(addr)
	if k == "" {
		return mailcore.Account{}, false
	}
	var found mailcore.Account
	ok := false
	for _, a := range accounts {
		if addrKey(a.Address.Address) != k {
			continue
		}
		if a.ID == prefer {
			return a, true
		}
		if !ok {
			found, ok = a, true
		}
	}
	return found, ok
}

// replyAccount は返信・転送の差出人にするアカウントを返す。元のメールの To・Cc・Bcc に
// アカウントのアドレスがあればそのアカウント、無ければメールのあるアカウント。複数あるときは、
// メールのあるアカウントのアドレスがあればそれ、無ければ To・Cc・Bcc の順で最初のもの。
// メールのあるアカウントから自分が出したメール（送信済みなど）は、届いたメールではないので
// そのアカウントのまま。
func (c *Composer) replyAccount(ctx context.Context, m mailcore.Message) (mailcore.Account, error) {
	home, err := c.accountOf(ctx, m)
	if err != nil {
		return mailcore.Account{}, err
	}
	accts, err := c.o.Core.Accounts(ctx)
	if err != nil {
		return mailcore.Account{}, err
	}
	env := m.Summary.Envelope
	self := addrKey(home.Address.Address)
	for _, a := range env.From {
		if self != "" && addrKey(a.Address) == self {
			return home, nil
		}
	}
	bcc := env.Bcc
	if len(bcc) == 0 {
		for _, h := range m.Headers {
			if strings.EqualFold(h.Name, "Bcc") {
				bcc = append(bcc, ParseAddresses(h.Value)...)
			}
		}
	}
	var first *mailcore.Account
	for _, list := range [][]mailcore.Address{env.To, env.Cc, bcc} {
		for _, x := range list {
			a, ok := AccountByAddress(accts, x.Address, home.ID)
			if !ok {
				continue
			}
			if a.ID == home.ID {
				return home, nil
			}
			if first == nil {
				first = &a
			}
		}
	}
	if first != nil {
		return *first, nil
	}
	return home, nil
}
