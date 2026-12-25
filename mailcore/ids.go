package mailcore

// 識別子はすべて「不透明な文字列」。
//
//   - Leaf は中身を解釈しない（分解・組み立てをしない）。比較・保存・受け渡しだけをする。
//   - DispatchLeafRequest の data any にそのまま入れられ、Workspace の Leaf データ（JSON）に
//     文字列として保存できる。
//   - Maildir のファイル名や IMAP の UID は Leaf からは見えない。中に UID が入っていても、
//     それを取り出す手段は Core にしか無い。
//
// 文字列の形式は Core の内部仕様で、Leaf が依存してはならない。現時点の案は README.md を参照。

// AccountID はアカウントの識別子。アカウント設定で利用者が付ける短い名前
// （例: "home"、"work"）をそのまま使う。設定を書き換えない限り変わらない。
type AccountID string

// MailboxID はメールボックスの識別子。**改名しても変わらない**。
//
// 作り方（Core の内部仕様、Leaf は依存しない）:
//   - サーバーが RFC 8474 の OBJECTID（MAILBOXID）を返すときはその値を使う。
//     gemailclient の IMAP Provider は Dovecot 互換 Maildir の dovecot-uidlist にある
//     メールボックス GUID（G フィールド）を MAILBOXID として返す。GUID はディレクトリの改名で変わらない。
//   - 返さないサーバー（方式 B の一部）では、Core がアカウントごとの対応表
//     （ID ⇔ 名前、ge の状態ディレクトリに保存）で ID を割り当てる。ge から行った改名は
//     対応表を書き換えて ID を保つ。ge の外で改名されたものは「削除＋作成」に見え、別の ID になる。
//
// 削除されたメールボックスの ID を渡すと ErrNotFound になる。
type MailboxID string

// MessageID はメール 1 通の識別子。内部的には (MailboxID, UIDVALIDITY, UID) の組。
//
//   - MailboxID が改名で変わらないので、改名しても MessageID は変わらない。
//   - 同じメールでも、別のメールボックスへ移動・コピーすると別の MessageID になる
//     （IMAP で UID がメールボックスごとに振られるのと同じ）。Core.Move / Copy は
//     新しい MessageID を返す。
//   - メールボックスの UIDVALIDITY が変わると、そのメールボックスの MessageID はすべて
//     古くなる。古い ID を渡すと ErrStaleID（Kind == KindStale）になる。Core は
//     MailboxInvalidated イベントも出す。Leaf は一覧を取り直す。
//   - RFC 5322 の Message-ID ヘッダとは無関係（そちらは Envelope.MessageIDHeader）。
type MessageID string

// PartID はメール内の MIME パートの識別子（IMAP の section 番号 "1.2" に相当）。
// MessageID と組で使う。Leaf は解釈しない。
type PartID string

// SearchID は Core が保持する検索結果の識別子（Search を参照）。
type SearchID string
