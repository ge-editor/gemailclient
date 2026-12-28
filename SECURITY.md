# Security / セキュリティ

## Reporting a vulnerability / 脆弱性の連絡

Please do **not** open a public issue for security problems. Use GitHub's private vulnerability reporting
(the repository's **Security** tab → **Report a vulnerability**). Reports in English or Japanese are welcome.

セキュリティの問題は公開の issue にせず、GitHub の非公開の報告（リポジトリの **Security** タブ →
**Report a vulnerability**）で知らせてください。日本語でも英語でも構いません。

Only the latest commit of the default branch is supported. / 対応するのは既定のブランチの最新だけです。

## How gemailclient handles secrets / 秘密情報の扱い

- **Passwords** are read from `password_file`, `password_env` or the OS keyring (`secret-tool`, Linux only) each
  time they are needed, and are not kept in memory. `password` (plain text in the configuration file) is accepted
  but discouraged. See [docs/configuration.md](docs/configuration.md).
- **Permissions**: configuration, password files, the TLS key, the state directory and the address book should be
  readable only by you (files 0600, directories 0700). gemail writes its own files that way.
  `ESC x mail-fix-permissions` and `imapprovider check-permissions --fix` check them and remove group / other access.
- **IMAP Provider** (`imapprovider`) refuses plain-text IMAP on anything but a loopback address; to listen on
  another address configure `[tls]`. Without TLS on a non-loopback address with STARTTLS, LOGIN / AUTHENTICATE
  are refused until STARTTLS. User passwords are stored as bcrypt hashes.
- **TLS**: `security = "none"` is allowed only for a loopback server. Certificates are verified against the system
  roots plus an optional `ca_file`; there is no option to skip verification.
- **Debug logging**: `debug = true` in imapprovider.toml logs the IMAP conversation **including passwords**.
  Do not enable it on a system other people can read the logs of.
- **Mail content**: HTML mail is shown as text (no scripts, no remote content is loaded). When you open the HTML part in
  your browser, it gets a rebuilt copy with scripts and remote references removed and a Content-Security-Policy that
  forbids network access. An HTML file sent as an attachment is opened unchanged. Attachments are opened
  only when you ask, from a private temporary directory in the state directory.
- **Sending**: a message is sent only after you confirm; send jobs are recorded so that a crash does not
  silently send twice (a retry asks first).

## 秘密情報の扱い（日本語）

- パスワードは `password_file`・`password_env`・OS のキーリング（`secret-tool`、Linux のみ）から、使うたびに読み出し、
  メモリに持ち続けません。設定ファイルに平文で書く `password` も使えますが勧めません（[docs/configuration.ja.md](docs/configuration.ja.md)）。
- 設定・パスワードのファイル・TLS の鍵・状態ディレクトリ・アドレス帳は、自分だけが読めるように（ファイル 0600、
  ディレクトリ 0700）してください。`ESC x mail-fix-permissions`・`imapprovider check-permissions --fix` で確かめ、
  グループ・ほかの利用者の権限を外せます。
- IMAP Provider は、TLS が無ければ loopback のアドレスでしか待ち受けません。利用者のパスワードは bcrypt で持ちます。
- `security = "none"` は loopback のサーバーにだけ使えます。証明書の確認を省く設定はありません。
- imapprovider.toml の `debug = true` は **パスワードも含めて** IMAP の送受信をログに出します。
- HTML のメールはテキストにして出します（スクリプトは動かさず、外部の画像なども読み込みません）。HTML のパートを
  ブラウザで開くときは、スクリプトと外部の参照を取り除き、Content-Security-Policy で通信を止めた写しを渡します。
  添付ファイルとして送られた HTML は、そのまま開きます。
- 送信は確認してから行い、送信ジョブを記録するので、途中で落ちても黙って二重に送ることはありません。
