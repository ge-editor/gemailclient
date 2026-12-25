package imapprovider

import (
	"path/filepath"

	"github.com/ge-editor/gemailclient/permcheck"
)

// PermTargets は Provider の権限を確かめるもの：設定ファイル（とそのディレクトリ）、TLS の鍵、
// POP3 のパスワードのファイル、Maildir のルート（ディレクトリだけ。中のメールは見ない）、
// POP3 の対応表（<Maildir>/gemail-pop3）。
func (c *Config) PermTargets(configPath string) []permcheck.Target {
	t := []permcheck.Target{
		{Path: filepath.Dir(configPath), Why: "perm.why.configdir"},
		{Path: configPath, Why: "perm.why.config"},
	}
	if c.TLS != nil && c.TLS.Key != "" {
		t = append(t, permcheck.Target{Path: c.TLS.Key, Why: "perm.why.tlskey"})
	}
	for _, u := range c.Users {
		t = append(t, permcheck.Target{Path: u.Maildir, Why: "Maildir"},
			permcheck.Target{Path: filepath.Join(u.Maildir, "gemail-pop3"), Tree: true, Why: "perm.why.pop3map"})
	}
	for _, p := range c.POP3 {
		if p.PasswordFile != "" {
			t = append(t, permcheck.Target{Path: p.PasswordFile, Why: "perm.why.pop3pass"})
		}
	}
	return t
}
