package mailcore

import (
	"context"
	"strings"
	"time"
)

// 送信と下書き保存は Core とは別の interface にする（mailcomposeleaf が使う）。
//
// 仕様書 14 章:「SMTP 送信成功と送信済みフォルダへの保存は別の処理」
// 「二重送信を防止するため、送信状態を管理する」。
// そのため送信は「ジョブ」として扱い、送信と送信済み保存の状態を別々に持つ。

// Draft は作成中のメール。Leaf が持つ編集内容。
type Draft struct {
	Account AccountID
	From    Address
	To      []Address
	Cc      []Address
	Bcc     []Address
	ReplyTo []Address
	Subject string
	Body    string // text/plain、UTF-8
	// Attachments はファイルパスで持つ（送信・保存のときに読む）。
	Attachments []DraftAttachment
	// InReplyTo は返信・転送元。References・In-Reply-To ヘッダと \Answered / $Forwarded の
	// 付与に使う。
	InReplyTo MessageID
	Kind      DraftKind
	// InReplyToHeader と References は返信の In-Reply-To・References ヘッダに入れる
	// RFC 5322 の Message-ID（"<" と ">" を除く）。Composer.ReplyDraft が入れる。
	InReplyToHeader string
	References      []string
	// Importance は重要度（空ならヘッダを付けない）。ReceiptTo は開封通知（MDN、RFC 8098）の送り先
	// （Disposition-Notification-To。アドレスが空なら求めない）。どちらも空なら JSON に出さない：
	// smtp.JobIDFor が下書きの JSON から ID を作るので、使わないメールの ID を変えないため。
	Importance Importance `json:",omitzero"`
	ReceiptTo  Address    `json:",omitzero"`
}

// Importance はメールの重要度（RFC 2156 の Importance ヘッダの値）。
type Importance string

const (
	ImportanceNone   Importance = "" // 指定しない
	ImportanceHigh   Importance = "high"
	ImportanceNormal Importance = "normal"
	ImportanceLow    Importance = "low"
)

// ParseImportance は high・normal・low（大文字・小文字は区別しない）を読む。空は ImportanceNone。
func ParseImportance(s string) (Importance, bool) {
	switch v := Importance(strings.ToLower(strings.TrimSpace(s))); v {
	case ImportanceNone, ImportanceHigh, ImportanceNormal, ImportanceLow:
		return v, true
	}
	return ImportanceNone, false
}

// ComposeDefaults は新しいメール・返信・転送に自動で入れるもの（アカウントごとに決めたもの）。
type ComposeDefaults struct {
	Cc, Bcc     []Address
	Importance  Importance
	ReadReceipt bool   // 開封通知を差出人のアドレスに求める
	Signature   string // 署名の ID（空なら入れない）
}

// Signature は選んで入れられる署名。
type Signature struct {
	ID   string // ComposeDefaults.Signature が指す
	Name string // 表示用
	// Text は署名の本文（使うたびに読む。ファイルを直せばすぐ効く）。
	Text func() (string, error)
}

// Template は選んで本文に入れられる定型文。
type Template struct {
	Name    string
	Subject string // 一緒に入れる件名（空なら件名に触れない）
	// Text は定型文の本文（使うたびに読む。ファイルを直せばすぐ効く）。
	Text func() (string, error)
}

// DraftKind は新規・返信・転送の別。
type DraftKind int

const (
	DraftNew DraftKind = iota
	DraftReply
	DraftReplyAll
	DraftForward
)

// DraftAttachment は添付 1 つ。
type DraftAttachment struct {
	Path        string
	Name        string // 空なら Path のファイル名
	ContentType string // 空なら推定
	// FromMessage・FromPart は転送で元メールのパートをそのまま付けるとき（Path は空）。
	FromMessage MessageID
	FromPart    PartID
}

// Composer は返信・転送の下書きを作る（引用・宛先・件名の組み立て）。
type Composer interface {
	NewDraft(ctx context.Context, account AccountID) (Draft, error)
	ReplyDraft(ctx context.Context, to MessageID, all bool) (Draft, error)
	ForwardDraft(ctx context.Context, msg MessageID) (Draft, error)
}

// DraftStore は下書きの保存先（方式 A / B とも Drafts メールボックスへの APPEND）。
type DraftStore interface {
	// Save は下書きを保存する。replace に前の版の ID を渡すと、保存後に前の版を消す。
	// 保存した下書きの ID を返す。
	Save(ctx context.Context, d Draft, replace MessageID) (MessageID, error)
	// Load は保存済みの下書きを Draft に戻す。
	Load(ctx context.Context, id MessageID) (Draft, error)
}

// SendJobID は送信ジョブの識別子。Message-ID ヘッダから作り、同じ下書きの再送で同じ値になる。
type SendJobID string

// SendState は送信ジョブの状態。
type SendState int

const (
	SendQueued     SendState = iota // 送信待ち
	SendSending                     // SMTP で送信中
	SendSent                        // SMTP が受理した（送信済み保存はまだ）
	SendSaved                       // 送信済みメールボックスにも保存した（完了）
	SendFailed                      // SMTP が拒否した・送れなかった（LastError）
	SendUnknown                     // 送信中に切れた等で、届いたか分からない。自動再送しない
	SendSaveFailed                  // 送信は済んだが保存に失敗した。保存だけ再試行できる
)

// SendJob は送信ジョブの状態。
type SendJob struct {
	ID        SendJobID
	Account   AccountID
	State     SendState
	Subject   string
	Updated   time.Time
	LastError error
	// Sent は保存した送信済みメールの ID（SendSaved のとき）。
	Sent MessageID
	// From はジョブを作ったときの差出人（エンベロープの送信元）。再試行してもこのまま。
	From string
	// Server はこのジョブを送る SMTP サーバー（host:port）。今の設定のもの。
	Server string
	// CharsetFallback は、アカウントの send_charset（iso-2022-jp など）で表せない文字があって UTF-8 で
	// 送るとき、その最初の文字（そうでなければ空）。
	CharsetFallback string
}

// Sender は SMTP 送信。
type Sender interface {
	// Submit は下書きを送信キューに入れる。同じ SendJobID のジョブが既にあれば
	// 新しく作らずにそれを返す（二重送信の防止）。draft は送信後に消す下書きの ID（空でもよい）。
	Submit(ctx context.Context, d Draft, draft MessageID) (SendJob, error)
	// Job はジョブの状態を返す。
	Job(ctx context.Context, id SendJobID) (SendJob, error)
	// Jobs は完了していないジョブを返す（起動時に送信待ち・状態不明を見せる）。
	Jobs(ctx context.Context) ([]SendJob, error)
	// Retry は SendFailed / SendSaveFailed のジョブを再試行する。SendUnknown は
	// 利用者が force を指定したときだけ再送する。
	Retry(ctx context.Context, id SendJobID, force bool) error
	Cancel(ctx context.Context, id SendJobID) error
	// Watch はジョブの状態変化を流す。cancel で止める。
	Watch() (jobs <-chan SendJob, cancel func())
}
