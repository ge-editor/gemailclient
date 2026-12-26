package mailcore

import "errors"

// ErrorKind はエラーの分類。Leaf は Kind を見て表示や再試行を決める。
type ErrorKind int

const (
	KindInternal    ErrorKind = iota // 想定外
	KindNotFound                     // ID のもの（メール・メールボックス・アカウント）が無い
	KindStale                        // ID が古い（UIDVALIDITY が変わった）。一覧を取り直す
	KindExists                       // 作成・改名先が既にある
	KindAuth                         // 認証失敗。利用者の対応が必要
	KindUnavailable                  // 接続できない・切れた。後で再試行できる
	KindReadOnly                     // 読み取り専用で変更できない
	KindUnsupported                  // サーバー・Backend が対応していない操作
	KindNoSpace                      // ディスク・クォータ不足
	KindConflict                     // 他の端末・プロセスの変更と衝突した。取り直して再試行
	KindInvalid                      // 引数が不正（名前に使えない文字など）
	KindCanceled                     // ctx が取り消された
)

// Error は Core と Backend が返すエラー。errors.As で取り出す。
type Error struct {
	Kind    ErrorKind
	Op      string    // "List"、"Move" など
	Account AccountID // 分かれば
	Mailbox MailboxID // 分かれば
	// Partial は複数 ID の操作で一部だけ成功したときに入る。
	Partial *PartialResult
	Err     error // 元のエラー（IMAP の応答、OS のエラーなど）
}

// PartialResult は一部成功の内訳。
type PartialResult struct {
	Succeeded []MessageID
	Failed    []MessageID
}

func (e *Error) Error() string {
	s := "mailcore: " + e.Op
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Is は errors.Is(err, ErrStaleID) のような Kind 単位の比較を可能にする。
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Op == "" && t.Err == nil && t.Kind == e.Kind
}

// Kind 単位で比べるための値。errors.Is(err, mailcore.ErrStaleID) のように使う。
var (
	ErrNotFound    error = &Error{Kind: KindNotFound}
	ErrStaleID     error = &Error{Kind: KindStale}
	ErrExists      error = &Error{Kind: KindExists}
	ErrAuth        error = &Error{Kind: KindAuth}
	ErrUnavailable error = &Error{Kind: KindUnavailable}
	ErrReadOnly    error = &Error{Kind: KindReadOnly}
	ErrUnsupported error = &Error{Kind: KindUnsupported}
	ErrNoSpace     error = &Error{Kind: KindNoSpace}
	ErrConflict    error = &Error{Kind: KindConflict}
	ErrInvalid     error = &Error{Kind: KindInvalid}
	ErrCanceled    error = &Error{Kind: KindCanceled}
)

// ErrNoAccount は、ID のアカウントが今の設定に無い（accounts.toml で id を変えた・消した）ときに、
// KindNotFound の Error の元のエラーとして入る。errors.Is で調べる。待っても再試行しても直らない。
var ErrNoAccount = errors.New("no such account")

// KindOf は err の Kind を返す（*Error でなければ KindInternal）。
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindInternal
}
