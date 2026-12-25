package imapclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-sasl"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Security は接続の保護の仕方。
type Security string

const (
	SecurityTLS      Security = "tls"      // 接続直後から TLS（IMAPS、既定のポート 993）
	SecurityStartTLS Security = "starttls" // STARTTLS（ポート 143）
	SecurityNone     Security = "none"     // 平文。loopback のサーバーにだけ使える
)

// 認証方式。
const (
	AuthAuto        = ""            // AUTH=PLAIN があれば PLAIN、無ければ LOGIN
	AuthLogin       = "login"       // LOGIN コマンド
	AuthPlain       = "plain"       // AUTHENTICATE PLAIN
	AuthXOAuth2     = "xoauth2"     // AUTHENTICATE XOAUTH2（トークンは TokenSource）
	AuthOAuthBearer = "oauthbearer" // AUTHENTICATE OAUTHBEARER（RFC 7628）
)

// TokenSource は OAuth2 のアクセストークンを返す。トークンの取得・更新（実際の
// OAuth のフロー）は呼び出し側の責任で、この Backend は受け取ったトークンを送るだけ。
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// Config は 1 アカウント分の IMAP 接続の設定。
type Config struct {
	Server   string // host:port
	Security Security
	Username string
	Auth     string
	// Password はパスワードを返す（Auth が login / plain / 自動のとき）。
	Password func(ctx context.Context) (string, error)
	// Token は OAuth2 のトークンを返す（Auth が xoauth2 / oauthbearer のとき）。
	Token TokenSource
	// RootCAs は信頼する CA（nil ならシステムの CA）。証明書の検証を切る設定は無い。
	RootCAs *x509.CertPool
	// DisableCaps はサーバーが広告していても使わない拡張（"MOVE"、"UIDPLUS"、"OBJECTID"、
	// "IDLE"、"SORT" など）。サーバーの不具合の回避とテスト用。
	DisableCaps []string
	// PollInterval は IDLE が無いときの NOOP の間隔、IDLE 中に他のメールボックスの
	// STATUS を見る間隔（既定 1 分）。
	PollInterval time.Duration
	// IdleRestart は IDLE を張り直す間隔（既定 25 分。RFC 9051 は 29 分以内）。
	IdleRestart time.Duration
	// Timeout は接続・認証の上限（既定 30 秒）。
	Timeout time.Duration
	Logger  *log.Logger
	// Debug があれば IMAP のやりとりを書く（パスワードも含むので注意）。
	Debug io.Writer
}

// Backend は mailcore.Backend の IMAP 実装。
//
// コマンド用の接続 1 本を mutex で順番に使う（IMAP の SELECT 状態が接続ごとなので）。
// 更新通知（Watch）は呼ぶたびに専用の接続を張る。どのメソッドも ctx が取り消されると
// コマンド用の接続を閉じて KindCanceled を返す（次の呼び出しで張り直す）。
type Backend struct {
	cfg    Config
	host   string
	logger *log.Logger

	mu       sync.Mutex // コマンド用の接続
	c        *imapclient.Client
	caps     imap.CapSet
	bcaps    mailcore.BackendCaps
	delim    rune
	selected string // 選択中のメールボックス（空なら無し）
	selUV    uint32

	cache *summaryCache

	watchReady func() // テスト用：Watch が見張りを始めたら呼ぶ
}

var _ mailcore.Backend = (*Backend)(nil)

// New は Backend を作る（接続はしない）。
func New(cfg Config) (*Backend, error) {
	host, _, err := net.SplitHostPort(cfg.Server)
	if err != nil {
		return nil, fmt.Errorf("imapclient: server: %w", err)
	}
	if cfg.Security == "" {
		cfg.Security = SecurityTLS
	}
	switch cfg.Security {
	case SecurityTLS, SecurityStartTLS:
	case SecurityNone:
		if !isLoopback(host) {
			return nil, errors.New("imapclient: security = none is allowed only for a loopback server")
		}
	default:
		return nil, fmt.Errorf("imapclient: unknown security %q", cfg.Security)
	}
	switch strings.ToLower(cfg.Auth) {
	case AuthAuto, AuthLogin, AuthPlain:
		if cfg.Password == nil {
			return nil, errors.New("imapclient: Password is required")
		}
	case AuthXOAuth2, AuthOAuthBearer:
		if cfg.Token == nil {
			return nil, errors.New("imapclient: Token is required for OAuth2")
		}
	default:
		return nil, fmt.Errorf("imapclient: unknown auth %q", cfg.Auth)
	}
	cfg.Auth = strings.ToLower(cfg.Auth)
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Minute
	}
	if cfg.IdleRestart <= 0 {
		cfg.IdleRestart = 25 * time.Minute
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "imapclient: ", log.LstdFlags)
	}
	return &Backend{cfg: cfg, host: host, logger: cfg.Logger, delim: '/', cache: newSummaryCache(20000)}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ---- 接続 ----

// dial は接続して認証した Client を返す。h は非請求応答の受け手（Watch 用、nil 可）。
func (b *Backend) dial(ctx context.Context, h *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, b.cfg.Timeout)
	defer cancel()
	opts := &imapclient.Options{
		TLSConfig:             &tls.Config{ServerName: b.host, RootCAs: b.cfg.RootCAs, MinVersion: tls.VersionTLS12},
		WordDecoder:           &mime.WordDecoder{CharsetReader: charset.Reader},
		UnilateralDataHandler: h,
		DebugWriter:           b.cfg.Debug,
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", b.cfg.Server)
	if err != nil {
		return nil, wrapErr("Connect", err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var c *imapclient.Client
	switch b.cfg.Security {
	case SecurityTLS:
		tc := tls.Client(conn, opts.TLSConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, wrapErr("Connect", err)
		}
		c = imapclient.New(tc, opts)
	case SecurityStartTLS:
		// サーバーが STARTTLS を広告していなければ失敗する（平文で認証しない）
		c, err = imapclient.NewStartTLS(conn, opts)
		if err != nil {
			conn.Close()
			e := wrapErr("Connect", ctxErr(ctx, err))
			if mailcore.KindOf(e) == mailcore.KindInternal && strings.Contains(err.Error(), "STARTTLS") {
				e = &mailcore.Error{Kind: mailcore.KindUnsupported, Op: "Connect", Err: err}
			}
			return nil, e
		}
	default:
		c = imapclient.New(conn, opts)
	}
	if err := c.WaitGreeting(); err != nil {
		c.Close()
		if ctx.Err() != nil {
			return nil, wrapErr("Connect", ctx.Err())
		}
		return nil, &mailcore.Error{Kind: mailcore.KindUnavailable, Op: "Connect", Err: err}
	}
	if err := b.login(ctx, c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (b *Backend) login(ctx context.Context, c *imapclient.Client) error {
	caps := c.Caps()
	if caps == nil {
		var err error
		if caps, err = c.Capability().Wait(); err != nil {
			return wrapErr("Connect", err)
		}
	}
	var err error
	switch b.cfg.Auth {
	case AuthXOAuth2, AuthOAuthBearer:
		tok, terr := b.cfg.Token.Token(ctx)
		if terr != nil {
			return &mailcore.Error{Kind: mailcore.KindAuth, Op: "Connect", Err: terr}
		}
		if b.cfg.Auth == AuthXOAuth2 {
			err = c.Authenticate(&xoauth2Client{user: b.cfg.Username, token: tok})
		} else {
			err = c.Authenticate(sasl.NewOAuthBearerClient(&sasl.OAuthBearerOptions{Username: b.cfg.Username, Token: tok, Host: b.host}))
		}
	default:
		pass, perr := b.cfg.Password(ctx)
		if perr != nil {
			return &mailcore.Error{Kind: mailcore.KindAuth, Op: "Connect", Err: perr}
		}
		plain := b.cfg.Auth == AuthPlain || (b.cfg.Auth == AuthAuto && caps.Has(imap.Cap("AUTH=PLAIN")))
		if plain {
			err = c.Authenticate(sasl.NewPlainClient("", b.cfg.Username, pass))
		} else {
			if caps.Has(imap.CapLoginDisabled) {
				return &mailcore.Error{Kind: mailcore.KindAuth, Op: "Connect", Err: errors.New("server disables LOGIN")}
			}
			err = c.Login(b.cfg.Username, pass).Wait()
		}
	}
	if err != nil {
		var ie *imap.Error
		if errors.As(err, &ie) {
			return &mailcore.Error{Kind: mailcore.KindAuth, Op: "Connect", Err: err}
		}
		return wrapErr("Connect", ctxErr(ctx, err))
	}
	return nil
}

// capsOf はサーバーの CAPABILITY から DisableCaps を除いたもの。
func (b *Backend) capsOf(c *imapclient.Client) imap.CapSet {
	caps := c.Caps().Copy()
	if len(caps) == 0 {
		if cs, err := c.Capability().Wait(); err == nil {
			caps = cs.Copy()
		}
	}
	for _, d := range b.cfg.DisableCaps {
		delete(caps, imap.Cap(strings.ToUpper(d)))
	}
	return caps
}

func toBackendCaps(caps imap.CapSet) mailcore.BackendCaps {
	has := func(c imap.Cap) bool { _, ok := caps[c]; return ok }
	rev2 := has(imap.CapIMAP4rev2)
	return mailcore.BackendCaps{
		Sort:       has(imap.CapSort),
		Move:       has(imap.CapMove) || rev2,
		UIDPlus:    has(imap.CapUIDPlus) || rev2,
		CondStore:  has(imap.CapCondStore),
		SpecialUse: has(imap.CapSpecialUse),
		Notify:     false, // NOTIFY は使っていない
		Preview:    false,
		ObjectID:   has(imap.CapObjectID),
	}
}

func (b *Backend) has(c imap.Cap) bool {
	_, ok := b.caps[c]
	return ok
}

// Connect はコマンド用の接続を張る（張ってあれば何もしない）。
func (b *Backend) Connect(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connectLocked(ctx)
}

func (b *Backend) connectLocked(ctx context.Context) error {
	if b.c != nil {
		select {
		case <-b.c.Closed():
			b.c = nil
		default:
			return nil
		}
	}
	c, err := b.dial(ctx, nil)
	if err != nil {
		return err
	}
	b.c = c
	b.caps = b.capsOf(c)
	b.bcaps = toBackendCaps(b.caps)
	b.selected, b.selUV = "", 0
	// 区切り文字
	if l, err := c.List("", "", nil).Collect(); err == nil && len(l) > 0 && l[0].Delim != 0 {
		b.delim = l[0].Delim
	}
	return nil
}

// Capabilities は最後に接続したときのサーバーの能力（未接続ならゼロ値）。
func (b *Backend) Capabilities() mailcore.BackendCaps {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bcaps
}

func (b *Backend) Delimiter() rune {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.delim
}

func (b *Backend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.c != nil {
		b.c.Logout().Wait()
		b.c.Close()
		b.c = nil
	}
	return nil
}

// do は接続を確保して f を呼ぶ。読むだけの操作（retry）は、接続が古くて切れていたら
// 1 度だけ張り直してやり直す。ctx が取り消されたら接続を閉じる。
func (b *Backend) do(ctx context.Context, op string, retry bool, f func(c *imapclient.Client) error) error {
	if err := ctx.Err(); err != nil {
		return &mailcore.Error{Kind: mailcore.KindCanceled, Op: op, Err: err}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for attempt := 0; ; attempt++ {
		if err := b.connectLocked(ctx); err != nil {
			return withOp(err, op)
		}
		c := b.c
		stop := context.AfterFunc(ctx, func() { c.Close() })
		err := f(c)
		stopped := stop()
		if err == nil {
			return nil
		}
		if !stopped || ctx.Err() != nil {
			b.drop()
			return &mailcore.Error{Kind: mailcore.KindCanceled, Op: op, Err: ctx.Err()}
		}
		if isConnErr(c, err) {
			b.drop()
			if retry && attempt == 0 {
				continue
			}
		}
		return wrapErr(op, err)
	}
}

func (b *Backend) drop() {
	if b.c != nil {
		b.c.Close()
		b.c = nil
	}
	b.selected, b.selUV = "", 0
}

// isConnErr は接続が切れたことによるエラーか。
func isConnErr(c *imapclient.Client, err error) bool {
	var ie *imap.Error
	if errors.As(err, &ie) {
		return false
	}
	var me *mailcore.Error
	if errors.As(err, &me) {
		return me.Kind == mailcore.KindUnavailable
	}
	select {
	case <-c.Closed():
		return true
	default:
	}
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed)
}

// selectBox は name を選択する。uv が 0 でなく、UIDVALIDITY が違えば KindStale。
func (b *Backend) selectBox(c *imapclient.Client, name mailcore.MailboxName, uv uint32) (*imap.SelectData, error) {
	if b.selected == string(name) && b.selUV != 0 {
		if uv != 0 && uv != b.selUV {
			return nil, &mailcore.Error{Kind: mailcore.KindStale, Err: fmt.Errorf("UIDVALIDITY of %q is %d, not %d", name, b.selUV, uv)}
		}
		return nil, nil
	}
	b.selected, b.selUV = "", 0
	d, err := c.Select(string(name), nil).Wait()
	if err != nil {
		return nil, err
	}
	b.selected, b.selUV = string(name), d.UIDValidity
	if uv != 0 && uv != d.UIDValidity {
		return d, &mailcore.Error{Kind: mailcore.KindStale, Err: fmt.Errorf("UIDVALIDITY of %q is %d, not %d", name, d.UIDValidity, uv)}
	}
	return d, nil
}

// ---- エラー ----

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func withOp(err error, op string) error {
	var me *mailcore.Error
	if errors.As(err, &me) {
		e := *me
		e.Op = op
		return &e
	}
	return err
}

// wrapErr は IMAP・ネットワークのエラーを *mailcore.Error にする。
func wrapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var me *mailcore.Error
	if errors.As(err, &me) {
		if me.Op == "" {
			return withOp(err, op)
		}
		return err
	}
	kind := mailcore.KindInternal
	var ie *imap.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		kind = mailcore.KindCanceled
	case errors.As(err, &ie):
		switch ie.Code {
		case imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed, imap.ResponseCodeExpired:
			kind = mailcore.KindAuth
		case imap.ResponseCodeNonExistent, imap.ResponseCodeTryCreate:
			kind = mailcore.KindNotFound
		case imap.ResponseCodeAlreadyExists:
			kind = mailcore.KindExists
		case imap.ResponseCodeOverQuota, imap.ResponseCodeLimit:
			kind = mailcore.KindNoSpace
		case imap.ResponseCodeNoPerm:
			kind = mailcore.KindReadOnly
		case imap.ResponseCodeUnavailable, imap.ResponseCodeInUse:
			kind = mailcore.KindUnavailable
		case imap.ResponseCodeCannot:
			kind = mailcore.KindInvalid
		default:
			// コードの無い NO。名前の無いメールボックスは本文で判断する
			t := strings.ToLower(ie.Text)
			switch {
			case strings.Contains(t, "exist") && (strings.Contains(t, "not") || strings.Contains(t, "n't") || strings.Contains(t, "no such")),
				strings.Contains(t, "unknown mailbox"), strings.Contains(t, "no such"):
				kind = mailcore.KindNotFound
			case strings.Contains(t, "already exists"):
				kind = mailcore.KindExists
			}
		}
	default:
		var ne net.Error
		var ue x509.UnknownAuthorityError
		var he x509.HostnameError
		var ce *tls.CertificateVerificationError
		switch {
		case errors.As(err, &ce), errors.As(err, &ue), errors.As(err, &he):
			kind = mailcore.KindUnavailable
		case errors.As(err, &ne), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
			kind = mailcore.KindUnavailable
		}
	}
	return &mailcore.Error{Kind: kind, Op: op, Err: err}
}

// xoauth2Client は SASL XOAUTH2（Google・Microsoft の方式）。
type xoauth2Client struct{ user, token string }

func (x *xoauth2Client) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + x.user + "\x01auth=Bearer " + x.token + "\x01\x01"), nil
}

// Next はサーバーのエラー（JSON）への応答。空を返すとサーバーが NO で終える。
func (x *xoauth2Client) Next([]byte) ([]byte, error) { return []byte{}, nil }
