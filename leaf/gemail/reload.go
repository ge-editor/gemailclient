package gemail

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/account"
	"github.com/ge-editor/gemailclient/autosort"
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/smtp"
	"github.com/ge-editor/gemailclient/spam"
)

// ChangedNotice は accounts.toml が読んだ後に変わったときの案内。
func ChangedNotice() string { return i18n.T("gemail.reload.changed") }

// WatchInterval は accounts.toml の更新を確かめる間隔。
var WatchInterval = 3 * time.Second

// stamp は設定ファイルの更新を見分ける印（時刻と大きさが変わったら中身のハッシュで比べる）。
type stamp struct {
	mod  time.Time
	size int64
	sum  [32]byte
	ok   bool
}

func stampOf(path string) stamp {
	fi, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return stamp{}
	}
	return stamp{mod: fi.ModTime(), size: fi.Size(), sum: sha256.Sum256(b), ok: true}
}

// session は DefaultLoader が作った一式（読み直しで中身を入れ替える）。
type session struct {
	path, dir string
	logger    *log.Logger
	lf        *os.File

	mu     sync.Mutex
	cfg    *account.Config
	stamp  stamp
	built  *account.Built
	closed bool
	// rules は振り分けの規則のファイル、sorter は外部 IMAP の新着の振り分け（Core と一緒に作り直す）。
	rules  *rules.Source
	sorter *autosort.Sorter
	// spam は迷惑メールのフィルタ（J の学習と、外部 IMAP の新着の判定）。
	spam *spam.Filter
	stop chan struct{}
}

// env は今の一式から Env を作る。
func (s *session) env() *mailenv.Env {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.built
	e := &mailenv.Env{Core: b.Core, Composer: b.Composer, Drafts: b.Composer,
		Senders:         map[mailcore.AccountID]mailcore.Sender{},
		Close:           s.close,
		ContactsPath:    s.cfg.AddressBook.Path,
		AskAddContacts:  s.cfg.AddressBook.AskOnSendEnabled(),
		Compose:         s.cfg.ComposeDefaults(),
		Signatures:      s.cfg.SignatureList(),
		Templates:       s.cfg.TemplateList(),
		Warnings:        s.cfg.Warnings(),
		HiddenAccounts:  s.cfg.HiddenAccounts(),
		SharedMailboxes: s.cfg.SharedMailboxes(),
		Rules:           s.rules.GetErr,
		RulesPath:       s.rules.Path,
		SameStore:       s.cfg.SameStore(),
		Spam:            s.spam}
	for id, snd := range b.Senders {
		e.Senders[id] = snd
	}
	return e
}

func (s *session) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.stop != nil {
		close(s.stop)
	}
	s.stopSorter()
	err := s.built.Close()
	s.spam.Close()
	s.lf.Close()
	return err
}

func (s *session) logWarnings() {
	s.mu.Lock()
	w := s.cfg.Warnings()
	order := s.cfg.Accounts
	s.mu.Unlock()
	for _, a := range order {
		for _, m := range w[mailcore.AccountID(a.ID)] {
			s.logger.Printf("%s: 注意: %s", a.ID, m)
		}
	}
}

// watch は設定ファイルの更新を見張り、読んだものと違えば案内を出す（自動では読み直さない：
// 書きかけの保存を読んだり、送信中に作り直したりしないため）。
func (s *session) watch() {
	s.mu.Lock()
	s.stop = make(chan struct{})
	stop := s.stop
	s.mu.Unlock()
	interval := WatchInterval
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		var last stamp
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			fi, err := os.Stat(s.path)
			if err != nil {
				continue
			}
			if last.ok && fi.ModTime().Equal(last.mod) && fi.Size() == last.size {
				continue
			}
			cur := stampOf(s.path)
			last = cur
			s.mu.Lock()
			loaded := s.stamp
			s.mu.Unlock()
			if !cur.ok {
				continue
			}
			if cur.sum != loaded.sum {
				mailenv.SetNotice(ChangedNotice())
			} else {
				mailenv.SetNotice("") // 元に戻した
			}
		}
	}()
}

var (
	smu      sync.Mutex
	sessions = map[*mailenv.Env]*session{}
)

func sessionOf(e *mailenv.Env) *session {
	smu.Lock()
	defer smu.Unlock()
	return sessions[e]
}

// reload は設定を読み直して、変わったところだけを作り直す。
//   - 何も変わっていない：何もしない。
//   - SMTP だけが変わったアカウント：そのアカウントの Sender だけを作り直す（送信中のものが
//     終わるのを待ってから）。
//   - それ以外（アカウントの増減、imap・address・name など）：Core を含めて全部作り直す
//     （Core はアカウントをまとめて持つので、全アカウントがつなぎ直す）。
//
// 設定に誤りがあれば今のまま使い続けて、そのエラーを返す。
func (s *session) reload(ctx context.Context) (msg string, coreChanged bool, err error) {
	cur := stampOf(s.path)
	cfg, err := account.LoadConfig(s.path)
	if err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", false, errors.New("gemail: closed")
	}
	ch := account.Compare(s.cfg, cfg)
	if err := account.Check(cfg); err != nil {
		return "", false, err
	}
	// name は画面に出す名前（消えたアカウントは前の設定から）
	prev := s.cfg
	name := func(id string) string {
		if cfg.Account(id) == nil {
			return prev.AccountName(id)
		}
		return cfg.AccountName(id)
	}
	old := s.built
	switch {
	case ch.None():
		msg = i18n.T("gemail.reload.nochange")
	case ch.Core:
		// 送信中のものを最後まで送らせてから、全部作り直す
		for _, snd := range old.Senders {
			snd.Drain(ctx)
		}
		s.stopSorter()
		old.Close()
		b, err := account.Build(cfg, account.BuildOptions{StateDir: s.dir, Logger: s.logger})
		if err != nil {
			// 前の設定で作り直す（Check を通ったので、ここに来るのはまれ）
			b2, err2 := account.Build(s.cfg, account.BuildOptions{StateDir: s.dir, Logger: s.logger})
			if err2 != nil {
				return "", false, fmt.Errorf("%w%s", err, i18n.T("gemail.reload.fatal", "error", err2.Error()))
			}
			s.built = b2
			s.startSorter()
			return "", true, err
		}
		s.built = b
		s.cfg = cfg
		s.startSorter()
		coreChanged = true
		var names []string
		for _, id := range ch.CoreAccounts {
			names = append(names, name(id))
		}
		msg = i18n.T("gemail.reload.core", "accounts", strings.Join(names, ", "))
	default:
		nb := &account.Built{Core: old.Core, Composer: old.Composer, Senders: map[mailcore.AccountID]*smtp.Sender{}}
		for id, snd := range old.Senders {
			nb.Senders[id] = snd
		}
		var done []string
		for _, id := range ch.SMTP {
			aid := mailcore.AccountID(id)
			if snd := nb.Senders[aid]; snd != nil {
				snd.Drain(ctx)
				snd.Close()
				delete(nb.Senders, aid)
			}
			a := cfg.Account(id)
			if a == nil || a.SMTP == nil {
				done = append(done, i18n.T("gemail.reload.nosend", "account", name(id)))
				continue
			}
			snd, err := account.NewSender(a, old.Core, s.dir, s.logger)
			if err != nil {
				// 前の設定の Sender に戻す
				if p := s.cfg.Account(id); p != nil && p.SMTP != nil {
					if back, err2 := account.NewSender(p, old.Core, s.dir, s.logger); err2 == nil {
						nb.Senders[aid] = back
					}
				}
				s.built = nb
				return "", false, err
			}
			nb.Senders[aid] = snd
			done = append(done, i18n.T("gemail.reload.smtpitem", "account", name(id), "server", a.SMTP.Server))
		}
		s.built = nb
		if len(done) > 0 {
			msg = i18n.T("gemail.reload.smtp", "accounts", strings.Join(done, ", "))
		} else {
			msg = i18n.T("gemail.reload.done")
		}
	}
	if ch.Other {
		ui.SetKeyHints(cfg.UI.ShowKeyHints())
		i18n.SetLang(i18n.Detect(cfg.UI.Language))
		ui.SpecialNames.Store(cfg.UI.ShowSpecialNames())
		ui.SetLimits(cfg.UI.Limits())
	}
	s.cfg = cfg
	s.spam.SetContacts(s.contactsPath())
	s.stamp = cur
	if w := cfg.Warnings(); len(w) > 0 {
		var n int
		for _, a := range cfg.Accounts {
			for _, m := range w[mailcore.AccountID(a.ID)] {
				s.logger.Printf("%s: 注意: %s", a.ID, m)
				n++
			}
		}
		msg += i18n.Tn("gemail.reload.warnings", n)
	}
	s.logger.Printf("reload: %s (core %v, smtp %v)", msg, ch.CoreAccounts, ch.SMTP) // ログには id も残す
	return msg, coreChanged, nil
}

// ReloadConfig は accounts.toml を読み直す（ESC x mail-reload-config）。終わるまでブロックする
// ので UI ゴルーチンからは呼ばない。結果の文を返す。
func ReloadConfig(ctx context.Context) (string, error) {
	var msg string
	var rerr error
	err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) {
		s := sessionOf(old)
		if s == nil {
			return nil, false, errors.New(i18n.T("gemail.reload.unsupported"))
		}
		// 失敗しても s.built は使えるもの（新しいもの、元のまま、前の設定で作り直したもの）なので、
		// いつも今の s.built から Env を作り直す（閉じた Sender を残さない）
		m, coreChanged, err := s.reload(ctx)
		msg, rerr = m, err
		ne := s.env()
		register(ne, s, old)
		return ne, coreChanged, nil
	})
	if err == nil {
		err = rerr
	}
	if err == nil {
		mailenv.SetNotice("")
	}
	return msg, err
}

func register(e *mailenv.Env, s *session, old *mailenv.Env) {
	smu.Lock()
	defer smu.Unlock()
	if old != nil {
		delete(sessions, old)
	}
	sessions[e] = s
}

func registerReloadCommand() {
	addGlobal(ui.Command{N: "mail-reload-config",
		D: "gemail.cmd.reload",
		Run: func([]string) error {
			if mailenv.Current() == nil {
				ui.Echo(i18n.T("gemail.reload.notyet"))
				return nil
			}
			ui.Echo(i18n.T("gemail.reload.running"))
			go func() {
				msg, err := ReloadConfig(context.Background())
				if err != nil {
					mailenv.Announce(ui.ErrorText(i18n.T("gemail.reload.op"), err))
					return
				}
				mailenv.Announce(msg)
			}()
			return nil
		}})
}
