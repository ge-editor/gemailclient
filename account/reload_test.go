package account

import (
	"reflect"
	"strings"
	"testing"
)

const baseConf = `
[[account]]
id = "home"
name = "自宅"
address = "me@example.jp"
mode = "provider"
[account.imap]
server = "127.0.0.1:1143"
username = "me"
password = "x"
[account.smtp]
server = "smtp.example.jp:587"
security = "starttls"
username = "me@example.jp"
password = "x"

[[account]]
id = "work"
address = "taro@company.test"
[account.imap]
server = "imap.company.co.jp:993"
username = "taro"
password = "x"
`

func load(t *testing.T, s string) *Config {
	t.Helper()
	c, err := LoadConfig(writeConfig(t, s))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompare(t *testing.T) {
	old := load(t, baseConf)
	if ch := Compare(old, load(t, baseConf)); !ch.None() {
		t.Errorf("same config: %+v", ch)
	}
	// SMTP だけ
	ch := Compare(old, load(t, strings.Replace(baseConf, "smtp.example.jp:587", "smtp.real.jp:465", 1)))
	if ch.Core || !reflect.DeepEqual(ch.SMTP, []string{"home"}) || ch.Other {
		t.Errorf("smtp only: %+v", ch)
	}
	// address（Core に入る）
	ch = Compare(old, load(t, strings.Replace(baseConf, `address = "me@example.jp"`, `address = "me@real.jp"`, 1)))
	if !ch.Core || !reflect.DeepEqual(ch.CoreAccounts, []string{"home"}) || len(ch.SMTP) != 0 {
		t.Errorf("address: %+v", ch)
	}
	// アカウントを消す
	ch = Compare(old, load(t, baseConf[:strings.Index(baseConf, "\n[[account]]\nid = \"work\"")]))
	if !ch.Core || !reflect.DeepEqual(ch.CoreAccounts, []string{"work"}) {
		t.Errorf("removed: %+v", ch)
	}
	// [ui] だけ
	ch = Compare(old, load(t, baseConf+"\n[ui]\nkey_hints = false\n"))
	if ch.Core || len(ch.SMTP) != 0 || !ch.Other {
		t.Errorf("ui: %+v", ch)
	}
}

// hide_mailboxes は表示だけの設定：つなぎ直しも Sender の作り直しもしない。
func TestHideMailboxes(t *testing.T) {
	old := load(t, baseConf)
	if h := old.HiddenAccounts(); len(h) != 0 {
		t.Errorf("hidden by default: %v", h)
	}
	cur := load(t, strings.Replace(baseConf, `id = "work"`, "id = \"work\"\nhide_mailboxes = true", 1))
	if h := cur.HiddenAccounts(); len(h) != 1 || !h["work"] {
		t.Errorf("hidden: %v", h)
	}
	for _, ch := range []Changes{Compare(old, cur), Compare(cur, old)} {
		if ch.Core || len(ch.CoreAccounts) != 0 || len(ch.SMTP) != 0 || !ch.Other {
			t.Errorf("hide_mailboxes: %+v", ch)
		}
	}
}

func TestWarnings(t *testing.T) {
	w := load(t, baseConf).Warnings()
	want := []string{
		"address が見本のまま（me@example.jp）",
		"smtp の server が見本のまま（smtp.example.jp:587）",
		"smtp の username が見本のまま（me@example.jp）",
	}
	if !reflect.DeepEqual(w["home"], want) {
		t.Errorf("home: %q", w["home"])
	}
	// .test のアドレスは注意する。loopback の imap（Provider）は server の注意から外す
	if !reflect.DeepEqual(w["work"], []string{"address が見本のまま（taro@company.test）"}) {
		t.Errorf("work: %q", w["work"])
	}
	real := strings.NewReplacer("me@example.jp", "ge@home.arpa", "smtp.example.jp", "smtp.real.jp", "company.test", "company.co.jp").Replace(baseConf)
	if w := load(t, real).Warnings(); len(w) != 0 {
		t.Errorf("real config: %q", w)
	}
}

// 隠したアカウントは、IMAP の server と username が同じ、窓に出すアカウントに対応する。
func TestSharedMailboxes(t *testing.T) {
	a := func(id, server, user string, hide bool) Account {
		return Account{ID: id, HideMailboxes: hide, IMAP: Server{Server: server, Username: user}}
	}
	c := &Config{Accounts: []Account{a("h1", "s:1", "u", true), a("shown", "s:1", "u", false), a("h2", "s:1", "other", true),
		a("h3", "s:2", "u", true), a("lone", "s:1", "v", false)}}
	if m := c.SharedMailboxes(); len(m) != 1 || m["h1"] != "shown" {
		t.Errorf("shared %v", m)
	}
}
