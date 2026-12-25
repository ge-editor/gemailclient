package mailcore

// Leaf 間で tree.DispatchLeafRequest(destination, behavior, flag, data, f) の data に渡す値。
//
// ge の editorleaf が tree.OpenRequest を型 switch で受けるのと同じ形にする。
// gecore には置かず（仕様書 2.2）、メール機能側のこのパッケージに置く。
// どの値も識別子だけを持ち、メールの中身は持たない（仕様書 7.2）。
//
// 送り先（destination）と behavior の対応:
//
//	"maillistleaf"    "select-mailbox"  ShowMailboxRequest
//	"maillistleaf"    "show-search"     ShowSearchRequest
//	"mailpreviewleaf" "show-message"    ShowMessageRequest
//	"mailcomposeleaf" "compose"         ComposeRequest
//
// 注意: 現在の tree.DispatchLeafRequest は結果の callback を送り手に返さない
// （エラーは gelog に出るだけ）。受け手は自分でエラーを表示する。

// ShowMailboxRequest はメールボックスの一覧を表示させる。
type ShowMailboxRequest struct {
	Mailbox MailboxID
	// Follow はカーソルが当たっただけの表示（窓を開かず、今の窓も移さない）。false なら開いて移る。
	Follow bool
}

// ShowSearchRequest は検索結果を一覧に表示させる。
type ShowSearchRequest struct {
	Search SearchID
	Title  string // 一覧の見出し（検索条件の要約）
}

// ShowMessageRequest はメールを表示させる。
type ShowMessageRequest struct {
	Message MessageID
	// Follow はカーソルが当たっただけの表示（窓を開かず、今の窓も移さず、既読にしない）。
	// false なら開いて移り、既読にする。
	Follow bool
}

// ComposeRequest はメール作成を始めさせる。
type ComposeRequest struct {
	Account AccountID
	Kind    DraftKind
	// Source は返信・転送元（DraftNew なら空）。下書きの編集再開なら Draft。
	Source MessageID
	Draft  MessageID
	// To は新しいメール（DraftNew）の宛先（アドレス帳の窓の m など）。
	To []Address
}
