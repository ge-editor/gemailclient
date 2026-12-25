// Package pop3 は POP3 サーバーからメールを取得して Maildir の INBOX に配送する（方式 A）。
// Provider 側のプロセスで動く（imapprovider が取得間隔ごとと SIGUSR1 で Fetch を呼ぶ）。
//
//   - POP3S（tls）・STLS（starttls）・平文（none、loopback のサーバーだけ）。証明書は常に検証する。
//   - USER/PASS と APOP。パスワードは設定ファイルのほか環境変数・ファイルから読める。
//   - UIDL と Maildir のキー（ファイル名の Base）の対応表をアカウントごとに
//     <Maildir>/gemail-pop3/<アカウント>.json に原子的に書き、重複取得を防ぐ。
//   - 取得（保存と対応表の書き込み）と削除（DELE）を分け、途中で止まっても重複も消失も
//     起きない順序にする（Fetcher を参照）。
//   - UIDL の無いサーバーは delete = "immediately" のときだけ扱う。
package pop3
