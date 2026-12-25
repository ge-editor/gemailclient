// Package imapprovider は Maildir を IMAP サーバーとして提供する（方式 A）。
// cmd/imapprovider が別プロセスとして動かす。ge はこれに IMAP で接続する。
//
// IMAP の処理は go-imap v2 の imapserver に任せ、このパッケージは Session として
// maildir パッケージ（Dovecot 互換の Maildir++）を読み書きする。
//
//   - Maildir ごとに 1 つの Provider だけが書く（Dovecot とは同時に動かさない）。
//     複数の IMAP クライアントが同時に接続してよい。
//   - メールボックスごとに 1 つの mailbox を全接続で共有し、操作を mutex で直列にする。
//     他の接続への EXISTS / EXPUNGE / FETCH FLAGS は imapserver.MailboxTracker で知らせる
//     （IDLE 中ならすぐ、そうでなければ次のコマンドの後）。
//   - 起動時に全メールボックスを Sync する。SELECT 中のメールボックスは定期的に
//     （sync_interval）と各コマンドの後（1 秒に 1 回まで）に Sync し、外部配送
//     （POP3 などで new/ に入ったメール）を見つける。
//   - MAILBOXID（RFC 8474 OBJECTID）として dovecot-uidlist のメールボックス GUID を返し、
//     mailcore の不変な MailboxID の元にする。
package imapprovider
