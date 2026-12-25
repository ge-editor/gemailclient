// Package core は mailcore.Core の実装。
//
// アカウントごとの mailcore.Backend（backend/imapclient）を束ね、識別子の発行と解決、
// メールボックスの ID 対応表の永続化、MIME の解析と本文の文字コード変換、削除方針
// （既定はゴミ箱へ移動）、変更通知の配信を受け持つ。
//
// スレッド: どのメソッドもネットワークを待ってブロックする（ctx で取り消せる）。
// ge の UI ゴルーチンから直接呼んではならない。Leaf は自分のゴルーチンで呼び、結果を
// screen.Post などで UI ゴルーチンに戻す。Subscribe のイベントも Core のゴルーチンから届く。
package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

// AccountConfig は Core に渡すアカウント 1 つ。
type AccountConfig struct {
	ID          mailcore.AccountID
	DisplayName string
	Address     mailcore.Address
	Backend     mailcore.Backend
	// DeletePolicy は Delete の振る舞い（既定 DeleteToTrash）。
	DeletePolicy mailcore.DeletePolicy
	// Watch は見張るメールボックス（既定 INBOX）。先頭は IDLE、残りは STATUS のポーリング。
	Watch []mailcore.MailboxName
	// TrashName はゴミ箱が見つからないときに作る名前（既定 "Trash"）。
	TrashName mailcore.MailboxName
}

// Options は Core の設定。
type Options struct {
	Accounts []AccountConfig
	// StateDir は対応表などを置くディレクトリ（ge の状態ディレクトリの下）。
	// 空なら永続化しない（テスト用）。
	StateDir string
	Logger   *log.Logger
	// EventBuffer は購読チャネルの大きさ（既定 256）。
	EventBuffer int
	// PageSize は ListQuery.Limit が 0 のときの件数（既定 100）。
	PageSize int
	// MinBackoff・MaxBackoff は再接続の待ち時間（既定 1 秒〜5 分、失敗のたびに倍）。
	MinBackoff, MaxBackoff time.Duration
	// NoWatch なら更新通知の接続を張らない（テスト用）。
	NoWatch bool
}

// Core は mailcore.Core の実装。
type Core struct {
	opt      Options
	logger   *log.Logger
	accounts map[mailcore.AccountID]*account
	order    []mailcore.AccountID

	subMu  sync.Mutex
	subs   map[int]*subscriber
	nextS  int
	closed bool

	searchMu sync.Mutex
	searches map[mailcore.SearchID][]mailcore.MessageID

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ mailcore.Core = (*Core)(nil)

// New は Core を作り、NoWatch でなければ各アカウントの接続と見張りを始める。
func New(opt Options) (*Core, error) {
	if opt.Logger == nil {
		opt.Logger = log.New(os.Stderr, "mailcore: ", log.LstdFlags)
	}
	if opt.EventBuffer <= 0 {
		opt.EventBuffer = 256
	}
	if opt.PageSize <= 0 {
		opt.PageSize = 100
	}
	if opt.MinBackoff <= 0 {
		opt.MinBackoff = time.Second
	}
	if opt.MaxBackoff <= 0 {
		opt.MaxBackoff = 5 * time.Minute
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Core{opt: opt, logger: opt.Logger, accounts: map[mailcore.AccountID]*account{},
		subs: map[int]*subscriber{}, searches: map[mailcore.SearchID][]mailcore.MessageID{}, ctx: ctx, cancel: cancel}
	for _, ac := range opt.Accounts {
		if err := checkAccountID(ac.ID); err != nil {
			cancel()
			return nil, err
		}
		if _, dup := c.accounts[ac.ID]; dup {
			cancel()
			return nil, fmt.Errorf("core: duplicate account %q", ac.ID)
		}
		if ac.Backend == nil {
			cancel()
			return nil, fmt.Errorf("core: account %q has no backend", ac.ID)
		}
		if ac.TrashName == "" {
			ac.TrashName = "Trash"
		}
		a, err := newAccount(c, ac)
		if err != nil {
			cancel()
			return nil, err
		}
		c.accounts[ac.ID] = a
		c.order = append(c.order, ac.ID)
	}
	if !opt.NoWatch {
		for _, id := range c.order {
			a := c.accounts[id]
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				a.watchLoop(ctx)
			}()
		}
	}
	return c, nil
}

// checkAccountID は ID に使えない文字を拒む（":" と "#" は識別子の区切りに使う）。
func checkAccountID(id mailcore.AccountID) error {
	if id == "" || strings.ContainsAny(string(id), ":#/\\ \t\r\n") {
		return fmt.Errorf("core: invalid account id %q", id)
	}
	return nil
}

// Close はすべての接続を閉じ、購読チャネルを閉じる。
func (c *Core) Close() error {
	c.cancel()
	c.wg.Wait()
	for _, a := range c.accounts {
		a.b.Close()
	}
	c.subMu.Lock()
	defer c.subMu.Unlock()
	if !c.closed {
		c.closed = true
		for k, s := range c.subs {
			close(s.ch)
			delete(c.subs, k)
		}
	}
	return nil
}

func (c *Core) account(id mailcore.AccountID) (*account, error) {
	a := c.accounts[id]
	if a == nil {
		return nil, &mailcore.Error{Kind: mailcore.KindNotFound, Account: id, Err: fmt.Errorf("no account %q", id)}
	}
	return a, nil
}

// Accounts はアカウントを設定の順に返す。
func (c *Core) Accounts(context.Context) ([]mailcore.Account, error) {
	out := make([]mailcore.Account, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.accounts[id].info())
	}
	return out, nil
}

// Connect は接続する。認証の失敗などで止まっていた再接続もやり直させる。
func (c *Core) Connect(ctx context.Context, id mailcore.AccountID) error {
	a, err := c.account(id)
	if err != nil {
		return err
	}
	a.setState(mailcore.AccountConnecting, nil)
	err = a.b.Connect(ctx)
	a.noteErr(err)
	select {
	case a.retry <- struct{}{}:
	default:
	}
	if err != nil {
		return opErr("Connect", id, "", err)
	}
	return nil
}

// opErr はエラーに Op・Account・Mailbox を入れる（*mailcore.Error でなければ包む）。
func opErr(op string, acct mailcore.AccountID, mbox mailcore.MailboxID, err error) error {
	if err == nil {
		return nil
	}
	var me *mailcore.Error
	if errors.As(err, &me) {
		e := *me
		e.Op = op
		if e.Account == "" {
			e.Account = acct
		}
		if e.Mailbox == "" {
			e.Mailbox = mbox
		}
		return &e
	}
	kind := mailcore.KindInternal
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		kind = mailcore.KindCanceled
	}
	return &mailcore.Error{Kind: kind, Op: op, Account: acct, Mailbox: mbox, Err: err}
}
