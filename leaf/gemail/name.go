package gemail

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/ge-editor/gecore/state"
	"github.com/ge-editor/gelog"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/i18n"
)

// 「メールの名前」N（既定 gemail）で、メールの設定・状態・アドレス帳・ワークスペースの場所を決める。
// 実行ファイル名（ge の --exe-name）には依らない。
//
//	設定        <UserConfigDir>/N/accounts.toml       （GEMAIL_CONFIG で上書き）
//	状態        <状態の置き場所>/N                     （GEMAIL_STATE_DIR で上書き。Linux では
//	                                                    $XDG_STATE_HOME/N、無ければ ~/.local/state/N）
//	アドレス帳  $XDG_DATA_HOME/N/contacts             （[addressbook] path で上書き）
//	画面        <状態>/N.ge-workspace
//
// 名前は環境変数 GEMAIL_NAME か ESC x mail N / ESC x mail-switch で決める。設定ファイルの場所が名前で
// 決まるので、名前は設定ファイルには書けない。1 つのプロセスで開くのは 1 つの名前（mail-switch で
// 切り替える）。
//
// N が gemail のとき、状態は ~/.local/state/gemail で、bin/gemail の ge 自身の状態（default.ge-workspace・
// marks.json・state.json・closed-buffers.json・excommand_history.json・search_history.json・
// readonly.json・views/・workspaces/）と同じディレクトリになる。gemail のもの（accounts/・compose/・
// preview/・open/・images/・contact-edit/・contacts-removed/・workspace-tmp/・gemail.log・
// address-history.json・gemail.ge-workspace(.lock)）とは名前が重ならない。

// NameEnv はメールの名前を決める環境変数。
const NameEnv = "GEMAIL_NAME"

// DefaultName は既定のメールの名前。
const DefaultName = "gemail"

var nameRE = regexp.MustCompile(`^[a-z0-9_-]+$`)

// NormalizeName は名前を小文字にそろえる（ge が実行ファイル名を小文字にするのと同じ。Work と work は
// 同じ名前）。変えたら changed が true。
func NormalizeName(n string) (norm string, changed bool) {
	t := strings.TrimSpace(n)
	norm = strings.ToLower(t)
	return norm, norm != t
}

// ValidateName はメールの名前を確かめる：英小文字・数字・-・_ だけ（大文字は NormalizeName で小文字に
// してから渡す）。空と「ge」（ge 本体の ~/.local/state/ge・~/.config/ge と重なる）、「default」（ge の
// 既定のワークスペース default.ge-workspace と重なる）は使えない。
func ValidateName(n string) error {
	switch {
	case n == "":
		return errors.New(i18n.T("gemail.name.empty"))
	case strings.EqualFold(n, "ge"):
		return errors.New(i18n.T("gemail.name.ge"))
	case strings.EqualFold(n, "default"):
		return errors.New(i18n.T("gemail.name.default"))
	case n != strings.ToLower(n):
		return errors.New(i18n.T("gemail.name.chars", "name", n))
	case !nameRE.MatchString(n):
		return errors.New(i18n.T("gemail.name.chars", "name", n))
	}
	return nil
}

var curName struct {
	sync.Mutex
	name string
}

// LastNameFile は最後に使ったメールの名前を記録するファイル（名前に依らない固定の場所：
// <状態の置き場所>/gemail/last-name、0600）。
func LastNameFile() (string, error) {
	base, err := stateBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, DefaultName, "last-name"), nil
}

// readLastName は記録した名前（無ければ ""）。検査に通らない・読めないときは "" と知らせる文。
func readLastName() (name, notice string) {
	path, err := LastNameFile()
	if err != nil {
		return "", ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ""
		}
		return "", i18n.T("gemail.name.lastbad", "path", path, "name", DefaultName)
	}
	n, _ := NormalizeName(string(b))
	if ValidateName(n) != nil {
		return "", i18n.T("gemail.name.lastbad", "path", path, "name", DefaultName)
	}
	return n, ""
}

// writeLastName は n を最後に使った名前として記録する。
func writeLastName(n string) error {
	path, err := LastNameFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".last-name-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(n + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// nameNotice は名前を決めたときに知らせること（記録が壊れていたなど）。最初の ESC x mail で出す。
var nameNotice string

// takeNameNotice は知らせることを返して消す。
func takeNameNotice() string {
	curName.Lock()
	defer curName.Unlock()
	s := nameNotice
	nameNotice = ""
	return s
}

// Name は今のメールの名前。初めは GEMAIL_NAME、無ければ最後に使った名前（ESC x mail 名前・
// mail-switch で切り替えたときに記録）、それも無ければ gemail。
func Name() string {
	curName.Lock()
	defer curName.Unlock()
	if curName.name == "" {
		curName.name = DefaultName
		if os.Getenv(NameEnv) == "" {
			if n, notice := readLastName(); n != "" {
				curName.name = n
			} else if notice != "" {
				nameNotice = notice
				gelog.Error("gemail: " + notice)
			}
		}
		if raw := os.Getenv(NameEnv); raw != "" {
			n, changed := NormalizeName(raw)
			if changed {
				gelog.Info("gemail: "+NameEnv+" is used in lower case", "name", raw, "as", n)
			}
			if err := ValidateName(n); err != nil {
				gelog.Error("gemail: "+NameEnv, "err", err)
			} else {
				curName.name = n
			}
		}
	}
	return curName.name
}

// setName はメールの名前を変える（確かめてから）。
func setName(n string) error {
	if err := ValidateName(n); err != nil {
		return err
	}
	curName.Lock()
	curName.name = n
	curName.Unlock()
	return nil
}

// stateBase は状態の置き場所（ge の状態ディレクトリ <置き場所>/<実行ファイル名> の親）。
func stateBase() (string, error) {
	dir, err := state.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Dir(dir), nil
}

// configPathFor は名前 n の設定ファイル。
func configPathFor(n string) string {
	if p := os.Getenv("GEMAIL_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "accounts.toml"
	}
	return filepath.Join(dir, n, "accounts.toml")
}

// stateDirFor は名前 n の状態ディレクトリ。
func stateDirFor(n string) (string, error) {
	if p := os.Getenv("GEMAIL_STATE_DIR"); p != "" {
		return p, nil
	}
	base, err := stateBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, n), nil
}

// ContactsDefault は今の名前のアドレス帳の既定の置き場所（$XDG_DATA_HOME/N/contacts）。
func ContactsDefault() (string, error) { return addressbook.DefaultPathFor(Name()) }

// KnownNames は使ったことのあるメールの名前（設定ファイルか画面のファイルがあるもの）と今の名前。
func KnownNames() []string {
	seen := map[string]bool{Name(): true}
	if dir, err := os.UserConfigDir(); err == nil {
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if ValidateName(e.Name()) != nil { // 大文字を含むもの（小文字にそろえる前のもの）も出さない
					continue
				}
				if _, err := os.Stat(filepath.Join(dir, e.Name(), "accounts.toml")); err == nil {
					seen[e.Name()] = true
				}
			}
		}
	}
	if base, err := stateBase(); err == nil {
		if ents, err := os.ReadDir(base); err == nil {
			for _, e := range ents {
				if ValidateName(e.Name()) != nil {
					continue
				}
				if _, err := os.Stat(filepath.Join(base, e.Name(), e.Name()+".ge-workspace")); err == nil {
					seen[e.Name()] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
