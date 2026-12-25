// Package account はアカウント設定（TOML）と、それから Core・Sender を組み立てる処理。
//
//   - 方式 A（mode = "provider"、gemailclient の IMAP Provider に loopback で接続）と
//     方式 B（mode = "external"、外部の IMAP サーバー）。どちらも backend/imapclient を使う。
//   - IMAP / SMTP のサーバー、接続の保護（tls / starttls / none は loopback のみ）、認証方式。
//   - パスワードは password_env（環境変数）・password_file（ファイルの 1 行目）・keyring
//     （OS のキーリング。Linux は secret-tool）から、使うたびに取り出す。password に平文で
//     書くこともできるが勧めない。OAuth2 のトークンは BuildOptions.Tokens で渡す。
//   - 設定ファイルはリポジトリに入れない（仕様書 18 章）。
package account
