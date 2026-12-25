package mailcore

import "time"

// ---- アカウント ----

// Account は Leaf に見せるアカウント情報。方式 A / B の違いは含めない（仕様書 2.4）。
type Account struct {
	ID          AccountID
	DisplayName string
	Address     Address // 既定の差出人
	State       AccountState
	// LastError は State が AccountOffline・AccountError になった理由（接続できない、認証失敗など）。
	// 一度も接続を試していない Offline では nil。
	LastError error
	// RetryAt は自動で再接続する予定の時刻（Offline で再試行を待っているとき）。無ければゼロ。
	RetryAt time.Time
}

// AccountState は接続状態。
type AccountState int

const (
	AccountOffline    AccountState = iota // 未接続（キャッシュだけを返せる）
	AccountConnecting                     // 接続・認証中
	AccountOnline                         // 使用可能
	AccountError                          // 認証失敗など、利用者の対応が必要
)

// ---- メールボックス ----

// SpecialUse はメールボックスの役割（RFC 6154）。
type SpecialUse string

const (
	UseNone    SpecialUse = ""
	UseInbox   SpecialUse = "inbox" // INBOX は SPECIAL-USE ではないが同じ扱いにする
	UseSent    SpecialUse = `\Sent`
	UseDrafts  SpecialUse = `\Drafts`
	UseTrash   SpecialUse = `\Trash`
	UseJunk    SpecialUse = `\Junk`
	UseArchive SpecialUse = `\Archive`
)

// Mailbox は一覧に出すメールボックス 1 つ。
type Mailbox struct {
	ID      MailboxID
	Account AccountID
	// Path は表示用の階層（UTF-8）。例: ["Archive", "2026"]。ID の代わりに使ってはならない。
	Path        []string
	Use         SpecialUse
	Subscribed  bool
	Selectable  bool // \Noselect でない
	HasChildren bool
	// Status は分かっていれば入る（MailboxListOptions.WithStatus）。
	Status *MailboxStatus
}

// Name は表示用の名前（Path の最後）。
func (m Mailbox) Name() string {
	if len(m.Path) == 0 {
		return ""
	}
	return m.Path[len(m.Path)-1]
}

// MailboxStatus は件数など（IMAP STATUS 相当）。UIDNEXT・UIDVALIDITY は Leaf に見せない。
type MailboxStatus struct {
	Messages int
	Unseen   int
	Recent   int
	Size     int64 // 0 は不明
}

// MailboxListOptions は Mailboxes の取得条件。
type MailboxListOptions struct {
	SubscribedOnly bool
	WithStatus     bool
}

// ---- メール ----

// Flag は IMAP のシステムフラグまたはキーワード。
// システムフラグは `\` で始まる。それ以外はキーワード（$Important、利用者定義など）。
type Flag string

const (
	FlagSeen     Flag = `\Seen`
	FlagAnswered Flag = `\Answered`
	FlagFlagged  Flag = `\Flagged`
	FlagDeleted  Flag = `\Deleted`
	FlagDraft    Flag = `\Draft`

	// よく使うキーワード
	KeywordForwarded Flag = "$Forwarded"
	KeywordImportant Flag = "$Important" // 仕様書 8.3 の「重要度」
	KeywordJunk      Flag = "$Junk"
	KeywordNotJunk   Flag = "$NotJunk"
	// 手元のフィルタ（spam）の判定の印。利用者が答えを出す（$Junk・$NotJunk）と外す。
	KeywordAutoJunk  Flag = "$AutoJunk"  // 迷惑と判定した
	KeywordMaybeJunk Flag = "$MaybeJunk" // どちらとも言えない
)

// IsKeyword はシステムフラグでなければ true。
func (f Flag) IsKeyword() bool { return len(f) > 0 && f[0] != '\\' }

// FlagChange はフラグの変更。Add と Remove に同じフラグがあれば Remove が勝つ。
type FlagChange struct {
	Add    []Flag
	Remove []Flag
}

// Address はメールアドレス。Name は RFC 2047 をデコード済みの UTF-8。
type Address struct {
	Name    string
	Address string
}

// Envelope はヘッダの主要部分（デコード済み）。
type Envelope struct {
	Date            time.Time
	Subject         string
	From            []Address
	Sender          []Address
	ReplyTo         []Address
	To              []Address
	Cc              []Address
	Bcc             []Address
	MessageIDHeader string // RFC 5322 Message-ID（<> を除く）
	InReplyTo       []string
	References      []string
}

// Summary は一覧 1 行分の情報（maillistleaf の表示項目、仕様書 6.2）。
type Summary struct {
	ID             MessageID
	Mailbox        MailboxID
	Envelope       Envelope
	Flags          []Flag // システムフラグとキーワードの両方
	InternalDate   time.Time
	Size           int64  // RFC822.SIZE（CRLF 換算）
	HasAttachments bool   // 添付がある（HTML の本文に埋め込まれた画像は数えない）
	HasText        bool   // 本文として表示する text/plain がある
	HasHTML        bool   // 本文として表示する text/html がある
	Preview        string // 先頭数十文字（取れなければ空）
}

// Has は Flags に f が含まれるか。
func (s Summary) Has(f Flag) bool {
	for _, x := range s.Flags {
		if x == f {
			return true
		}
	}
	return false
}

// Part は MIME の構造 1 つ分（BODYSTRUCTURE 相当）。
type Part struct {
	ID          PartID
	ContentType string // "text/plain" など小文字
	Params      map[string]string
	Charset     string // 元の文字コード（表示時に Core が UTF-8 に変換する）
	Encoding    string // "base64"、"quoted-printable" など
	Disposition string // "inline"、"attachment"、""
	Filename    string // RFC 2231 / 2047 デコード済み
	ContentID   string
	Size        int64 // 転送符号化後のサイズ
	Children    []Part
}

// Message は mailpreviewleaf が表示するメール（本文の中身は含まない）。
type Message struct {
	Summary Summary
	// Headers は全ヘッダ（デコード済み、同名は出現順）。「ヘッダー表示」用。
	Headers []Header
	// Structure は MIME 構造。
	Structure Part
	// TextPart / HTMLPart は本文として表示するパート（無ければ空）。
	// multipart/alternative からの選択は Core が行う。
	TextPart PartID
	HTMLPart PartID
	// Attachments は添付ファイルとして扱うパート。HTML から cid: で参照される画像も含む。
	Attachments []Part
	// BodyParts は添付ではない本文側のパートのうち、添付の一覧から保存・開くができるように見せるもの：
	// text/html のすべてと、本文として表示していない text/plain（メーリングリストのフッターなど）。
	// 転送で引き継ぐ添付（Attachments）には入れない。ファイル名が無ければ Filename は空のまま。
	BodyParts []Part
}

// Header はヘッダ 1 行。
type Header struct {
	Name  string
	Value string // RFC 2047 デコード済み
}

// TextBody は UTF-8 に変換した本文。
type TextBody struct {
	Part    PartID
	Text    string
	Charset string // 元の文字コード（ISO-2022-JP など）
	// Lossy は変換できない文字を置き換えたとき true。
	Lossy bool
	// Truncated は TextPrefix が先頭だけを返したとき true。Remaining は残りのおよそのバイト数。
	Truncated bool
	Remaining int64
}

// ---- 一覧・検索 ----

// SortKey は一覧の並び順。
type SortKey int

const (
	SortArrival SortKey = iota // 到着順（UID 順）
	SortDate
	SortFrom
	SortTo
	SortSubject
	SortSize
)

// ListQuery は Core.List の条件。
type ListQuery struct {
	Sort       SortKey
	Descending bool
	// Offset と Limit はページング（当面この方式。大規模メールボックス向けのカーソル方式は将来課題）。
	// Limit 0 は Core の既定値。
	Offset int
	Limit  int
	// Filter は絞り込み（nil なら全件）。
	Filter *Criteria
}

// MessagePage は一覧の 1 ページ。
type MessagePage struct {
	Items []Summary
	// Total は条件に合う全件数。
	Total int
	// View は一覧の世代。メールボックスの内容が変わると変わる。
	// Leaf はイベントの View と比べて、取り直しが必要かを判断できる。
	View uint64
}

// Criteria は検索条件（項目間は AND）。空の項目は条件に含めない。
type Criteria struct {
	Text    string // ヘッダと本文のどこか
	From    string
	To      string
	Cc      string
	Subject string
	Body    string
	Since   time.Time // この日以降（日付単位）
	Before  time.Time // この日より前
	// 三値: nil は条件なし。
	Seen          *bool
	Flagged       *bool
	HasAttachment *bool
	WithFlags     []Flag // すべて付いている
	WithoutFlags  []Flag // どれも付いていない
	// Or は追加の条件群。いずれか 1 つに合えばよい（この Criteria の他の項目とは AND）。
	Or []Criteria
}

// SearchScope は検索範囲。
type SearchScope struct {
	// Mailboxes が空なら Account の全メールボックス。
	Account   AccountID
	Mailboxes []MailboxID
}

// ---- 追加・移動 ----

// AppendOptions は Core.Append の指定。
type AppendOptions struct {
	Flags []Flag
	Date  time.Time // ゼロなら現在時刻
}

// Placement は Core.Delete の後のメールの場所。
type Placement struct {
	// Mailbox は今あるメールボックス。ゴミ箱へ移したらゴミ箱、\Deleted を付けただけなら元のまま、
	// 完全に消した（または、できなかった）なら空。
	Mailbox MailboxID
	// ID は今の ID（サーバーが新しい ID を返さなければ空）。
	ID MessageID
}

// DeletePolicy は Core.Delete の振る舞い（アカウント設定で決める）。
type DeletePolicy int

const (
	// DeleteToTrash はゴミ箱へ移動する（既定）。ゴミ箱の中では DeleteMarkAndExpunge と同じ。
	DeleteToTrash DeletePolicy = iota
	// DeleteMark は \Deleted を付けるだけ（Expunge は別に行う）。
	DeleteMark
	// DeleteMarkAndExpunge は \Deleted を付けてすぐ EXPUNGE する。
	DeleteMarkAndExpunge
)
