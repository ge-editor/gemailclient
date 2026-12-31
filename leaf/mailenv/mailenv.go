// Package mailenv はメール Leaf が使う mailcore の実体（Core・Composer・DraftStore・Sender）を持つ。
//
// Leaf は接続方式を知らず、ここから受け取った interface だけを使う。実体は最初に
// 必要になったとき Loader で作る（ge の起動を遅らせないため）。Wait は作り終わるまで
// ブロックするので、Leaf は自分のゴルーチンから呼ぶ。
package mailenv

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/spam"
	"github.com/ge-editor/gemailclient/undo"
)

// Env は Leaf が使うもの一式。
type Env struct {
	Core     mailcore.Core
	Composer mailcore.Composer
	Drafts   mailcore.DraftStore
	// Senders はアカウントごとの送信（SMTP が設定されたものだけ）。
	Senders map[mailcore.AccountID]mailcore.Sender
	// Close は終了時に呼ぶ（nil でもよい）。
	Close func() error
	// ContactsPath はアドレス帳の置き場所（空なら addressbook.DefaultPath）。
	ContactsPath string
	// AskAddContacts は送信のときにアドレス帳に無い宛先の登録を聞くなら true（[addressbook] ask_on_send）。
	AskAddContacts bool
	// Compose は新しいメール・返信・転送に自動で入れるもの（アカウントごと。無ければ何も入れない）。
	Compose map[mailcore.AccountID]mailcore.ComposeDefaults
	// Signatures は選んで入れられる署名（設定の順）。
	Signatures []mailcore.Signature
	// Templates は選んで本文に入れられる定型文（設定の順）。
	Templates []mailcore.Template
	// Warnings は設定への注意（見本のままのアドレスなど）。アカウントごと。
	Warnings map[mailcore.AccountID][]string
	// HiddenAccounts はメールボックスの窓に出さないアカウント（表示だけ。ほかの窓・機能は見ない）。
	HiddenAccounts map[mailcore.AccountID]bool
	// SharedMailboxes は、隠したアカウントから、同じメールボックスを見る窓に出すアカウントへの対応。
	SharedMailboxes map[mailcore.AccountID]mailcore.AccountID
	// Rules は振り分けの規則（無ければ nil。ファイルが壊れていれば前の規則とその理由）。nil でもよい。
	Rules func() (*rules.Rules, error)
	// RulesPath は規則のファイルの場所（表示用）。
	RulesPath string
	// SameStore は、同じメールの置き場所（同じサーバーの同じ利用者）を使うアカウント（自分も含む）。
	// 無いアカウントは自分だけ。
	SameStore map[mailcore.AccountID][]string
	// Spam は手元の迷惑メールのフィルタ（nil なら使わない）。
	Spam *spam.Filter
}

// Moves は利用者の操作で動かしたメールの記録（元に戻すため）。どの窓の操作もここに書き、Env を
// 作り直しても残る（Shutdown で忘れる）。
var Moves = undo.New()

// Contacts はアドレス帳を読む（呼ぶたびに読み直す。ge で .vcf を書き換えてもすぐ反映される）。
// Env が無ければ（まだメールの画面を開いていない）既定の置き場所。読めないファイルがあっても
// 読めた分のアドレス帳と、そのエラーを返す。
func Contacts() (*addressbook.Book, error) {
	path := ""
	if e := Current(); e != nil {
		path = e.ContactsPath
	}
	if path == "" {
		def := addressbook.DefaultPath
		if DefaultContacts != nil {
			def = DefaultContacts
		}
		p, err := def()
		if err != nil {
			return nil, err
		}
		path = p
	}
	return addressbook.Open(path)
}

// DefaultContacts はアドレス帳の既定の置き場所（gemail.Register がメールの名前のものにする）。
var DefaultContacts func() (string, error)

var contactsGen atomic.Uint64

// ContactsChanged はアドレス帳を書き換えたことを知らせる（アドレス帳の窓が描くときに読み直す）。
func ContactsChanged() { contactsGen.Add(1) }

// ContactsGen はアドレス帳を書き換えた回数。
func ContactsGen() uint64 { return contactsGen.Load() }

// StateDir は状態ディレクトリを返す（本文の窓・作成の窓のファイルを置く）。gemail.Register が
// 設定する。テストでは一時ディレクトリにする。
var StateDir func() (string, error)

// Dir は状態ディレクトリの下の sub を作って（0700）返す。
func Dir(sub string) (string, error) {
	if StateDir == nil {
		return "", errors.New("gemail: the state directory is not configured")
	}
	base, err := StateDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(base, sub)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

// Loader は Env を作る関数。
type Loader func(ctx context.Context) (*Env, error)

var (
	mu      sync.Mutex
	loader  Loader
	cur     *Env
	loadErr error
	loading chan struct{} // 作っている間だけ非 nil
)

// SetLoader は Env の作り方を決める（ge への登録時に 1 回）。
func SetLoader(l Loader) {
	mu.Lock()
	defer mu.Unlock()
	loader = l
	cur, loadErr = nil, nil
}

// Set は Env を直接与える（テスト・組み込み用）。
func Set(e *Env) {
	mu.Lock()
	defer mu.Unlock()
	cur, loadErr = e, nil
}

// Current は作り終わった Env を返す（まだなら nil）。ブロックしない。
func Current() *Env {
	mu.Lock()
	defer mu.Unlock()
	return cur
}

// Wait は Env を返す。まだ無ければ Loader で作る（作っている途中なら終わるのを待つ）。
// 作るのに失敗したら、次の Wait でもう一度試す。
func Wait(ctx context.Context) (*Env, error) {
	for {
		mu.Lock()
		if cur != nil {
			e := cur
			mu.Unlock()
			return e, nil
		}
		if ch := loading; ch != nil {
			mu.Unlock()
			select {
			case <-ch:
				mu.Lock()
				e, err := cur, loadErr
				mu.Unlock()
				if e == nil && err == nil {
					continue // Set などで消えた
				}
				return e, err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		l := loader
		if l == nil {
			mu.Unlock()
			return nil, errors.New("gemail: mail accounts are not configured")
		}
		ch := make(chan struct{})
		loading, loadErr = ch, nil
		mu.Unlock()

		// 作るのは呼んだ Leaf が閉じられても続ける（他の Leaf も待っている）
		e, err := l(context.WithoutCancel(ctx))
		mu.Lock()
		cur, loadErr, loading = e, err, nil
		if err != nil {
			cur = nil
		}
		mu.Unlock()
		close(ch)
		if err != nil {
			return nil, err // 次の Wait で再試行する
		}
		return e, nil
	}
}

// Reload は Env を作り直す（設定の読み直し）。build は今の Env から新しい Env を作り、Core を
// 作り直したかを返す。build の間、Current は nil を返し、Wait は終わるまで待つ（作り直している
// 途中の Env を使わせない）。build が失敗したら今の Env をそのまま使い続け、そのエラーを返す。
// Env がまだ無ければ何もしない（次の Wait で設定を読む）。終わったら Listen の関数に知らせる。
func Reload(build func(old *Env) (*Env, bool, error)) error {
	mu.Lock()
	if loading != nil {
		mu.Unlock()
		return errors.New("gemail: the mail environment is being loaded; try again later")
	}
	old := cur
	if old == nil {
		mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	loading, cur = ch, nil
	mu.Unlock()

	e, coreChanged, err := build(old)
	mu.Lock()
	if err != nil || e == nil {
		cur = old
	} else {
		cur = e
	}
	loadErr, loading = nil, nil
	mu.Unlock()
	close(ch)
	if err == nil && e != nil {
		notify(EnvEvent{Reloaded: true, CoreChanged: coreChanged})
	}
	return err
}

// EnvEvent は Env についての知らせ。
type EnvEvent struct {
	Reloaded    bool // Env を作り直した
	CoreChanged bool // Core も作り直した（購読し直し、一覧を読み直す）
	Notice      bool // Notice が変わった
	// Message はエコー行に出す文（設定の読み直しの結果など。空なら出さない）。
	Message string
}

var (
	lmu       sync.Mutex
	listeners = map[int]func(EnvEvent){}
	nextL     int
	notices   = map[string]string{}
)

// Listen は Env の知らせを受ける関数を登録する（fn はどのゴルーチンからも呼ばれるので、
// すぐ返すこと）。返す関数で外す。
func Listen(fn func(EnvEvent)) (cancel func()) {
	lmu.Lock()
	defer lmu.Unlock()
	n := nextL
	nextL++
	listeners[n] = fn
	return func() {
		lmu.Lock()
		defer lmu.Unlock()
		delete(listeners, n)
	}
}

func notify(ev EnvEvent) {
	lmu.Lock()
	fns := make([]func(EnvEvent), 0, len(listeners))
	for _, f := range listeners {
		fns = append(fns, f)
	}
	lmu.Unlock()
	for _, f := range fns {
		f(ev)
	}
}

// Announce はエコー行に出す文を知らせる（メールボックスの窓が出す）。どのゴルーチンからでも呼べる。
func Announce(msg string) { notify(EnvEvent{Message: msg}) }

// SetNotice は設定の更新の案内（「設定が変わりました…」。空で消す）を決め、変わったら知らせる。
func SetNotice(s string) { SetNoticeFor(NoticeConfig, s) }

// 案内の種類。
const (
	NoticeConfig = "config" // 設定の更新
	NoticePerms  = "perms"  // 権限が緩いファイル
)

// SetNoticeFor は key の案内を決め（空で消す）、変わったら知らせる。
func SetNoticeFor(key, s string) {
	lmu.Lock()
	changed := notices[key] != s
	if s == "" {
		delete(notices, key)
	} else {
		notices[key] = s
	}
	lmu.Unlock()
	if changed {
		notify(EnvEvent{Notice: true})
	}
}

// Notice は設定の更新の案内（無ければ空）。
func Notice() string { return NoticeOf(NoticeConfig) }

// NoticeOf は key の案内（無ければ空）。
func NoticeOf(key string) string {
	lmu.Lock()
	defer lmu.Unlock()
	return notices[key]
}

// Shutdown は Env を閉じる（ge の終了時）。
func Shutdown() error {
	mu.Lock()
	e := cur
	cur = nil
	mu.Unlock()
	Moves.Clear()
	if e != nil && e.Close != nil {
		return e.Close()
	}
	return nil
}

// AccountName はアカウントの表示名（無ければ ID）。画面に出すときに使う（照合は ID で行う）。
func AccountName(ctx context.Context, c mailcore.Core, id mailcore.AccountID) string {
	accts, _ := c.Accounts(ctx)
	for _, a := range accts {
		if a.ID == id && a.DisplayName != "" {
			return a.DisplayName
		}
	}
	return string(id)
}
