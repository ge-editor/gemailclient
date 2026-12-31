package imapprovider

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/bcrypt"

	"github.com/ge-editor/gemailclient/pop3"
)

// DefaultListen は既定の待受アドレス。
const DefaultListen = "127.0.0.1:1143"

// DefaultSyncInterval は外部配送（new/ に入ったメール）を探す既定の間隔。
const DefaultSyncInterval = 10 * time.Second

// Config は Provider の設定。TOML で書く。
//
//	listen = "127.0.0.1:1143"
//	sync_interval = "10s"
//
//	[tls]                     # 省略すると TLS なし（loopback のみ可）
//	cert = "/path/cert.pem"
//	key = "/path/key.pem"
//	implicit = false          # true なら接続直後から TLS（IMAPS）、false なら STARTTLS
//
//	[[users]]
//	id = "me"                      # IMAP のログイン名
//	name = "自分"                  # 表示とログ用（省略可）
//	password_hash = "$2a$10$..."   # imapprovider hash-password で作る（bcrypt）
//	maildir = "~/Maildir"
type Config struct {
	Listen       string     `toml:"listen"`
	SyncInterval Duration   `toml:"sync_interval"`
	TLS          *TLSConfig `toml:"tls"`
	Users        []User     `toml:"users"`
	POP3         []POP3     `toml:"pop3"`
	// Debug が true なら IMAP の送受信をログに出す（パスワードも出るので注意）。
	Debug bool `toml:"debug"`
	// CacheDir はメールの一覧の情報（エンベロープ・BODYSTRUCTURE・大きさなど）のキャッシュを置く
	// ディレクトリ（<CacheDir>/<利用者>/<メールボックス>.cache）。"" ならディスクには置かない
	// （cmd/imapprovider は空のとき ~/.local/state/imapprovider/cache にする。"off" で置かない）。
	CacheDir string `toml:"cache_dir"`
	// CacheEntries はメモリに置くキャッシュの件数（0 なら DefaultCacheEntries、負ならメモリには置かない）。
	CacheEntries int `toml:"cache_entries"`
	// RulesFile は POP3 で取り込んだメールに当てる振り分けの規則（rules.toml、gemail と同じもの）。
	// "" なら使わない（cmd/imapprovider は空のとき設定ファイルと同じディレクトリの rules.toml にする。
	// "off" で使わない）。ファイルが無ければ規則なし。取得のたびに変わったか見て読み直す。
	RulesFile string `toml:"rules_file"`
	// SpamFile は迷惑メールのフィルタの設定（spam.toml、gemail と同じもの）。"" なら使わない
	// （cmd/imapprovider は空のとき設定ファイルと同じディレクトリの spam.toml にする。"off" で使わない）。
	// ファイルが無ければ判定しない。
	SpamFile string `toml:"spam_file"`
	// SpamDB と Contacts は学習データとアドレス帳の既定の場所（spam.toml の db・contacts が優先）。
	SpamDB   string `toml:"-"`
	Contacts string `toml:"-"`
}

// POP3 は POP3 アカウント 1 つ分。取得したメールは User の Maildir の INBOX に入る。
//
//	[[pop3]]
//	user = "me"                  # [[users]] の id
//	interval = "5m"              # 既定 5 分。0 にはできない。SIGUSR1 ですぐ取得する
//	id = "isp"                   # 対応表のファイル名（<Maildir>/gemail-pop3/isp.json）
//	name = "プロバイダー"        # 表示とログ用（省略可）
//	server = "pop.example.com:995"
//	security = "tls"             # tls / starttls / none（loopback のみ）
//	username = "alice"
//	password_file = "~/.config/gemail/isp.pass"   # か password_env。password も書けるが勧めない
//	delete = "after_days"        # never（既定）/ immediately / after_days
//	delete_after_days = 14
type POP3 struct {
	User     string   `toml:"user"`
	Interval Duration `toml:"interval"`
	// RulesAccount は振り分けの規則の account と比べる名前（空なら id）。gemail のアカウントの id に
	// そろえると、同じ規則を gemail と共用できる。
	RulesAccount string `toml:"rules_account"`
	pop3.Account
}

// DefaultPOP3Interval は POP3 の既定の取得間隔。
const DefaultPOP3Interval = 5 * time.Minute

// TLSConfig は TLS の設定。
type TLSConfig struct {
	Cert     string `toml:"cert"`
	Key      string `toml:"key"`
	Implicit bool   `toml:"implicit"`
}

// User は利用者 1 人分の設定。
type User struct {
	// ID は IMAP のログイン名で、[[pop3]] の user が指し、キャッシュの置き場所の名前にも使う。空なら Name
	// （id が無かった頃の設定）。
	ID           string `toml:"id"`
	Name         string `toml:"name"` // 表示とログ用（空なら ID）
	PasswordHash string `toml:"password_hash"`
	Maildir      string `toml:"maildir"`
}

// label はログに出す名前（id、名前が違えば「id (名前)」）。
func (u *User) label() string {
	if u.Name == "" || u.Name == u.ID {
		return u.ID
	}
	return u.ID + " (" + u.Name + ")"
}

// Duration は TOML で "10s" のように書ける time.Duration。
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	d.Duration = v
	return err
}

func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// LoadConfig は設定ファイルを読んで検証する。
func LoadConfig(path string) (*Config, error) {
	var c Config
	md, err := toml.DecodeFile(path, &c)
	if err != nil {
		return nil, err
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("%s: unknown keys %v", path, und)
	}
	if err := c.Normalize(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

// Normalize は既定値を埋め、"~" を展開し、設定を検証する。
func (c *Config) Normalize() error {
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.CacheEntries == 0 {
		c.CacheEntries = DefaultCacheEntries
	}
	if c.RulesFile != "" && c.RulesFile != "off" {
		c.RulesFile = expandHome(c.RulesFile)
	}
	if c.SpamFile != "" && c.SpamFile != "off" {
		c.SpamFile = expandHome(c.SpamFile)
	}
	if c.CacheDir != "" && c.CacheDir != "off" {
		c.CacheDir = expandHome(c.CacheDir)
	}
	if c.SyncInterval.Duration == 0 {
		c.SyncInterval.Duration = DefaultSyncInterval
	}
	if c.SyncInterval.Duration < 0 {
		return errors.New("sync_interval must be positive")
	}
	if c.TLS != nil {
		if c.TLS.Cert == "" || c.TLS.Key == "" {
			return errors.New("tls: cert and key are required")
		}
		c.TLS.Cert = expandHome(c.TLS.Cert)
		c.TLS.Key = expandHome(c.TLS.Key)
	} else if !IsLoopback(c.Listen) {
		return fmt.Errorf("listen %s: plaintext IMAP is allowed only on a loopback address; configure [tls]", c.Listen)
	}
	if len(c.Users) == 0 {
		return errors.New("no users")
	}
	seen := map[string]bool{}
	for i := range c.Users {
		u := &c.Users[i]
		if u.ID == "" {
			u.ID = u.Name
		}
		if u.Name == "" {
			u.Name = u.ID
		}
		if strings.ContainsFunc(u.Name, unicode.IsControl) {
			return fmt.Errorf("users[%d]: name must be one line", i)
		}
		if u.ID == "" || u.PasswordHash == "" || u.Maildir == "" {
			return fmt.Errorf("users[%d]: id, password_hash and maildir are required", i)
		}
		if seen[u.ID] {
			return fmt.Errorf("users[%d]: duplicate id %q (id defaults to name)", i, u.ID)
		}
		seen[u.ID] = true
		if _, err := bcrypt.Cost([]byte(u.PasswordHash)); err != nil {
			return fmt.Errorf("users[%d]: password_hash is not a bcrypt hash: %w", i, err)
		}
		u.Maildir = expandHome(u.Maildir)
		if !filepath.IsAbs(u.Maildir) {
			return fmt.Errorf("users[%d]: maildir must be an absolute path", i)
		}
	}
	ids := map[string]bool{}
	for i := range c.POP3 {
		a := &c.POP3[i]
		if !seen[a.User] {
			return fmt.Errorf("pop3[%d]: unknown user %q (user is the id of a [[users]] entry)", i, a.User)
		}
		if a.Interval.Duration == 0 {
			a.Interval.Duration = DefaultPOP3Interval
		}
		if a.Interval.Duration < 0 {
			return fmt.Errorf("pop3[%d]: interval must be positive", i)
		}
		a.PasswordFile = expandHome(a.PasswordFile)
		a.CAFile = expandHome(a.CAFile)
		if err := a.Account.Validate(); err != nil {
			return err
		}
		if ids[a.ID] {
			return fmt.Errorf("pop3[%d]: duplicate id %q (id defaults to name)", i, a.ID)
		}
		ids[a.ID] = true
	}
	return nil
}

// IsLoopback は待受アドレスが loopback（127.0.0.0/8、::1、localhost）か調べる。
func IsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// HashPassword はパスワードを bcrypt でハッシュにする（設定ファイルの password_hash 用）。
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}
