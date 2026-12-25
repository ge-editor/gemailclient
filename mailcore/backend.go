package mailcore

import (
	"context"
	"io"
	"time"
)

// Backend はアカウント 1 つ分のメール保存先との接続。Core だけが使い、Leaf は使わない。
//
// IMAP の意味論で定義する。IMAP Provider は別プロセスとする方針なので（2026-12-17 決定）、
// 方式 B の外部 IMAP サーバーも方式 A の IMAP Provider も、backend/imapclient の実装 1 つで扱う。
// Maildir を直接操作するのは Provider（cmd/imapprovider）側で、ge のプロセスは Maildir に触れない。
//
// Backend の約束（ステップ 2 の検証結果を反映）:
//   - UID はメールボックス内で増える一方で、再利用しない。UIDNext は権威ある値を返す
//     （これはサーバー側の責任。Provider の maildir パッケージは dovecot-uidlist のヘッダ N を
//     そのまま信じず、「最大 UID + 1」との大きい方を使う。N は古いことがある）。
//   - UIDVALIDITY が変わったら、Select / Status の結果で分かるようにし、Updates にも流す。
//   - Move / Copy / Append は、可能なら新しい UID を返す（IMAP の UIDPLUS: COPYUID / APPENDUID）。
//     キーワードの付け替え（maildir のキーワード文字はメールボックスごとの番号）は
//     Backend の中で行い、Core にはキーワード名だけを見せる。
//   - 名前（MailboxName）は UTF-8。修正 UTF-7 への変換は Backend の中で行う。
//   - 同時書き込みの扱いはサーバー（Provider）の責任。Provider は Dovecot との同時書き込みが
//     検証されるまで、Maildir の単一ライターであることを前提とする。
type Backend interface {
	// Connect は接続・認証する。既に接続中なら何もしない。
	Connect(ctx context.Context) error
	Capabilities() BackendCaps
	Close() error

	// ---- メールボックス ----

	// Delimiter は階層の区切り文字（IMAP の LIST が返すもの。Dovecot の Maildir++ なら '.'）。
	Delimiter() rune
	ListMailboxes(ctx context.Context, subscribedOnly bool) ([]BackendMailbox, error)
	CreateMailbox(ctx context.Context, name MailboxName) error
	DeleteMailbox(ctx context.Context, name MailboxName) error
	RenameMailbox(ctx context.Context, from, to MailboxName) error
	SetSubscribed(ctx context.Context, name MailboxName, subscribed bool) error
	Status(ctx context.Context, name MailboxName) (BackendStatus, error)

	// ---- メール（UID で指定） ----

	// UIDs はメールボックスの全 UID を昇順で返す（criteria があれば SEARCH、sort があれば SORT）。
	// sort を指定して Capabilities().Sort が false なら KindUnsupported。Core が自分で並べる。
	UIDs(ctx context.Context, name MailboxName, criteria *Criteria, sort *BackendSort) (BackendStatus, []UID, error)
	// FetchSummaries は一覧用の情報（フラグ・エンベロープ・サイズ・BODYSTRUCTURE）を返す。
	FetchSummaries(ctx context.Context, name MailboxName, uidValidity uint32, uids []UID) ([]BackendSummary, error)
	// FetchSection は本文の一部（IMAP の BODY.PEEK[section]）を返す。section が空なら全体。
	// 転送符号化は外さない（Core が外す）。既読フラグは変えない。
	FetchSection(ctx context.Context, name MailboxName, uidValidity uint32, uid UID, section string) (io.ReadCloser, error)

	// StoreFlags はフラグを変える。
	StoreFlags(ctx context.Context, name MailboxName, uidValidity uint32, uids []UID, ch FlagChange) error
	// Move / Copy は移動先の UID を uids と同じ順で返す（分からなければ 0）。
	Move(ctx context.Context, from MailboxName, uidValidity uint32, uids []UID, to MailboxName) ([]UID, error)
	Copy(ctx context.Context, from MailboxName, uidValidity uint32, uids []UID, to MailboxName) ([]UID, error)
	// Expunge は \Deleted のメールを消す。uids が空なら全体、あれば UID EXPUNGE。
	Expunge(ctx context.Context, name MailboxName, uidValidity uint32, uids []UID) error
	// Append は追加したメールの UIDVALIDITY と UID を返す（分からなければ 0）。
	Append(ctx context.Context, name MailboxName, raw io.Reader, flags []Flag, date time.Time) (uidValidity uint32, uid UID, err error)

	// ---- 更新通知 ----

	// Watch は name の変更を見張り、ch に流す（IMAP IDLE / NOTIFY、maildir なら fsnotify）。
	// ctx が取り消されるまで続ける。接続が切れたら BackendUpdate{Lost: true} を流して戻る。
	// IDLE しか使えないサーバーでは、同時に見張れるメールボックスは接続 1 本につき 1 つ。
	Watch(ctx context.Context, names []MailboxName, ch chan<- BackendUpdate) error
}

// MailboxName は Backend の中のメールボックスのフルネーム（UTF-8、区切りは Delimiter）。
// Core は MailboxID との対応を持つ。
type MailboxName string

// UID はメールボックス内の IMAP UID。0 は「不明」。
type UID uint32

// BackendCaps は Backend の能力。Core は足りない部分を自分で補う。
type BackendCaps struct {
	Sort       bool // サーバー側ソート（IMAP SORT）
	Move       bool // MOVE が原子的（無ければ COPY + \Deleted + UID EXPUNGE）
	UIDPlus    bool // Move / Copy / Append が新しい UID を返す
	CondStore  bool // MODSEQ（差分同期）
	SpecialUse bool
	Notify     bool // 複数メールボックスを 1 接続で見張れる
	Preview    bool // サーバーが PREVIEW を返す
	ObjectID   bool // RFC 8474 OBJECTID（MAILBOXID・EMAILID）を返す
}

// BackendMailbox は ListMailboxes の 1 行。
type BackendMailbox struct {
	Name MailboxName
	// ObjectID はサーバーの MAILBOXID（RFC 8474）。無ければ空で、Core が対応表で ID を割り当てる。
	ObjectID    string
	Use         SpecialUse
	Subscribed  bool
	Selectable  bool
	HasChildren bool
}

// BackendStatus は STATUS / SELECT の結果。
type BackendStatus struct {
	UIDValidity uint32
	UIDNext     UID
	Messages    int
	Unseen      int
	Recent      int
	HighestMod  uint64 // CondStore のとき
}

// BackendSort は Backend に頼むソート。
type BackendSort struct {
	Key        SortKey
	Descending bool
}

// BackendSummary は FetchSummaries の 1 通分。
type BackendSummary struct {
	UID          UID
	Flags        []Flag
	InternalDate time.Time
	Size         int64
	Envelope     Envelope // Backend がデコードできない部分は生のまま（Core が直す）
	Structure    Part     // PartID は IMAP の section 番号
	Preview      string
	ModSeq       uint64
}

// BackendUpdate は Watch が流す変更。
type BackendUpdate struct {
	Mailbox      MailboxName
	UIDValidity  uint32 // 変わっていたら Core は MailboxID 配下の ID をすべて無効にする
	Added        []UID
	Removed      []UID
	FlagsChanged []UID
	// Status は件数が分かれば入る。
	Status *BackendStatus
	// MailboxesChanged はメールボックスの作成・削除・改名があった（どれかは分からなくてよい）。
	MailboxesChanged bool
	// Lost は接続が切れて、それまでの通知が抜けている可能性がある。Core は取り直す。
	Lost bool
}

// PartialFetcher は、セクションの一部（IMAP の BODY.PEEK[section]<offset.size>）だけを返せる
// Backend（任意）。巨大なメールの本文・原文を先頭だけ読むのに使う。無ければ Core はセクション全体を
// 読んでから切る。返すのは offset から最大 size バイト（セクションがそれより短ければ短い）。
type PartialFetcher interface {
	FetchSectionPartial(ctx context.Context, name MailboxName, uidValidity uint32, uid UID, section string, offset, size int64) (io.ReadCloser, error)
}
