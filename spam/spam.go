// Package spam は手元で学習する迷惑メールのフィルタ（Robinson と Fisher のベイジアンフィルタ、SQLite）。
//
// 学ぶのは利用者が答えを出したメールだけ（一覧の窓の J と mail-spam-train）。自動の判定の結果は学ばない
// （間違いを自分で強めてしまう）。判定は届いたときに 1 回だけ、振り分けの規則が行き先を決めなかった
// メールに行う：POP3 のアカウントは IMAP Provider、外部 IMAP のアカウントは gemail（autosort）。
//
// メールの中身は外に送らない。設定（spam.toml）が無ければ何もしない。ge には依存しない。
package spam

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/rawtext"
)

// ErrOff は、設定が無いか mode = "off" でフィルタを使っていないこと。
var ErrOff = errors.New("spam: the filter is off")

// Options は New の指定。
type Options struct {
	ConfigPath string // spam.toml。"" か "off" なら使わない
	DB         string // 学習データの既定の場所（spam.toml の db が優先）
	Contacts   string // アドレス帳の既定の場所（spam.toml の contacts が優先）
	Logf       func(format string, args ...any)
}

// Filter はフィルタ。設定とデータベースは使うときに読む・開く。どのゴルーチンからでも呼べる。
// nil の Filter は使っていないのと同じ。
type Filter struct {
	opt Options

	mu     sync.Mutex
	cfg    Config
	cfgErr error
	on     bool
	seen   bool
	mtime  time.Time
	size   int64
	db     *store

	book     map[string]bool
	bookPath string
	bookAt   time.Time
}

// New は Filter を作る。
func New(o Options) *Filter {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return &Filter{opt: o}
}

// Class は判定の結果。
type Class int

const (
	Untrained Class = iota // 学習が足りない（点数はログ用）
	Trusted                // アドレス帳の相手なので判定しない
	Ham
	Unsure
	Spam
)

func (c Class) String() string {
	return [...]string{"untrained", "trusted", "ham", "unsure", "spam"}[c]
}

// Verdict は 1 通の判定。
type Verdict struct {
	Class Class
	Score float64
	// Move は迷惑メールのメールボックスに移すか（mode = "move" で迷惑と判定したとき）。
	Move bool
}

// Keyword はメールに付ける印（無ければ空）。
func (v Verdict) Keyword() mailcore.Flag {
	switch v.Class {
	case Spam:
		return mailcore.KeywordAutoJunk
	case Unsure:
		return mailcore.KeywordMaybeJunk
	}
	return ""
}

// String はログ用の「spam filter 0.9981 spam」。
func (v Verdict) String() string {
	if v.Class == Trusted {
		return "spam filter: trusted sender"
	}
	return fmt.Sprintf("spam filter %.4f %s", v.Score, v.Class)
}

// Path は設定ファイルの場所（表示用）。
func (f *Filter) Path() string {
	if f == nil {
		return ""
	}
	return f.opt.ConfigPath
}

// Config は今の設定と、使っているかを返す。ファイルが変わっていれば読み直す。壊れていれば前の設定の
// まま使い、その理由も返す。
func (f *Filter) Config() (Config, bool, error) {
	if f == nil || f.opt.ConfigPath == "" || f.opt.ConfigPath == "off" {
		return Config{}, false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configLocked()
}

func (f *Filter) configLocked() (Config, bool, error) {
	fi, err := os.Stat(f.opt.ConfigPath)
	if err != nil {
		f.on, f.cfgErr, f.seen = false, nil, false // 無い（消した）：使わない
		return Config{}, false, nil
	}
	if f.seen && fi.ModTime().Equal(f.mtime) && fi.Size() == f.size {
		return f.cfg, f.on, f.cfgErr
	}
	f.seen, f.mtime, f.size = true, fi.ModTime(), fi.Size()
	c, err := LoadConfig(f.opt.ConfigPath)
	if err != nil {
		f.cfgErr = err
		f.opt.Logf("spam: %v", err)
		return f.cfg, f.on, err
	}
	if c.DB == "" {
		c.DB = f.opt.DB
	}
	if c.Contacts == "" {
		c.Contacts = f.opt.Contacts
	}
	f.cfg, f.cfgErr, f.on = c, nil, c.Mode != ModeOff
	f.opt.Logf("spam: mode %s (%s)", c.Mode, f.opt.ConfigPath)
	return f.cfg, f.on, nil
}

// Enabled は使っているなら true。
func (f *Filter) Enabled() bool {
	_, on, _ := f.Config()
	return on
}

// open は設定を読み、データベースを開く（開いてあればそれを使う）。
func (f *Filter) open(ctx context.Context) (Config, *store, error) {
	if f == nil || f.opt.ConfigPath == "" || f.opt.ConfigPath == "off" {
		return Config{}, nil, ErrOff
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c, on, err := f.configLocked()
	if !on {
		if err != nil {
			return c, nil, err
		}
		return c, nil, ErrOff
	}
	if c.DB == "" {
		return c, nil, errors.New("spam: no place for the learned data; set db in spam.toml")
	}
	if f.db != nil {
		if f.db.path == c.DB && exists(c.DB) {
			return c, f.db, nil
		}
		f.db.close() // 場所を変えた、または学習し直すために消した
		f.db = nil
	}
	db, err := openStore(ctx, c.DB)
	if err != nil {
		return c, nil, err
	}
	f.db = db
	return c, db, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// SetContacts はアドレス帳の既定の場所を変える（accounts.toml を読み直したとき）。
func (f *Filter) SetContacts(path string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.opt.Contacts != path {
		f.opt.Contacts = path
		f.seen = false // 次に使うときに設定を読み直す
	}
}

// Close はデータベースを閉じる。
func (f *Filter) Close() error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.db == nil {
		return nil
	}
	err := f.db.close()
	f.db = nil
	return err
}

// Report は判定と、その理由。
type Report struct {
	Verdict
	Clues       []Clue // 点数に使った語（効いた順）
	Tokens      int    // メールから取った語の数
	Spam, Ham   int    // 学んだメールの数
	MinMessages int
}

// Explain は原文 raw を判定し、理由も返す。学習が足りないときと信頼する相手でも点数を出す。
func (f *Filter) Explain(ctx context.Context, raw io.Reader) (Report, error) {
	c, db, err := f.open(ctx)
	if err != nil {
		return Report{}, err
	}
	b, err := rawtext.Read(raw)
	if err != nil {
		return Report{}, err
	}
	m := parse(b, c.AuthServer)
	total, err := db.totals(ctx)
	if err != nil {
		return Report{}, err
	}
	counts, err := db.counts(ctx, m.tokens)
	if err != nil {
		return Report{}, err
	}
	r := Report{Tokens: len(m.tokens), Spam: total.spam, Ham: total.ham, MinMessages: c.MinMessages}
	r.Score, r.Clues = score(m.tokens, counts, total)
	switch {
	case c.TrustContacts && !m.authFail && f.known(c.Contacts, m.from):
		r.Class = Trusted
	case total.spam < c.MinMessages || total.ham < c.MinMessages:
		r.Class = Untrained
	case r.Score >= c.SpamCutoff:
		r.Class = Spam
		r.Move = c.Mode == ModeMove
	case r.Score <= c.HamCutoff:
		r.Class = Ham
	default:
		r.Class = Unsure
	}
	return r, nil
}

// Judge は届いたメールの原文 raw を判定する。
func (f *Filter) Judge(ctx context.Context, raw io.Reader) (Verdict, error) {
	r, err := f.Explain(ctx, raw)
	return r.Verdict, err
}

// Learn は原文 raw を迷惑（isSpam）か正常として学ぶ。もう同じに学んであれば false。逆に学んであれば
// それを取り消して学び直す。
func (f *Filter) Learn(ctx context.Context, raw io.Reader, isSpam bool) (bool, error) {
	ok, _, err := f.teach(ctx, raw, isSpam)
	return ok, err
}

func (f *Filter) teach(ctx context.Context, raw io.Reader, isSpam bool) (bool, Lesson, error) {
	c, db, err := f.open(ctx)
	if err != nil {
		return false, Lesson{}, err
	}
	b, err := rawtext.Read(raw)
	if err != nil {
		return false, Lesson{}, err
	}
	m := parse(b, c.AuthServer)
	ok, prev, err := db.learn(ctx, m, isSpam)
	l := Lesson{msg: m.id, prev: prev}
	if isSpam {
		l.class = 1
	}
	return ok, l, err
}

// Lesson は TeachMessage で学んだこと。UnlearnMessage で取り消せる。
type Lesson struct {
	ID mailcore.MessageID // 学んだときの ID

	msg         [32]byte
	class, prev int
}

// TeachMessage は LearnMessage と同じで、新しく学んだ（true）なら取り消すためのものも返す。
func (f *Filter) TeachMessage(ctx context.Context, c mailcore.Core, id mailcore.MessageID, isSpam bool) (bool, Lesson, error) {
	r, err := c.OpenRawPrefix(ctx, id, rawtext.RawLimit)
	if err != nil {
		return false, Lesson{}, err
	}
	defer r.Close()
	ok, l, err := f.teach(ctx, r, isSpam)
	l.ID = id
	return ok, l, err
}

// UnlearnMessage は l で学んだことを取り消し、その前の状態（学んでいない・逆に学んでいた）に戻す。
// id はそのメールの今の ID。その後に学び直していれば何もせず false。
func (f *Filter) UnlearnMessage(ctx context.Context, c mailcore.Core, id mailcore.MessageID, l Lesson) (bool, error) {
	conf, db, err := f.open(ctx)
	if err != nil {
		return false, err
	}
	r, err := c.OpenRawPrefix(ctx, id, rawtext.RawLimit)
	if err != nil {
		return false, err
	}
	defer r.Close()
	b, err := rawtext.Read(r)
	if err != nil {
		return false, err
	}
	m := parse(b, conf.AuthServer)
	if m.id != l.msg {
		return false, errors.New("spam: the message is not the one that was learned")
	}
	return db.unlearn(ctx, m, l.class, l.prev)
}

// LearnMessage は Core のメール id を学ぶ（原文は先頭だけ読む）。
func (f *Filter) LearnMessage(ctx context.Context, c mailcore.Core, id mailcore.MessageID, isSpam bool) (bool, error) {
	ok, _, err := f.TeachMessage(ctx, c, id, isSpam)
	return ok, err
}

// ExplainMessage は Core のメール id を判定し、理由も返す。
func (f *Filter) ExplainMessage(ctx context.Context, c mailcore.Core, id mailcore.MessageID) (Report, error) {
	r, err := c.OpenRawPrefix(ctx, id, rawtext.RawLimit)
	if err != nil {
		return Report{}, err
	}
	defer r.Close()
	return f.Explain(ctx, r)
}

// Learned は学んだメールの数。
func (f *Filter) Learned(ctx context.Context) (spam, ham int, err error) {
	_, db, err := f.open(ctx)
	if err != nil {
		return 0, 0, err
	}
	t, err := db.totals(ctx)
	return t.spam, t.ham, err
}

// known は addr がアドレス帳にあるか。続けて判定するときのために、読んだものを少しの間使い回す。
func (f *Filter) known(path, addr string) bool {
	if path == "" || addr == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.book == nil || f.bookPath != path || time.Since(f.bookAt) > 5*time.Second {
		b, err := addressbook.Open(path)
		if err != nil {
			f.opt.Logf("spam: address book: %v", err)
		}
		f.book, f.bookPath, f.bookAt = map[string]bool{}, path, time.Now()
		if b != nil {
			for _, c := range b.All() {
				for _, e := range c.Emails {
					f.book[strings.ToLower(e.Address)] = true
				}
			}
		}
	}
	return f.book[addr]
}
