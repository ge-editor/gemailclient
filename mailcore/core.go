package mailcore

import (
	"context"
	"io"
)

// Core は Leaf が使う唯一の API（仕様書 5 章）。方式 A / B を区別しない。
//
// 共通の約束:
//   - すべてのメソッドは ctx の取り消しに従う。取り消されたら KindCanceled のエラーを返す。
//   - ID が古い（UIDVALIDITY が変わった）ときは KindStale、存在しないときは KindNotFound。
//   - 複数の MessageID を受け取るメソッドは、異なるメールボックスの ID が混ざっていてもよい
//     （Core がメールボックスごとに分けて Backend を呼ぶ）。一部だけ失敗したときは
//     *Error の Partial に、成功した ID と失敗した ID を入れて返す。
//   - 変更が成功すると、呼んだ Leaf も含めて購読者全員にイベントが届く。Leaf は
//     自分の操作の結果もイベントで反映すればよい（戻り値で画面を直接書き換えなくてよい）。
type Core interface {
	// ---- アカウント ----

	Accounts(ctx context.Context) ([]Account, error)
	// Connect はアカウントに接続する（既に接続していれば何もしない）。
	// 通常は Core が必要に応じて自動で接続する。再試行のボタン用。
	Connect(ctx context.Context, account AccountID) error

	// ---- メールボックス（maildirleaf） ----

	Mailboxes(ctx context.Context, account AccountID, opt MailboxListOptions) ([]Mailbox, error)
	Mailbox(ctx context.Context, id MailboxID) (Mailbox, error)
	Status(ctx context.Context, id MailboxID) (MailboxStatus, error)
	// CreateMailbox は parent の下に name を作る。parent が空なら最上位。
	CreateMailbox(ctx context.Context, account AccountID, parent MailboxID, name string) (MailboxID, error)
	DeleteMailbox(ctx context.Context, id MailboxID) error
	// RenameMailbox は名前を変える（同じ親の下）。ID は変わらない（子の ID も変わらない）。
	RenameMailbox(ctx context.Context, id MailboxID, newName string) error
	// MoveMailbox は子ごと、同じアカウントの parent の下（空なら最上位）へ移す。名前と ID は変わらない
	// （子とメールの ID も変わらない）。自分や自分の下へは KindInvalid、移動先に同じ名前があれば KindExists。
	MoveMailbox(ctx context.Context, id, parent MailboxID) error
	SetSubscribed(ctx context.Context, id MailboxID, subscribed bool) error
	// SpecialMailbox は役割からメールボックスを探す（ゴミ箱・送信済みなど）。無ければ KindNotFound。
	SpecialMailbox(ctx context.Context, account AccountID, use SpecialUse) (MailboxID, error)

	// ---- 一覧（maillistleaf） ----

	// List はメールボックスのメール一覧の 1 ページを返す。ソートとページングは Core が行う
	// （Backend が SORT に対応していれば使う）。
	List(ctx context.Context, mailbox MailboxID, q ListQuery) (MessagePage, error)
	// Summaries は ID を指定して一覧行を取り直す（イベントで変わった行だけ更新するとき）。
	// 古い・存在しない ID は結果から除かれる。
	Summaries(ctx context.Context, ids []MessageID) ([]Summary, error)

	// ---- 本文（mailpreviewleaf） ----

	// Message はヘッダと MIME 構造を返す（本文は含まない）。
	Message(ctx context.Context, id MessageID) (Message, error)
	// Text は text/* パートを UTF-8 に変換して返す。part が空なら Message.TextPart。
	Text(ctx context.Context, id MessageID, part PartID) (TextBody, error)
	// OpenPart はパートの中身を転送符号化（base64 等）を外して返す。添付の保存・表示用。
	OpenPart(ctx context.Context, id MessageID, part PartID) (io.ReadCloser, error)
	// OpenRaw はメール全体の原文（RFC 5322、受信時のまま）を返す。
	OpenRaw(ctx context.Context, id MessageID) (io.ReadCloser, error)
	// TextPrefix は Text の先頭だけ（およそ max バイトまで）。サーバーからも先頭だけ読む（Backend が
	// PartialFetcher なら）。切ったら TextBody.Truncated と、残りのおよその大きさ Remaining。
	TextPrefix(ctx context.Context, id MessageID, part PartID, max int64) (TextBody, error)
	// OpenRawPrefix は原文の先頭 max バイトまで（サーバーからも先頭だけ読む）。
	OpenRawPrefix(ctx context.Context, id MessageID, max int64) (io.ReadCloser, error)

	// ---- 状態変更 ----

	// SetFlags はフラグとキーワードを変える。既読化は FlagChange{Add: []Flag{FlagSeen}}。
	SetFlags(ctx context.Context, ids []MessageID, ch FlagChange) error

	// Move は移動先での新しい ID を、ids と同じ順で返す（分からないものは空文字列）。
	Move(ctx context.Context, ids []MessageID, to MailboxID) ([]MessageID, error)
	Copy(ctx context.Context, ids []MessageID, to MailboxID) ([]MessageID, error)
	// Delete はアカウントの DeletePolicy に従って削除する。既定は DeleteToTrash（ゴミ箱へ移動）。
	// どこへ行ったかを ids と同じ順で返す。
	Delete(ctx context.Context, ids []MessageID) ([]Placement, error)
	// Expunge は \Deleted の付いたメールを消す。ids が空ならメールボックス全体、
	// 指定があればそのメールだけ（UID EXPUNGE 相当）。
	Expunge(ctx context.Context, mailbox MailboxID, ids []MessageID) error

	// Append はメールボックスにメールを追加する。追加したメールの ID を返す
	// （Backend が UID を返せないときは空文字列）。
	Append(ctx context.Context, mailbox MailboxID, raw io.Reader, opt AppendOptions) (MessageID, error)

	// ---- 検索 ----

	// Search は検索を実行し、結果を Core に保持して SearchID を返す。
	// 1 つのメールボックス内の絞り込みだけなら List の Filter でもよい。
	Search(ctx context.Context, scope SearchScope, c Criteria) (SearchID, error)
	// SearchResults は検索結果の 1 ページを返す。q.Filter は使わない。
	SearchResults(ctx context.Context, id SearchID, q ListQuery) (MessagePage, error)
	// CloseSearch は検索結果を捨てる（Leaf を閉じるとき）。
	CloseSearch(id SearchID)

	// ---- 変更通知 ----

	// Subscribe は変更通知の購読を始める。返したチャネルは、cancel を呼ぶか
	// Core が閉じられると閉じられる。詳しくは events.go。
	Subscribe(f EventFilter) (events <-chan Event, cancel func())

	// Close はすべての接続を閉じる（ge の終了時）。
	Close() error
}
