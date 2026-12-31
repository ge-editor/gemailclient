package pop3

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"unicode"
)

// DeletePolicy はサーバーのメールをいつ消すか。
type DeletePolicy string

const (
	DeleteNever       DeletePolicy = "never"       // 消さない（既定）
	DeleteImmediately DeletePolicy = "immediately" // 保存して対応表を書いたら、同じセッションで消す
	DeleteAfterDays   DeletePolicy = "after_days"  // 取得してから DeleteAfterDays 日たったら消す
)

// Account は POP3 アカウント 1 つ分の設定（imapprovider の設定ファイルの [[pop3]] に書く）。
type Account struct {
	// ID は対応表のファイル名に使い、規則の account とも比べる（英数字と - _ .）。空なら Name（id が無かった頃の
	// 設定の対応表をそのまま使う）。変えると対応表が別になり、サーバーにあるメールを全部取り直す。
	ID       string   `toml:"id"`
	Name     string   `toml:"name"`     // 表示とログ用（空なら ID）
	Server   string   `toml:"server"`   // host:port
	Security Security `toml:"security"` // tls（既定）/ starttls / none（loopback のみ）
	Username string   `toml:"username"`
	// パスワードはどれか 1 つ。設定ファイルに平文で置かない password_env / password_file を勧める。
	Password     string `toml:"password"`
	PasswordEnv  string `toml:"password_env"`  // 環境変数の名前
	PasswordFile string `toml:"password_file"` // 1 行目がパスワードのファイル（0600 にする）
	APOP         bool   `toml:"apop"`
	// CAFile は追加で信頼する CA 証明書（PEM）。自己署名のサーバー用。証明書の検証は常に行う。
	CAFile          string       `toml:"ca_file"`
	Delete          DeletePolicy `toml:"delete"`
	DeleteAfterDays int          `toml:"delete_after_days"`
}

var accountIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Label は表示とログに出す名前（id、名前が違えば「id (名前)」）。
func (a *Account) Label() string {
	if a.Name == "" || a.Name == a.ID {
		return a.ID
	}
	return a.ID + " (" + a.Name + ")"
}

// Validate は既定値を埋めて設定を検証する。
func (a *Account) Validate() error {
	if a.ID == "" {
		a.ID = a.Name
	}
	if a.Name == "" {
		a.Name = a.ID
	}
	if !accountIDRe.MatchString(a.ID) {
		return fmt.Errorf("pop3: account id %q must be letters, digits, '.', '_' or '-' (id defaults to name)", a.ID)
	}
	if strings.ContainsFunc(a.Name, unicode.IsControl) {
		return fmt.Errorf("pop3 %s: name must be one line", a.ID)
	}
	host, _, err := net.SplitHostPort(a.Server)
	if err != nil {
		return fmt.Errorf("pop3 %s: server: %w", a.Label(), err)
	}
	if a.Security == "" {
		a.Security = SecurityTLS
	}
	switch a.Security {
	case SecurityTLS, SecurityStartTLS:
	case SecurityNone:
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("pop3 %s: security = none is allowed only for a loopback server", a.Label())
		}
	default:
		return fmt.Errorf("pop3 %s: unknown security %q", a.Label(), a.Security)
	}
	if a.Username == "" {
		return fmt.Errorf("pop3 %s: username is required", a.Label())
	}
	n := 0
	for _, s := range []string{a.Password, a.PasswordEnv, a.PasswordFile} {
		if s != "" {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("pop3 %s: set exactly one of password, password_env, password_file", a.Label())
	}
	if a.Delete == "" {
		a.Delete = DeleteNever
	}
	switch a.Delete {
	case DeleteNever, DeleteImmediately:
	case DeleteAfterDays:
		if a.DeleteAfterDays <= 0 {
			return fmt.Errorf("pop3 %s: delete_after_days must be positive", a.Label())
		}
	default:
		return fmt.Errorf("pop3 %s: unknown delete policy %q", a.Label(), a.Delete)
	}
	return nil
}

// password はパスワードを取り出す（環境変数・ファイルは取得のたびに読む）。
func (a *Account) password() (string, error) {
	switch {
	case a.PasswordEnv != "":
		p, ok := os.LookupEnv(a.PasswordEnv)
		if !ok || p == "" {
			return "", fmt.Errorf("pop3 %s: environment variable %s is not set", a.Label(), a.PasswordEnv)
		}
		return p, nil
	case a.PasswordFile != "":
		b, err := os.ReadFile(a.PasswordFile)
		if err != nil {
			return "", fmt.Errorf("pop3 %s: password_file: %w", a.Label(), err)
		}
		p, _, _ := strings.Cut(string(b), "\n")
		p = strings.TrimRight(p, "\r")
		if p == "" {
			return "", fmt.Errorf("pop3 %s: password_file is empty", a.Label())
		}
		return p, nil
	}
	if a.Password == "" {
		return "", errors.New("pop3: no password")
	}
	return a.Password, nil
}

func (a *Account) tlsConfig() (*tls.Config, error) {
	conf := &tls.Config{MinVersion: tls.VersionTLS12}
	if a.CAFile != "" {
		pem, err := os.ReadFile(a.CAFile)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("pop3 %s: no certificate in ca_file", a.Label())
		}
		conf.RootCAs = pool
	}
	return conf, nil
}
