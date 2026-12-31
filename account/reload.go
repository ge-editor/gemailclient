package account

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Changes は設定を読み直したときの違い。
type Changes struct {
	// Core は Core（IMAP の接続）を作り直す必要があるなら true：アカウントの増減・並び、
	// または SMTP 以外の項目（imap、address、name、delete、watch など）が変わった。
	Core bool
	// CoreAccounts は SMTP 以外が変わった（増えた・消えたを含む）アカウント。
	CoreAccounts []string
	// SMTP は SMTP の設定だけが変わったアカウント（Core が true のときも数える）。
	SMTP []string
	// Other は [ui]・[addressbook]・[compose]・[[signature]]・[[template]]・[account.compose]・hide_mailboxes が変わったなら true
	// （作り直しは要らない）。
	Other bool
}

// None は何も変わっていなければ true。
func (c Changes) None() bool { return !c.Core && len(c.SMTP) == 0 && !c.Other }

// Compare は 2 つの設定（どちらも Normalize 済み）の違いを返す。パスワードのファイルや
// キーリングの中身は送るたびに読むので、ここでは比べない。
func Compare(old, cur *Config) Changes {
	var ch Changes
	ch.Other = !reflect.DeepEqual(old.UI, cur.UI) || !reflect.DeepEqual(old.AddressBook, cur.AddressBook) ||
		!reflect.DeepEqual(old.Compose, cur.Compose) || !reflect.DeepEqual(old.Signatures, cur.Signatures) ||
		!reflect.DeepEqual(old.Templates, cur.Templates)
	prev := map[string]*Account{}
	for i := range old.Accounts {
		prev[old.Accounts[i].ID] = &old.Accounts[i]
	}
	if len(old.Accounts) != len(cur.Accounts) {
		ch.Core = true
	}
	seen := map[string]bool{}
	for i := range cur.Accounts {
		a := &cur.Accounts[i]
		seen[a.ID] = true
		p := prev[a.ID]
		if p == nil || i >= len(old.Accounts) || old.Accounts[i].ID != a.ID {
			ch.Core = true
		}
		if p == nil {
			ch.CoreAccounts = append(ch.CoreAccounts, a.ID)
			continue
		}
		x, y := *p, *a
		x.SMTP, y.SMTP = nil, nil
		x.SendCharset, y.SendCharset = "", ""           // 送信だけに効く
		x.Compose, y.Compose = Compose{}, Compose{}     // 作成の窓が使うだけ
		x.HideMailboxes, y.HideMailboxes = false, false // メールボックスの窓が使うだけ
		if !reflect.DeepEqual(p.Compose, a.Compose) || p.HideMailboxes != a.HideMailboxes {
			ch.Other = true
		}
		if !reflect.DeepEqual(x, y) {
			ch.Core = true
			ch.CoreAccounts = append(ch.CoreAccounts, a.ID)
		}
		if !reflect.DeepEqual(p.SMTP, a.SMTP) || p.SendCharset != a.SendCharset {
			ch.SMTP = append(ch.SMTP, a.ID)
		}
	}
	for i := range old.Accounts {
		if id := old.Accounts[i].ID; !seen[id] {
			ch.CoreAccounts = append(ch.CoreAccounts, id)
		}
	}
	return ch
}

// Account は ID のアカウント（無ければ nil）。
func (c *Config) Account(id string) *Account {
	for i := range c.Accounts {
		if c.Accounts[i].ID == id {
			return &c.Accounts[i]
		}
	}
	return nil
}

// AccountName は ID のアカウントの表示名（無ければ ID）。
func (c *Config) AccountName(id string) string {
	if a := c.Account(id); a != nil && a.Name != "" {
		return a.Name
	}
	return id
}

// HiddenAccounts はメールボックスの窓に出さないアカウント（hide_mailboxes = true）。
func (c *Config) HiddenAccounts() map[mailcore.AccountID]bool {
	out := map[mailcore.AccountID]bool{}
	for _, a := range c.Accounts {
		if a.HideMailboxes {
			out[mailcore.AccountID(a.ID)] = true
		}
	}
	return out
}

// SharedMailboxes は、隠したアカウント（hide_mailboxes）から、同じ IMAP の利用者につながる（＝同じ
// メールボックスを見る）窓に出すアカウントへの対応。無いものは入れない。
func (c *Config) SharedMailboxes() map[mailcore.AccountID]mailcore.AccountID {
	out := map[mailcore.AccountID]mailcore.AccountID{}
	for _, h := range c.Accounts {
		if !h.HideMailboxes {
			continue
		}
		for _, a := range c.Accounts {
			if !a.HideMailboxes && a.IMAP.Server == h.IMAP.Server && a.IMAP.Username == h.IMAP.Username {
				out[mailcore.AccountID(h.ID)] = mailcore.AccountID(a.ID)
				break
			}
		}
	}
	return out
}

// Check は Build の前に、組み立てで失敗しそうなところ（ca_file が読めるか）を確かめる。
// 設定を読み直すとき、今の Core を閉じる前に呼ぶ。
func Check(c *Config) error {
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if _, err := a.IMAP.rootCAs(); err != nil {
			return fmt.Errorf("account %s: imap ca_file: %w", a.ID, err)
		}
		if a.SMTP != nil {
			if _, err := a.SMTP.rootCAs(); err != nil {
				return fmt.Errorf("account %s: smtp ca_file: %w", a.ID, err)
			}
		}
		switch strings.ToLower(a.IMAP.Auth) {
		case "xoauth2", "oauthbearer":
			return fmt.Errorf("account %s: auth %s cannot be reloaded; restart gemail", a.ID, a.IMAP.Auth)
		}
	}
	return nil
}

// Warnings は見本のまま（例示用のドメイン：example.com・example.jp・.example・.test など）に
// 見える項目への注意を、アカウントごとに返す。エラーにはしない（テスト用の設定を壊さないため）。
// loopback のサーバー（IMAP Provider や模擬サーバー）は server の注意から外す。
func (c *Config) Warnings() map[mailcore.AccountID][]string {
	out := map[mailcore.AccountID][]string{}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		var w []string
		if mailcore.IsExampleAddress(a.Address) {
			w = append(w, i18n.T("account.warn.address", "address", a.Address))
		}
		for _, sv := range []struct {
			proto string
			s     *Server
		}{{"imap", &a.IMAP}, {"smtp", a.SMTP}} {
			if sv.s == nil {
				continue
			}
			if h := sv.s.host(); !isLoopback(h) && mailcore.IsExampleDomain(h) {
				w = append(w, i18n.T("account.warn.server", "proto", sv.proto, "server", sv.s.Server))
			}
			if mailcore.IsExampleAddress(sv.s.Username) {
				w = append(w, i18n.T("account.warn.username", "proto", sv.proto, "username", sv.s.Username))
			}
		}
		if len(w) > 0 {
			out[mailcore.AccountID(a.ID)] = w
		}
	}
	return out
}
