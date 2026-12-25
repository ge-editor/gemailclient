// Package maildir は Dovecot 互換の Maildir++ を操作する。IMAP Provider と POP3 取得が使う。
//
// メールファイルのディレクトリ作成（tmp/new/cur）と tmp/ の掃除は
// github.com/emersion/go-maildir を使い、go-maildir が扱わない Dovecot 互換部分を
// このパッケージで実装する（verify/gomaildir の検証結果による）。
//
//   - ファイル名（filename.go）: "<一意名>,S=<サイズ>,W=<CRLF換算サイズ>:2,<フラグ><キーワード>"
//   - dovecot-uidlist（uidlist.go）: UIDVALIDITY・UID・メールボックス GUID。次の UID はヘッダ N を
//     そのまま信じず max(N, 最大UID+1)。ファイルの無い行は削除済み。UID は再利用しない。
//   - dovecot-keywords（keywords.go）: キーワード名 ⇔ ファイル名の文字 a〜z。移動・コピー時の付け替え
//   - subscriptions（subscriptions.go）: "V\t2" 形式。階層はタブ、名前は修正 UTF-7
//   - フォルダ（store.go）: Maildir++ の ".A.B"、maildirfolder、修正 UTF-7 のディレクトリ名、
//     dovecot-uidvalidity による UIDVALIDITY の採番
//   - メール（mailbox.go）: new/ の一覧、1 通だけ cur/ へ、配送、UID の割り当て、フラグ変更、移動、削除
//
// 書き込みの排他は Dovecot と同じドットロック（"<ファイル>.lock" を O_EXCL で作って中身を書き、
// rename で置き換える）。ただし Dovecot との同時書き込みは未検証なので、当面はこのパッケージの
// 利用者（Provider）が Maildir の唯一の書き手であることを前提とする。
//
// メールボックス名は UTF-8 で受け取り、階層の区切りは Separator（"."）。INBOX は Maildir のルート。
// このパッケージは Unix（ファイル名の区切り ":"）を前提とする。
package maildir
