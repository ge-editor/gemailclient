// Package imaptest はテスト用の IMAP サーバー（自前の IMAP Provider と専用 Dovecot）と、
// 接続を途中で切れる TCP プロキシ。すべて 127.0.0.1 だけで動く。
package imaptest

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ge-editor/gemailclient/imapprovider"
	"github.com/ge-editor/gemailclient/internal/dovecottest"
)

// Server はテスト相手の IMAP サーバー。
type Server struct {
	Name     string // "provider" / "dovecot"
	Addr     string
	User     string
	Password string
	ObjectID bool   // OBJECTID（MAILBOXID）を返す
	Sort     bool   // SORT がある
	Maildir  string // 利用者の Maildir
}

const (
	providerUser = "me"
	providerPass = "secret"
)

var (
	hashOnce sync.Once
	hash     string
)

// StartProvider は一時ディレクトリの Maildir で IMAP Provider を起動する。
// tlsConfig があれば IMAPS で待ち受ける。
func StartProvider(t testing.TB, tlsConfig *tls.Config) *Server {
	t.Helper()
	hashOnce.Do(func() {
		h, err := imapprovider.HashPassword(providerPass)
		if err != nil {
			panic(err)
		}
		hash = h
	})
	root := filepath.Join(t.TempDir(), "Maildir")
	cfg := &imapprovider.Config{
		Listen: "127.0.0.1:0",
		Users:  []imapprovider.User{{Name: providerUser, PasswordHash: hash, Maildir: root}},
	}
	p, err := imapprovider.New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if tlsConfig != nil {
		l = tls.NewListener(l, tlsConfig)
	}
	go p.Serve(l)
	t.Cleanup(func() { p.Close() })
	return &Server{Name: "provider", Addr: addr, User: providerUser, Password: providerPass, ObjectID: true, Sort: true, Maildir: root}
}

// StartDovecot は専用 Dovecot（127.0.0.1:10143）を起動する。GEMAIL_DOVECOT_IT=1 でなければ Skip。
func StartDovecot(t *testing.T) *Server {
	t.Helper()
	e := dovecottest.Setup(t)
	e.Start(t)
	return &Server{Name: "dovecot", Addr: dovecottest.Addr, User: dovecottest.User, Password: dovecottest.Password,
		Sort: true, Maildir: e.Maildir}
}

// Proxy は addr への TCP プロキシ。Cut で今ある接続をすべて切る。
type Proxy struct {
	Addr  string
	l     net.Listener
	mu    sync.Mutex
	conns []net.Conn
	down  bool
}

// NewProxy は 127.0.0.1 の空きポートでプロキシを起動する。
func NewProxy(t testing.TB, target string) *Proxy {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{Addr: l.Addr().String(), l: l}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			down := p.down
			p.mu.Unlock()
			if down {
				c.Close()
				continue
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, s)
			p.mu.Unlock()
			go func() { io.Copy(s, c); s.Close() }()
			go func() { io.Copy(c, s); c.Close() }()
		}
	}()
	t.Cleanup(func() { l.Close(); p.Cut() })
	return p
}

// Cut は今ある接続をすべて切る。
func (p *Proxy) Cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

// SetDown が true の間は新しい接続をすぐ切る（サーバーが落ちている状態）。
func (p *Proxy) SetDown(down bool) {
	p.mu.Lock()
	p.down = down
	p.mu.Unlock()
}
