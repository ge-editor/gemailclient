package account

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ge-editor/gemailclient/backend/imapclient"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
	"github.com/ge-editor/gemailclient/mailcore/core"
	"github.com/ge-editor/gemailclient/smtp"
)

// BuildOptions は組み立ての指定。
type BuildOptions struct {
	// StateDir は ge の状態ディレクトリ（メールボックスの対応表、送信ジョブを置く）。
	StateDir string
	Logger   *log.Logger
	// Tokens は OAuth2（xoauth2 / oauthbearer）のアカウントのトークン（アカウント ID ごと）。
	// トークンの取得・更新は呼び出し側が行う。
	Tokens map[string]imapclient.TokenSource
	// NoWatch なら更新通知の接続を張らない（テスト用）。
	NoWatch bool
}

// Built は組み立てた Core と、アカウントごとの Sender（SMTP が設定されたものだけ）、
// 返信・転送の下書き作りと下書きの保存（Composer は mailcore.Composer と
// mailcore.DraftStore の両方）。
type Built struct {
	Core     *core.Core
	Senders  map[mailcore.AccountID]*smtp.Sender
	Composer *compose.Composer
}

// Close は Sender と Core を閉じる。
func (b *Built) Close() error {
	for _, s := range b.Senders {
		s.Close()
	}
	return b.Core.Close()
}

// Build は設定から Backend・Core・Sender を作る。接続は Core が始める。
func Build(cfg *Config, opt BuildOptions) (*Built, error) {
	if opt.Logger == nil {
		opt.Logger = log.New(os.Stderr, "gemail: ", log.LstdFlags)
	}
	if opt.StateDir == "" {
		return nil, errors.New("account: StateDir is required")
	}
	var acs []core.AccountConfig
	for i := range cfg.Accounts {
		a := &cfg.Accounts[i]
		roots, err := a.IMAP.rootCAs()
		if err != nil {
			return nil, fmt.Errorf("account %s: imap ca_file: %w", a.ID, err)
		}
		ic := imapclient.Config{
			Server: a.IMAP.Server, Security: imapclient.Security(a.IMAP.Security),
			Username: a.IMAP.Username, Auth: strings.ToLower(a.IMAP.Auth),
			Password: a.IMAP.passwordFunc(a.ID, "imap"), RootCAs: roots,
			DisableCaps: a.IMAP.DisableCaps, Logger: opt.Logger,
		}
		if ic.Auth == imapclient.AuthXOAuth2 || ic.Auth == imapclient.AuthOAuthBearer {
			ic.Token = opt.Tokens[a.ID]
			if ic.Token == nil {
				return nil, fmt.Errorf("account %s: auth %s needs a token source", a.ID, ic.Auth)
			}
		}
		b, err := imapclient.New(ic)
		if err != nil {
			return nil, fmt.Errorf("account %s: %w", a.ID, err)
		}
		policy, _ := a.DeletePolicy()
		ac := core.AccountConfig{ID: mailcore.AccountID(a.ID), DisplayName: a.Name,
			Address: mailcore.Address{Name: a.FromName, Address: a.Address}, Backend: b,
			DeletePolicy: policy, TrashName: mailcore.MailboxName(a.Trash)}
		if ac.DisplayName == "" {
			ac.DisplayName = a.ID
		}
		for _, w := range a.Watch {
			ac.Watch = append(ac.Watch, mailcore.MailboxName(w))
		}
		acs = append(acs, ac)
	}
	c, err := core.New(core.Options{Accounts: acs, StateDir: filepath.Join(opt.StateDir, "accounts"), Logger: opt.Logger, NoWatch: opt.NoWatch})
	if err != nil {
		return nil, err
	}
	built := &Built{Core: c, Senders: map[mailcore.AccountID]*smtp.Sender{},
		Composer: compose.New(compose.Options{Core: c, TempDir: filepath.Join(opt.StateDir, "compose")})}
	for i := range cfg.Accounts {
		a := &cfg.Accounts[i]
		if a.SMTP == nil {
			continue
		}
		snd, err := NewSender(a, c, opt.StateDir, opt.Logger)
		if err != nil {
			built.Close()
			return nil, err
		}
		built.Senders[mailcore.AccountID(a.ID)] = snd
	}
	return built, nil
}

// NewSender は 1 つのアカウントの SMTP 送信を作る（a.SMTP が nil でないこと）。送信済みの保存と
// 下書きの削除は c で行う。設定を読み直して SMTP だけが変わったときにも使う。
func NewSender(a *Account, c mailcore.Core, stateDir string, logger *log.Logger) (*smtp.Sender, error) {
	roots, err := a.SMTP.rootCAs()
	if err != nil {
		return nil, fmt.Errorf("account %s: smtp ca_file: %w", a.ID, err)
	}
	sent := a.Sent
	if sent == "" {
		sent = "Sent"
	}
	name := a.Name
	if name == "" {
		name = a.ID
	}
	sc := smtp.Config{
		Account: mailcore.AccountID(a.ID), AccountName: name, Server: a.SMTP.Server, Security: smtp.Security(a.SMTP.Security),
		Username: a.SMTP.Username, Auth: strings.ToLower(a.SMTP.Auth), RootCAs: roots,
		StateDir:    filepath.Join(stateDir, "accounts", a.ID, "send"),
		Saver:       &SentSaver{Core: c, Name: sent},
		DeleteDraft: func(ctx context.Context, d mailcore.MessageID) error { return DeleteDraft(ctx, c, d) },
		Logger:      logger,
	}
	sc.Charset, _ = smtp.ParseCharset(a.SendCharset) // Normalize で確かめてある
	if a.SMTP.Username != "" {
		sc.Password = a.SMTP.passwordFunc(a.ID, "smtp")
	}
	s, err := smtp.NewSender(sc)
	if err != nil {
		return nil, fmt.Errorf("account %s: %w", a.ID, err)
	}
	return s, nil
}

// SentSaver は送信済みメールを Core（IMAP APPEND）で送信済みメールボックスに保存する。
// 送信済みメールボックスは SPECIAL-USE の \Sent か、よくある名前で探し、無ければ Name で作る。
type SentSaver struct {
	Core mailcore.Core
	Name string
}

func (s *SentSaver) SaveSent(ctx context.Context, account mailcore.AccountID, raw []byte, date time.Time) (mailcore.MessageID, error) {
	id, err := s.Core.SpecialMailbox(ctx, account, mailcore.UseSent)
	if mailcore.KindOf(err) == mailcore.KindNotFound {
		id, err = s.Core.CreateMailbox(ctx, account, "", s.Name)
	}
	if err != nil {
		return "", err
	}
	return s.Core.Append(ctx, id, strings.NewReader(string(raw)), mailcore.AppendOptions{Flags: []mailcore.Flag{mailcore.FlagSeen}, Date: date})
}

// DeleteDraft は送信した下書きを消す（ゴミ箱には入れず、\Deleted を付けてそのメールだけ EXPUNGE）。
func DeleteDraft(ctx context.Context, c mailcore.Core, id mailcore.MessageID) error {
	s, err := c.Summaries(ctx, []mailcore.MessageID{id})
	if err != nil {
		return err
	}
	if len(s) == 0 {
		return nil // もう無い
	}
	if err := c.SetFlags(ctx, []mailcore.MessageID{id}, mailcore.FlagChange{Add: []mailcore.Flag{mailcore.FlagDeleted}}); err != nil {
		return err
	}
	return c.Expunge(ctx, s[0].Mailbox, []mailcore.MessageID{id})
}
