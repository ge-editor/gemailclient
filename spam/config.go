package spam

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// FileName は設定ファイルの名前（accounts.toml・imapprovider.toml と同じディレクトリに置く）。
const FileName = "spam.toml"

// DBName は学習データのファイルの名前（メールの名前ごとの状態ディレクトリに置く）。
const DBName = "spam.db"

// Mode は判定の使い方。
type Mode string

const (
	ModeOff   Mode = "off"   // 判定も学習もしない
	ModeScore Mode = "score" // 印（? と J）を付けるだけで動かさない
	ModeMove  Mode = "move"  // 迷惑メールと判定したものを迷惑メールのメールボックスに移す
)

// Config は spam.toml。
type Config struct {
	Mode Mode `toml:"mode"`
	// SpamCutoff 以上なら迷惑、HamCutoff 以下なら正常、その間は不明。
	SpamCutoff float64 `toml:"spam_cutoff"`
	HamCutoff  float64 `toml:"ham_cutoff"`
	// MinMessages は迷惑と正常をそれぞれ何通学ぶまで、判定をログに書くだけにするか。
	MinMessages int `toml:"min_messages"`
	// TrustContacts ならアドレス帳にある差出人のメールは判定しない。
	TrustContacts bool `toml:"trust_contacts"`
	// Contacts はアドレス帳の場所（空なら既定の場所。gemail では accounts.toml の [addressbook] path）。
	Contacts string `toml:"contacts"`
	// AuthServer は Authentication-Results を信じるサーバーの名前（空なら使わない）。
	AuthServer string `toml:"auth_server"`
	// DB は学習データの場所（空なら既定の場所）。
	DB string `toml:"db"`
}

func defaults() Config {
	return Config{Mode: ModeScore, SpamCutoff: spamCutoff, HamCutoff: hamCutoff, MinMessages: 50, TrustContacts: true}
}

// LoadConfig は spam.toml を読む。書いていないキーは既定値。
func LoadConfig(path string) (Config, error) {
	c := defaults()
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		return Config{}, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		return Config{}, fmt.Errorf("%s: unknown keys %v", path, und)
	}
	if err := c.check(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c *Config) check() error {
	switch c.Mode {
	case ModeOff, ModeScore, ModeMove:
	default:
		return fmt.Errorf("mode %q: must be off, score or move", c.Mode)
	}
	if !(0 <= c.HamCutoff && c.HamCutoff < c.SpamCutoff && c.SpamCutoff <= 1) {
		return errors.New("ham_cutoff and spam_cutoff must satisfy 0 <= ham_cutoff < spam_cutoff <= 1")
	}
	if c.MinMessages < 1 {
		return errors.New("min_messages must be 1 or more")
	}
	for _, p := range []*string{&c.Contacts, &c.DB} {
		if *p == "~" || strings.HasPrefix(*p, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			*p = filepath.Join(home, (*p)[1:])
		}
		if *p != "" && !filepath.IsAbs(*p) {
			return fmt.Errorf("%q must be an absolute path or start with ~/", *p)
		}
	}
	return nil
}

// DefaultDB はメールの名前 name の学習データの既定の場所：GEMAIL_STATE_DIR、$XDG_STATE_HOME/name、
// ~/.local/state/name のどれかの下の spam.db（gemail の状態ディレクトリと同じ）。決められなければ ""。
func DefaultDB(name string) string {
	if d := os.Getenv("GEMAIL_STATE_DIR"); d != "" {
		return filepath.Join(d, DBName)
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, name, DBName)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", name, DBName)
}
