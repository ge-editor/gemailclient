package imapprovider

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	_ "github.com/emersion/go-message/charset" // ISO-2022-JP などを SEARCH で読むため

	"github.com/ge-editor/gemailclient/pop3"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/spam"
)

// Provider は Maildir を IMAP で提供するサーバー。Maildir ごとに 1 つだけ動かし、
// 動いている間は Dovecot など他の IMAP サーバーに同じ Maildir を書かせない。
type Provider struct {
	cfg    *Config
	rules  *rules.Source
	spam   *spam.Filter
	users  map[string]*user
	server *imapserver.Server
	logger *log.Logger

	fetchers []*fetcher

	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	// 接続ごとのセッション。imapserver.Server.Close は接続を閉じるだけで、処理中のコマンドと
	// セッションの後始末が終わるのを待たないので、Close はここで待つ（Close が戻ったあとに
	// Maildir へ書かないように）。
	sessMu   sync.Mutex
	sessions map[*session]struct{}
	sessWG   sync.WaitGroup
	closing  bool
	mem      *memCache // 一覧の情報のメモリのキャッシュ（全利用者で共有）
}

// Caps は広告する拡張。IMAP4rev1 に UIDPLUS・MOVE・OBJECTID・SORT などを足したもの。
var Caps = imap.CapSet{
	imap.CapIMAP4rev1:    {},
	imap.CapNamespace:    {},
	imap.CapUIDPlus:      {},
	imap.CapMove:         {},
	imap.CapChildren:     {},
	imap.CapListExtended: {},
	imap.CapListStatus:   {},
	imap.CapStatusSize:   {},
	imap.CapSpecialUse:   {},
	imap.CapObjectID:     {},
	imap.CapSort:         {}, // RFC 5256（go-imap のフォークの imapserver.SessionSort）
}

// New は設定から Provider を作り、各利用者の Maildir を Sync する。
func New(cfg *Config, logger *log.Logger) (*Provider, error) {
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = log.New(os.Stderr, "imapprovider: ", log.LstdFlags)
	}
	p := &Provider{cfg: cfg, users: map[string]*user{}, logger: logger, stop: make(chan struct{}),
		sessions: map[*session]struct{}{}, mem: newMemCache(cfg.CacheEntries)}
	p.rules = newRulesFile(cfg.RulesFile, logger)
	p.spam = spam.New(spam.Options{ConfigPath: cfg.SpamFile, DB: cfg.SpamDB, Contacts: cfg.Contacts, Logf: logger.Printf})
	for _, uc := range cfg.Users {
		u, err := newUser(uc)
		if err == nil {
			u.cacheDir, u.mem, u.logf = cfg.CacheDir, p.mem, logger.Printf
		}
		if err != nil {
			return nil, fmt.Errorf("user %s: %w", uc.label(), err)
		}
		if err := u.syncAll(); err != nil {
			return nil, fmt.Errorf("user %s: sync: %w", uc.label(), err)
		}
		p.users[uc.ID] = u
	}
	opts := &imapserver.Options{
		NewSession: func(c *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			s := &session{p: p, conn: c}
			if !p.addSession(s) {
				return nil, nil, &imap.Error{Type: imap.StatusResponseTypeBye, Text: "server shutting down"}
			}
			return s, nil, nil
		},
		Caps:   Caps,
		Logger: logger,
		// 平文の認証は loopback でだけ許す（TLS なしで loopback 以外は Normalize が拒否する）
		InsecureAuth: IsLoopback(cfg.Listen),
	}
	if cfg.TLS != nil {
		cert, err := tls.LoadX509KeyPair(cfg.TLS.Cert, cfg.TLS.Key)
		if err != nil {
			return nil, err
		}
		tc := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		if !cfg.TLS.Implicit {
			opts.TLSConfig = tc // STARTTLS
		}
	}
	if cfg.Debug {
		opts.DebugWriter = debugWriter{logger}
	}
	p.server = imapserver.New(opts)
	for _, pc := range cfg.POP3 {
		u := p.users[pc.User]
		f, err := pop3.NewFetcher(pc.Account, u.store, logger)
		if err != nil {
			return nil, err
		}
		f.OnDeliver = u.refreshMailboxes
		f.Rules = p.rules.Get
		f.RulesAccount = pc.RulesAccount
		f.Judge = p.judge
		p.fetchers = append(p.fetchers, &fetcher{f: f, interval: pc.Interval.Duration, now: make(chan chan struct{}, 1)})
	}
	p.wg.Add(1)
	go p.syncLoop()
	for _, f := range p.fetchers {
		p.wg.Add(1)
		go p.fetchLoop(f)
	}
	return p, nil
}

type debugWriter struct{ l *log.Logger }

func (w debugWriter) Write(b []byte) (int, error) { w.l.Printf("%s", b); return len(b), nil }

var _ io.Writer = debugWriter{}

// Listen は設定の待受アドレスで待ち受ける（implicit TLS なら TLS で）。
func (p *Provider) Listen() (net.Listener, error) {
	if p.cfg.TLS != nil && p.cfg.TLS.Implicit {
		cert, err := tls.LoadX509KeyPair(p.cfg.TLS.Cert, p.cfg.TLS.Key)
		if err != nil {
			return nil, err
		}
		return tls.Listen("tcp", p.cfg.Listen, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	}
	return net.Listen("tcp", p.cfg.Listen)
}

// Serve は l で接続を受け付ける。Close するまで戻らない。
func (p *Provider) Serve(l net.Listener) error { return p.server.Serve(l) }

// ListenAndServe は Listen して Serve する。
func (p *Provider) ListenAndServe() error {
	l, err := p.Listen()
	if err != nil {
		return err
	}
	p.logger.Printf("listening on %s", l.Addr())
	return p.Serve(l)
}

// Close は待受と全接続を閉じ、処理中のコマンドとセッションの後始末が終わるまで待つ。
func (p *Provider) Close() error {
	p.stopOnce.Do(func() { close(p.stop) })
	err := p.server.Close()
	// server.Close が見落とす接続（受け付けた直後でまだ登録されていないもの）もここで閉じる。
	// 閉じたあとに来たセッションは addSession が断る。
	p.sessMu.Lock()
	p.closing = true
	for s := range p.sessions {
		s.conn.NetConn().Close()
	}
	p.sessMu.Unlock()
	p.sessWG.Wait()
	p.wg.Wait()
	for _, u := range p.users {
		u.closeCaches()
	}
	p.spam.Close()
	return err
}

// addSession はセッションを登録する。閉じ始めていれば false。
func (p *Provider) addSession(s *session) bool {
	p.sessMu.Lock()
	defer p.sessMu.Unlock()
	if p.closing {
		return false
	}
	p.sessions[s] = struct{}{}
	p.sessWG.Add(1)
	return true
}

// removeSession はセッションの後始末が終わったときに呼ぶ。
func (p *Provider) removeSession(s *session) {
	p.sessMu.Lock()
	defer p.sessMu.Unlock()
	if _, ok := p.sessions[s]; ok {
		delete(p.sessions, s)
		p.sessWG.Done()
	}
}

// fetcher は POP3 アカウント 1 つ分の定期取得。
type fetcher struct {
	f        *pop3.Fetcher
	interval time.Duration
	now      chan chan struct{} // 手動取得の依頼（終わったら閉じるチャネルを渡す）
}

// FetchNow は全 POP3 アカウントをすぐに取得し、終わるまで待つ（SIGUSR1 で呼ばれる）。
func (p *Provider) FetchNow() {
	var waits []chan struct{}
	for _, f := range p.fetchers {
		done := make(chan struct{})
		select {
		case f.now <- done:
			waits = append(waits, done)
		case <-p.stop:
			return
		}
	}
	for _, d := range waits {
		select {
		case <-d:
		case <-p.stop:
			return
		}
	}
}

// fetchLoop は起動直後と interval ごと、FetchNow のたびに取得する。
func (p *Provider) fetchLoop(f *fetcher) {
	defer p.wg.Done()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-p.stop; cancel() }()
	acct := f.f.Account()
	name := acct.Label()
	run := func() {
		res, err := f.f.Fetch(ctx)
		if err != nil && ctx.Err() == nil {
			p.logger.Printf("pop3 %s: %v", name, err)
		}
		if res.Delivered > 0 || res.Deleted > 0 || res.Recovered > 0 {
			p.logger.Printf("pop3 %s: delivered %d, recovered %d, deleted %d", name, res.Delivered, res.Recovered, res.Deleted)
		}
	}
	run()
	t := time.NewTicker(f.interval)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			run()
		case done := <-f.now:
			run()
			close(done)
		}
	}
}

// syncLoop は SELECT されているメールボックスを定期的に Sync し、外部配送を知らせる。
func (p *Provider) syncLoop() {
	defer p.wg.Done()
	t := time.NewTicker(p.cfg.SyncInterval.Duration)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
			for _, u := range p.users {
				u.syncOpen()
			}
		}
	}
}
