package account

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/smtp"
)

// 方式。
const (
	ModeProvider = "provider" // 方式 A：gemailclient の IMAP Provider（同じ機械、loopback）
	ModeExternal = "external" // 方式 B：外部の IMAP サーバー
)

// Config は設定ファイル全体（TOML）。リポジトリには入れない。
type Config struct {
	Accounts []Account `toml:"account"`
	// AddressBook はアドレス帳（vCard）の置き場所。
	AddressBook AddressBook `toml:"addressbook"`
	// UI は画面の設定。
	UI UI `toml:"ui"`
	// Compose は新しいメール・返信・転送に自動で入れるもの（全アカウントの既定）。
	Compose Compose `toml:"compose"`
	// Signatures は選んで入れられる署名。
	Signatures []Signature `toml:"signature"`
	// Templates は選んで本文に入れられる定型文。
	Templates []Template `toml:"template"`
}

// UI は画面の設定。
type UI struct {
	// KeyHints は各窓の下端にキー案内行を出すか（書かなければ出す）。
	KeyHints *bool `toml:"key_hints"`
	// SpecialNames は役割のあるメールボックス（INBOX・Drafts など）を画面の言語の名前（受信箱・下書き）で
	// 出すか（書かなければ出す）。false ならサーバーの名前のまま。
	SpecialNames *bool `toml:"special_names"`
	// Language は画面の言語（"ja"・"en"。"ja_JP.UTF-8" のような書き方も受ける）。空なら
	// LC_ALL・LC_MESSAGES・LANG から決める（i18n.Detect）。
	Language string `toml:"language"`
	// BodyLimit・HTMLLimit・RawLimit は本文の窓で一度に出す大きさの上限（"1MiB"、"512KiB"、バイト数）。
	// 超えた分は省いて、そのことを本文の最後に出す（C-c C-l で全部読み込む）。空なら 1MiB・2MiB・1MiB。
	BodyLimit string `toml:"body_limit"`
	HTMLLimit string `toml:"html_limit"`
	RawLimit  string `toml:"raw_limit"`
}

// 本文の窓の上限の既定値。
const (
	DefaultBodyLimit = 1 << 20
	DefaultHTMLLimit = 2 << 20
	DefaultRawLimit  = 1 << 20
)

// ParseSize は "1MiB"・"512KiB"・"2M"・"1048576" を バイト数にする（K・M・G は 1024 倍）。
func ParseSize(s string) (int64, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	mult := int64(1)
	for _, u := range []struct {
		suf string
		m   int64
	}{{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30}, {"kb", 1 << 10}, {"mb", 1 << 20}, {"gb", 1 << 30}, {"k", 1 << 10}, {"m", 1 << 20}, {"g", 1 << 30}, {"b", 1}} {
		if strings.HasSuffix(t, u.suf) {
			t, mult = strings.TrimSpace(strings.TrimSuffix(t, u.suf)), u.m
			break
		}
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("not a size: %q (1MiB, 512KiB, bytes)", s)
	}
	return n * mult, nil
}

// Limits は本文・HTML・原文の上限（書いていない・読めないものは既定値）。
func (u UI) Limits() (body, html, raw int64) {
	get := func(s string, def int64) int64 {
		if n, err := ParseSize(s); err == nil && strings.TrimSpace(s) != "" {
			return n
		}
		return def
	}
	return get(u.BodyLimit, DefaultBodyLimit), get(u.HTMLLimit, DefaultHTMLLimit), get(u.RawLimit, DefaultRawLimit)
}

// ShowSpecialNames は役割のあるメールボックスを画面の言語の名前で出すなら true（既定 true）。
func (u UI) ShowSpecialNames() bool { return u.SpecialNames == nil || *u.SpecialNames }

// ShowKeyHints はキー案内行を出すなら true（既定 true）。
func (u UI) ShowKeyHints() bool { return u.KeyHints == nil || *u.KeyHints }

// AddressBook はアドレス帳の設定。
type AddressBook struct {
	// Path はディレクトリ（1 連絡先 1 ファイル）か .vcf ファイル。空なら
	// $XDG_DATA_HOME/gemail/contacts（既定 ~/.local/share/gemail/contacts）。"~/" はホーム。
	Path string `toml:"path"`
	// AskOnSend は、送信のときにアドレス帳に無い宛先を登録するか聞くか（書かなければ聞く）。
	AskOnSend *bool `toml:"ask_on_send"`
}

// AskOnSendEnabled は送信のときにアドレス帳に無い宛先の登録を聞くなら true（既定 true）。
func (a AddressBook) AskOnSendEnabled() bool { return a.AskOnSend == nil || *a.AskOnSend }

// Account はアカウント 1 つ。
type Account struct {
	ID       string `toml:"id"`        // 短い名前（例 "home"）。英数字と . _ -
	Name     string `toml:"name"`      // 表示名
	Address  string `toml:"address"`   // 既定の差出人
	FromName string `toml:"from_name"` // 差出人の名前
	Mode     string `toml:"mode"`      // provider / external（既定 external）
	// Delete は削除の方式：trash（既定、ゴミ箱へ移動）/ mark（\Deleted を付けるだけ）/
	// expunge（\Deleted を付けてすぐ消す）。
	Delete string   `toml:"delete"`
	Watch  []string `toml:"watch"` // 見張るメールボックス（既定 ["INBOX"]）
	Trash  string   `toml:"trash"` // ゴミ箱が無いときに作る名前（既定 "Trash"）
	Sent   string   `toml:"sent"`  // 送信済みが無いときに作る名前（既定 "Sent"）
	// SendCharset は送るメールの文字コード：utf-8（既定）/ iso-2022-jp（表せない文字があれば
	// そのメールは UTF-8 で送り、送信の後に知らせる）。
	SendCharset string `toml:"send_charset"`
	// HideMailboxes が true なら、メールボックスの窓（maildirleaf）にこのアカウントを出さない。ほかの機能
	// （接続・送信・From の候補・返信の差出人など）は変わらない。いくつかのアカウントが 1 つの Maildir を
	// 共通に使うとき、同じ中身を並べないため。
	HideMailboxes bool    `toml:"hide_mailboxes"`
	IMAP          Server  `toml:"imap"`
	SMTP          *Server `toml:"smtp"` // 無ければ送信しない
	// Compose は全体の [compose] の上書き（書いたキーだけ）。
	Compose Compose `toml:"compose"`
}

// Server は IMAP / SMTP サーバー 1 つ。パスワードは password_env・password_file・
// keyring のどれか（password に平文で書くこともできるが勧めない）。
type Server struct {
	Server       string `toml:"server"`   // host:port
	Security     string `toml:"security"` // tls / starttls / none（none は loopback のみ）
	Username     string `toml:"username"`
	Auth         string `toml:"auth"` // IMAP: login / plain / xoauth2 / oauthbearer、SMTP: plain / login。空なら自動
	Password     string `toml:"password"`
	PasswordEnv  string `toml:"password_env"`
	PasswordFile string `toml:"password_file"`
	// Keyring が true なら OS のキーリング（Linux は secret-tool）から取る。属性は
	// service=gemailclient account=<id> protocol=imap|smtp。
	Keyring     bool     `toml:"keyring"`
	CAFile      string   `toml:"ca_file"`      // 追加で信頼する CA（自己署名のサーバー用）
	DisableCaps []string `toml:"disable_caps"` // IMAP のみ：使わない拡張
}

// LoadConfig は設定ファイルを読んで検証する（知らないキーはエラー）。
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

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Normalize は既定値を埋めて検証する。
func (c *Config) Normalize() error {
	c.AddressBook.Path = expandHome(strings.TrimSpace(c.AddressBook.Path))
	if p := c.AddressBook.Path; p != "" && !filepath.IsAbs(p) {
		return fmt.Errorf("addressbook: path must be absolute or start with ~/: %q", p)
	}
	if l := strings.TrimSpace(c.UI.Language); l != "" {
		if _, ok := i18n.Parse(l); !ok {
			return fmt.Errorf("ui: unknown language %q (ja, en)", l)
		}
	}
	for k, v := range map[string]string{"body_limit": c.UI.BodyLimit, "html_limit": c.UI.HTMLLimit, "raw_limit": c.UI.RawLimit} {
		if strings.TrimSpace(v) != "" {
			if _, err := ParseSize(v); err != nil {
				return fmt.Errorf("ui: %s: %w", k, err)
			}
		}
	}
	if err := c.normalizeCompose(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if !idRe.MatchString(a.ID) {
			return fmt.Errorf("account %q: id must match %s", a.ID, idRe)
		}
		if seen[a.ID] {
			return fmt.Errorf("account %q: duplicate id", a.ID)
		}
		seen[a.ID] = true
		if a.Mode == "" {
			a.Mode = ModeExternal
		}
		if a.Delete == "" {
			a.Delete = "trash"
		}
		if _, err := a.DeletePolicy(); err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		if _, err := smtp.ParseCharset(a.SendCharset); err != nil {
			return fmt.Errorf("account %s: %w", a.ID, err)
		}
		if a.Address != "" {
			if strings.ContainsAny(a.Address, "\r\n <>") || !strings.Contains(a.Address, "@") {
				return fmt.Errorf("account %s: invalid address %q", a.ID, a.Address)
			}
		}
		defSec := "tls"
		switch a.Mode {
		case ModeProvider:
			defSec = "none"
		case ModeExternal:
		default:
			return fmt.Errorf("account %s: mode must be provider or external", a.ID)
		}
		if err := a.IMAP.normalize(a.ID, "imap", defSec); err != nil {
			return err
		}
		if a.Mode == ModeProvider && !isLoopback(a.IMAP.host()) {
			return fmt.Errorf("account %s: mode provider needs a loopback imap server (the IMAP Provider)", a.ID)
		}
		switch strings.ToLower(a.IMAP.Auth) {
		case "", "login", "plain", "xoauth2", "oauthbearer":
		default:
			return fmt.Errorf("account %s: imap auth %q", a.ID, a.IMAP.Auth)
		}
		if a.SMTP != nil {
			if err := a.SMTP.normalize(a.ID, "smtp", "tls"); err != nil {
				return err
			}
			switch strings.ToLower(a.SMTP.Auth) {
			case "", "login", "plain":
			default:
				return fmt.Errorf("account %s: smtp auth %q", a.ID, a.SMTP.Auth)
			}
			if a.Address == "" {
				return fmt.Errorf("account %s: address is required to send", a.ID)
			}
		}
	}
	return nil
}

func (s *Server) host() string {
	h, _, _ := net.SplitHostPort(s.Server)
	return h
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func (s *Server) normalize(id, proto, defSec string) error {
	if _, _, err := net.SplitHostPort(s.Server); err != nil {
		return fmt.Errorf("account %s: %s server %q: %w", id, proto, s.Server, err)
	}
	if s.Security == "" {
		s.Security = defSec
	}
	switch s.Security {
	case "tls", "starttls":
	case "none":
		if !isLoopback(s.host()) {
			return fmt.Errorf("account %s: %s security = none is allowed only for a loopback server", id, proto)
		}
	default:
		return fmt.Errorf("account %s: %s security %q", id, proto, s.Security)
	}
	n := 0
	for _, set := range []bool{s.Password != "", s.PasswordEnv != "", s.PasswordFile != "", s.Keyring} {
		if set {
			n++
		}
	}
	oauth := strings.HasPrefix(strings.ToLower(s.Auth), "xoauth2") || strings.ToLower(s.Auth) == "oauthbearer"
	if !oauth && s.Username != "" && n != 1 {
		return fmt.Errorf("account %s: %s needs exactly one of password, password_env, password_file, keyring", id, proto)
	}
	s.PasswordFile = expandHome(s.PasswordFile)
	s.CAFile = expandHome(s.CAFile)
	return nil
}

// DeletePolicy は delete の値を mailcore.DeletePolicy にする。
func (a *Account) DeletePolicy() (mailcore.DeletePolicy, error) {
	switch a.Delete {
	case "", "trash":
		return mailcore.DeleteToTrash, nil
	case "mark":
		return mailcore.DeleteMark, nil
	case "expunge":
		return mailcore.DeleteMarkAndExpunge, nil
	}
	return 0, fmt.Errorf("delete must be trash, mark or expunge, not %q", a.Delete)
}

// KeyringCommand はキーリングからパスワードを取るコマンド（テストで差し替える）。
var KeyringCommand = "secret-tool"

// passwordFunc は呼ばれるたびにパスワードを取り出す関数を返す（メモリに持ち続けない）。
func (s *Server) passwordFunc(id, proto string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		switch {
		case s.PasswordEnv != "":
			p, ok := os.LookupEnv(s.PasswordEnv)
			if !ok || p == "" {
				return "", fmt.Errorf("account %s: %s: environment variable %s is not set", id, proto, s.PasswordEnv)
			}
			return p, nil
		case s.PasswordFile != "":
			b, err := os.ReadFile(s.PasswordFile)
			if err != nil {
				return "", fmt.Errorf("account %s: %s: password_file: %w", id, proto, err)
			}
			p, _, _ := strings.Cut(string(b), "\n")
			if p = strings.TrimRight(p, "\r"); p == "" {
				return "", fmt.Errorf("account %s: %s: password_file is empty", id, proto)
			}
			return p, nil
		case s.Keyring:
			if _, err := exec.LookPath(KeyringCommand); err != nil {
				return "", fmt.Errorf("account %s: %s: keyring: %s is not installed (use password_env or password_file)", id, proto, KeyringCommand)
			}
			out, err := exec.CommandContext(ctx, KeyringCommand, "lookup", "service", "gemailclient", "account", id, "protocol", proto).Output()
			if err != nil {
				return "", fmt.Errorf("account %s: %s: keyring lookup failed: %w", id, proto, err)
			}
			p := strings.TrimRight(string(out), "\r\n")
			if p == "" {
				return "", fmt.Errorf("account %s: %s: no password in the keyring", id, proto)
			}
			return p, nil
		case s.Password != "":
			return s.Password, nil
		}
		return "", errors.New("no password configured")
	}
}

// rootCAs はシステムの CA に CAFile を足したもの（CAFile が無ければ nil＝システムの CA）。
func (s *Server) rootCAs() (*x509.CertPool, error) {
	if s.CAFile == "" {
		return nil, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	b, err := os.ReadFile(s.CAFile)
	if err != nil {
		return nil, err
	}
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s: no certificates", s.CAFile)
	}
	return pool, nil
}

// SameStore は、同じメールの置き場所（IMAP の同じサーバーの同じ利用者）を使うアカウントの id（自分も
// 含む）を、アカウントごとに返す。1 つの Maildir を複数のアカウントで使うときのため。
func (c *Config) SameStore() map[mailcore.AccountID][]string {
	type store struct{ server, user string }
	by := map[store][]string{}
	for _, a := range c.Accounts {
		k := store{strings.ToLower(a.IMAP.Server), a.IMAP.Username}
		by[k] = append(by[k], a.ID)
	}
	out := map[mailcore.AccountID][]string{}
	for _, ids := range by {
		for _, id := range ids {
			out[mailcore.AccountID(id)] = ids
		}
	}
	return out
}
