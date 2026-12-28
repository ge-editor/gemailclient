package mailcore

// 変更通知。
//
// 配送の約束:
//   - Subscribe が返すチャネルに、Core のゴルーチンから送られる。Leaf はこれを
//     自分のゴルーチンで受け、UI ゴルーチンへ渡して（screen.Post など）画面を更新する。
//   - チャネルはバッファ付き。Leaf が受け取りに遅れてバッファがあふれたら、Core は
//     それまでの未配送イベントを捨てて EventResync を 1 つだけ送る。Leaf は表示中のものを
//     すべて取り直す。Core が Leaf の遅れで止まることはない。
//   - イベントは「何かが変わった」の知らせで、データそのものは含まない（ID と件数程度）。
//     Leaf は必要なら Core から取り直す（仕様書 7.3 の「受信側が mailcore から取得」と同じ考え）。

// EventKind はイベントの種類。
type EventKind int

const (
	// EventResync は取りこぼしがあった。表示中のものをすべて取り直す。
	EventResync EventKind = iota
	// EventAccountState はアカウントの接続状態が変わった（Account）。
	EventAccountState
	// EventMailboxesChanged はメールボックスの作成・削除・購読変更（Account）。
	EventMailboxesChanged
	// EventMailboxRenamed は改名・別の親の下への移動（Mailbox。ID は変わらないので、Leaf は表示名を取り直すだけ）。
	EventMailboxRenamed
	// EventMailboxStatus は件数が変わった（Mailbox、Status）。
	EventMailboxStatus
	// EventMessagesAdded はメールが増えた（Mailbox、Messages）。
	EventMessagesAdded
	// EventMessagesRemoved はメールが EXPUNGE・移動で消えた（Mailbox、Messages）。
	EventMessagesRemoved
	// EventFlagsChanged はフラグ・キーワードが変わった（Mailbox、Messages）。
	EventFlagsChanged
	// EventMailboxInvalidated はメールボックスの MessageID がすべて無効になった
	// （UIDVALIDITY の変化、メールボックスの削除）。Leaf は一覧を最初から取り直す。
	EventMailboxInvalidated
)

// Event は通知 1 つ。種類によって使う項目が違う（EventKind のコメント参照）。
type Event struct {
	Kind     EventKind
	Account  AccountID
	Mailbox  MailboxID
	Messages []MessageID
	Status   *MailboxStatus
	// View は EventMessagesAdded / Removed / FlagsChanged の後の、そのメールボックスの
	// 一覧の世代（MessagePage.View と比べられる）。
	View uint64
}

// EventFilter は購読するイベントの範囲。ゼロ値はすべて。
type EventFilter struct {
	Accounts  []AccountID // 空ならすべてのアカウント
	Mailboxes []MailboxID // 空ならすべてのメールボックス
	// Messages を指定すると、そのメールに関係するイベントだけ（mailpreviewleaf 用）。
	Messages []MessageID
}
