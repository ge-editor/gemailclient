package account

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/permcheck"
)

// geStateFiles は ge が状態ディレクトリに自分で 0644 で書き直すファイル（gemail では変えられない。
// 直しても次に ge が書くと戻る）。
var geStateFiles = map[string]bool{"excommand_history.json": true, "search_history.json": true, "state.json": true}

// stateIgnore は状態ディレクトリの下で見ないファイル：持ち主も書けない読み取り専用のファイル
// （本文の窓の preview/ の 0444 など。わざとそうしている）と、ge が自分で書き直すファイル
// （geStateFiles）。どちらも状態ディレクトリを 0700 にすればほかの利用者はたどれない。
func stateIgnore(path string, info fs.FileInfo) bool {
	return info.Mode().Perm()&0o200 == 0 || geStateFiles[strings.TrimSuffix(filepath.Base(path), ".tmp")]
}

// PermTargets は gemail の権限を確かめるもの：設定のディレクトリの下すべて（accounts.toml、
// imapprovider.toml、パスワードのファイル、エディタの予備ファイル accounts.toml.~日時~ など）、
// 設定のディレクトリの外にある password_file、状態ディレクトリの下すべて、アドレス帳。
func (c *Config) PermTargets(configPath, stateDir, contacts string) []permcheck.Target {
	t := []permcheck.Target{{Path: filepath.Dir(configPath), Tree: true, Why: "perm.why.config"}}
	for _, a := range c.Accounts {
		for _, s := range []*Server{&a.IMAP, a.SMTP} {
			if s != nil && s.PasswordFile != "" {
				t = append(t, permcheck.Target{Path: s.PasswordFile, Why: "perm.why.password"})
			}
		}
	}
	if stateDir != "" {
		t = append(t, permcheck.Target{Path: stateDir, Tree: true, Why: "perm.why.state", Ignore: stateIgnore})
	}
	if contacts != "" {
		t = append(t, permcheck.Target{Path: contacts, Tree: true, Why: "perm.why.contacts"})
	}
	return t
}
