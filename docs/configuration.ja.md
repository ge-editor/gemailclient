# 設定の一覧

English: [configuration.md](configuration.md)

gemailclient の設定ファイルは 2 つです（ほかに任意で振り分けの規則 `rules.toml` と迷惑メールのフィルタ `spam.toml`）。どちらも TOML で、**知らないキーがあるとエラー**になります（書き間違いに気づけるように）。

| ファイル | 使うもの | 既定の場所 |
|---|---|---|
| `accounts.toml` | gemail（ge にメールの画面を加えたもの） | `~/.config/<名前>/accounts.toml`（`<名前>` は下の「メールの名前」。既定 `gemail`） |
| `imapprovider.toml` | IMAP Provider（方式 A のときだけ） | `~/.config/gemail/imapprovider.toml`（`-config` で変える） |
| `rules.toml`（任意） | 自動振り分けの規則（gemail と IMAP Provider が共用。書き方は [rules.ja.md](rules.ja.md)） | `accounts.toml` と同じディレクトリ（Provider は `rules_file` で変えられる） |
| `spam.toml`（任意） | 手元の迷惑メールのフィルタ（gemail と IMAP Provider が共用。[spam.ja.md](spam.ja.md)） | `accounts.toml` と同じディレクトリ（Provider は `spam_file` で変えられる） |

`~/` はホームディレクトリに置き換えます。パスワードを書くファイル・設定ファイルは自分だけが読めるように（0600）してください。
権限は `ESC x mail-fix-permissions`、`imapprovider check-permissions [--fix]` で確かめられます。

全キーを書いたテンプレートが [contrib/config/](../contrib/config/) にあります（日本語のコメント付き `*.toml.ja`、英語のコメント付き `*.toml.en`）。
写して使います：

```bash
mkdir -p ~/.config/gemail
install -m 600 contrib/config/accounts.toml.ja ~/.config/gemail/accounts.toml
install -m 600 contrib/config/imapprovider.toml.ja ~/.config/gemail/imapprovider.toml   # 方式 A のときだけ
```

テンプレートとこの文書のキーは、テストで設定の定義と比べています（食い違うとテストが失敗します）。

---

## 1. accounts.toml

### 1.1 `[[account]]`（アカウント。いくつでも）

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `id` | 文字列（英数字で始まり、英数字と `. _ -`） | 必須 | アカウントの短い名前。状態ディレクトリの中の名前にも使う。重複は不可 |
| `name` | 文字列 | — | 画面に出す名前 |
| `address` | メールアドレス | — | 既定の差出人。`[account.smtp]` があるときは必須 |
| `from_name` | 文字列 | — | 差出人の名前 |
| `mode` | `provider` / `external` | `external` | `provider`：同じ機械の IMAP Provider（方式 A。サーバーは loopback に限る）。`external`：外部の IMAP サーバー（方式 B） |
| `delete` | `trash` / `mark` / `expunge` | `trash` | 削除の方式：ゴミ箱へ移す／`\Deleted` を付けるだけ／付けてすぐ消す |
| `watch` | 文字列の配列 | `["INBOX"]` | 新着を見張るメールボックス。1 つ目は IDLE、残りはポーリング |
| `trash` | 文字列 | `"Trash"` | ゴミ箱（SPECIAL-USE `\Trash`）が無いときに作る名前 |
| `sent` | 文字列 | `"Sent"` | 送信済み（`\Sent`）が無いときに作る名前 |
| `send_charset` | `utf-8` / `iso-2022-jp` | `utf-8` | 送るメールの文字コード。`iso-2022-jp` で表せない文字（𠮷・絵文字など）があれば、そのメールだけ UTF-8 で送り、送信の後に知らせる |
| `hide_mailboxes` | `true` / `false` | `false` | `true` なら、メールボックスの窓にこのアカウントを出さない。表示だけの設定で、送信・From の候補・返信の差出人・新着の見張りなどは変わらない。いくつかのアカウントで 1 つの Maildir を共通に使うとき、1 つだけを残してほかに書く |

### 1.2 `[account.imap]`（必須）と `[account.smtp]`（任意。無ければ送信しない）

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `server` | `host:port` | 必須 | サーバー |
| `security` | `tls` / `starttls` / `none` | `mode = "provider"` の IMAP は `none`、それ以外は `tls` | `none` は loopback のサーバーにだけ使える |
| `username` | 文字列 | — | ログイン名 |
| `auth` | IMAP：`login` / `plain` / `xoauth2` / `oauthbearer`、SMTP：`plain` / `login` | 自動 | 認証の方式。**`xoauth2`・`oauthbearer` は設定としては受け付けるが、今の gemail はトークンを取得・更新しないので接続できない**（Gmail・Outlook.com・Microsoft 365 は未対応） |
| `password_file` | パス | — | 1 行目がパスワードのファイル（末尾の改行は除く）。0600 にする |
| `password_env` | 環境変数の名前 | — | その環境変数の値をパスワードにする |
| `keyring` | `true` / `false` | `false` | OS のキーリングから取る。Linux の `secret-tool`（libsecret）のみ。属性は `service=gemailclient account=<id> protocol=imap\|smtp` |
| `password` | 文字列 | — | 平文のパスワード。書けるが勧めない |
| `ca_file` | パス | — | 追加で信頼する CA（自己署名のサーバー用。PEM） |
| `disable_caps` | 文字列の配列 | — | IMAP のみ：使わない拡張（例 `["IDLE"]`。調査用） |

`username` を書いたときは、`password_file`・`password_env`・`keyring`・`password` の**どれか 1 つ**が必要です。
パスワードは使うたびに読み出し、メモリには持ち続けません。

### 1.3 `[addressbook]`（任意）

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `path` | 絶対パスか `~/…` | `$XDG_DATA_HOME/<名前>/contacts`（既定 `~/.local/share/<名前>/contacts`） | ディレクトリ（1 連絡先 1 ファイルの vCard）か `.vcf` ファイル |
| `ask_on_send` | `true` / `false` | `true` | 送信の後、アドレス帳に無い宛先を登録するか聞く |

### 1.4 `[ui]`（任意）

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `language` | `ja` / `en`（`ja_JP.UTF-8` のような書き方も可） | `LC_ALL`・`LC_MESSAGES`・`LANG` から決める | 画面の言語 |
| `key_hints` | `true` / `false` | `true` | 各窓の下端にキー案内行を出す（`ESC x mail-key-hints` でも切り替えられる） |
| `special_names` | `true` / `false` | `true` | INBOX・Drafts などを画面の言語の名前（受信箱・下書き）で出す。`false` ならサーバーの名前のまま |
| `body_limit` | 大きさ（`1MiB`・`512KiB`・バイト数） | `1MiB` | 本文の窓で一度に出す本文の上限。超えた分は省き、`C-c C-l` で全部読み込む |
| `html_limit` | 大きさ | `2MiB` | HTML の本文の上限 |
| `raw_limit` | 大きさ | `1MiB` | 原文表示の上限 |

### 1.5 `[compose]` と `[account.compose]`（任意。送るメールに自動で入れるもの）

`[compose]` が全アカウントの既定です。`[account.compose]`（その `[[account]]` の中）に書いたキーは、そのアカウントでだけ既定に勝ちます
（`cc = []`・`bcc = []`・`priority = "none"`・`read_receipt = false`・`signature = ""` で、入れないようにできます）。何も書かなければ何も入れません。

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `cc` | 文字列の配列（`アドレス` か `名前 <アドレス>`） | — | いつも Cc に入れるアドレス |
| `bcc` | 文字列の配列 | — | いつも Bcc に入れるアドレス |
| `priority` | `high` / `normal` / `low` / `none` | `none` | 重要度。`none` 以外なら `Importance`・`Priority`・`X-Priority` ヘッダを付ける |
| `read_receipt` | `true` / `false` | `false` | 開封通知（MDN）を差出人のアドレスに求める（`Disposition-Notification-To` ヘッダ）。返すかどうかは相手とそのメーラーしだい |
| `signature` | 署名の `id` | — | 初めから入れる署名 |

新しいメール・返信・全員に返信・転送を作るときに作成画面に入り、1 通ごとに直したり消したりできます。動きの詳しいことは [leaf.ja.md](leaf.ja.md) の「自動で入れるものと署名」。

### 1.6 `[[signature]]`（任意。署名。いくつでも）

作成の窓の `C-c C-w` で選ぶと、カーソルの所に入ります。

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `id` | 文字列（1 行） | `name` | `[compose]` などの `signature` が指す名前。重複は不可 |
| `name` | 文字列（1 行） | `id` | 選ぶときに出る名前（`id` と `name` のどちらかは必須） |
| `text` | 文字列（`"""` で複数行） | — | 署名の本文。`file` とどちらか 1 つ |
| `file` | 絶対パスか `~/…` | — | 署名のファイル（UTF-8、64 KiB まで）。使うたびに読む |

```toml
[compose]
bcc = ["me@example.jp"]
signature = "work"

[[signature]]
id = "work"
name = "仕事"
text = """
山田 太郎
株式会社 見本 営業部
"""
```

### 1.7 `[[template]]`（任意。定型文。いくつでも）

作成の窓の `C-c C-t` で選ぶと、本文のカーソルの所に入ります。署名と違い、区切りの `-- ` は付きません。

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `name` | 文字列（1 行） | 必須 | 選ぶときに出る名前 |
| `subject` | 文字列（1 行） | — | 一緒に入れる件名。もう件名があれば「`定型文の件名; 元の件名`」にする |
| `text` | 文字列（`"""` で複数行） | — | 定型文の本文。`file` とどちらか 1 つ |
| `file` | 絶対パスか `~/…` | — | 定型文のファイル（UTF-8、64 KiB まで）。使うたびに読む |

```toml
[[template]]
name = "発送のお知らせ"
subject = "発送のお知らせ"
text = """
様

ご注文の品を発送しました。
"""
```

設定を変えたら `ESC x mail-reload-config` で読み直せます（変わったアカウントだけを作り直し、誤りがあれば今のまま）。

---

## 2. imapprovider.toml

### 2.1 一番上

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `listen` | `host:port` | `127.0.0.1:1143` | 待ち受けるアドレス。TLS が無いときは loopback に限る |
| `sync_interval` | 時間（`10s`・`1m`） | `10s` | 外から Maildir の `new/` に入ったメールを探す間隔 |
| `debug` | `true` / `false` | `false` | IMAP の送受信をログに出す。**パスワードも出る**ので普段は使わない |
| `cache_dir` | パスか `"off"` | `$XDG_STATE_HOME/imapprovider/cache`（既定 `~/.local/state/imapprovider/cache`） | 一覧の情報（エンベロープ・BODYSTRUCTURE・大きさ）のキャッシュ。`<cache_dir>/<利用者>/<メールボックス>.cache`。`"off"` でディスクには置かない |
| `cache_entries` | 整数 | `20000` | メモリに置くキャッシュの件数。負ならメモリには置かない |
| `rules_file` | パスか `"off"` | この設定ファイルと同じディレクトリの `rules.toml` | POP3 で取り込んだメールに当てる振り分けの規則（gemail と同じファイル。書き方は [rules.ja.md](rules.ja.md)）。無ければ規則なし。取得のたびに変わったか見て読み直し、壊れていれば前の規則のまま使う |
| `spam_file` | パスか `"off"` | この設定ファイルと同じディレクトリの `spam.toml` | POP3 で取り込んだメールに使う迷惑メールのフィルタの設定（gemail と同じファイル。[spam.ja.md](spam.ja.md)）。無ければ使わない |

### 2.2 `[tls]`（任意。無ければ TLS なし）

| キー | 値 | 内容 |
|---|---|---|
| `cert` | パス | 証明書（PEM） |
| `key` | パス | 秘密鍵（PEM）。0600 にする |
| `implicit` | `true` / `false` | `true`：接続直後から TLS（IMAPS）、`false`：STARTTLS |

### 2.3 `[[users]]`（利用者。いくつでも）

| キー | 値 | 内容 |
|---|---|---|
| `id` | 文字列 | IMAP のログイン名（accounts.toml の `[account.imap] username`）。`[[pop3]]` の `user` が指し、キャッシュの置き場所にも使う。重複は不可。無ければ `name` を使う |
| `name` | 文字列（1 行） | 表示とログ用（既定は `id`） |
| `password_hash` | bcrypt のハッシュ | `imapprovider hash-password` で作る（標準入力の 1 行目をハッシュにする） |
| `maildir` | 絶対パスか `~/…` | その利用者の Maildir（Maildir++。Dovecot と同じ形） |

### 2.4 `[[pop3]]`（任意。POP3 で取得して Maildir の INBOX（振り分けの規則に合えばその行き先）に入れる）

| キー | 値 | 既定 | 内容 |
|---|---|---|---|
| `user` | 文字列 | 必須 | 入れる先の `[[users]]` の `id` |
| `id` | 文字列（英数字と `- _ .`） | `name` | 対応表のファイル名（`<Maildir>/gemail-pop3/<id>.json`）。重複は不可。変えると対応表が別になり、サーバーにあるメールを全部取り直す |
| `name` | 文字列（1 行） | `id` | 表示とログ用（`id` と `name` のどちらかは必須） |
| `interval` | 時間 | `5m` | 取得の間隔（0 は不可）。`kill -USR1 <pid>` ですぐ取得する |
| `server` | `host:port` | 必須 | POP3 サーバー |
| `security` | `tls` / `starttls` / `none` | `tls` | `none` は loopback のみ |
| `username` | 文字列 | 必須 | ログイン名 |
| `password_file` / `password_env` / `password` | | | パスワード（どれか 1 つ。`password` は勧めない） |
| `apop` | `true` / `false` | `false` | APOP で認証する |
| `ca_file` | パス | — | 追加で信頼する CA |
| `delete` | `never` / `immediately` / `after_days` | `never` | サーバーのメールを消すか |
| `delete_after_days` | 整数 | — | `delete = "after_days"` のときの日数 |
| `rules_account` | 文字列 | `id` | 振り分けの規則の `account` と比べる名前。gemail のアカウントの `id` と違うときは、そろえると規則を共用できる |

`id` が無かった頃の設定（`[[users]]`・`[[pop3]]`・`[[signature]]` に `name` だけを書いたもの）は、そのまま使えます。
`name` を変えたいときは、先に **今の `name` と同じ値の `id`** を書き足してください。`[[pop3]]` に違う `id` を書き足して、前の `name` の
対応表が残っているときは、二重に取り込まないように、取得せずにログで知らせます。`id` を知らない古い版は、`id` を書いた設定を読めません。

---

## 3. 環境変数

| 変数 | 使うもの | 内容 |
|---|---|---|
| `GEMAIL_NAME` | gemail | メールの名前（既定は最後に使った名前、それも無ければ `gemail`）。設定・状態・アドレス帳・画面の場所を決める |
| `GEMAIL_CONFIG` | gemail | accounts.toml の場所 |
| `GEMAIL_STATE_DIR` | gemail | 状態ディレクトリ |
| `GEMAIL_NO_RESTORE` | gemail | `1` なら、引数なしで起動しても前回のメールの画面を戻さない |
| `XDG_CONFIG_HOME`・`XDG_STATE_HOME`・`XDG_DATA_HOME` | gemail・imapprovider | 既定の場所の元 |
| `LC_ALL`・`LC_MESSAGES`・`LANG` | gemail | 画面の言語（`[ui] language` が無いとき） |
| `password_env` で指定した変数 | gemail・imapprovider | パスワード |

## 4. メールの名前と場所

メールの名前 N（既定 `gemail`、小文字のみ。`ge` と `default` は使えない）で、次の場所が決まります。
`ESC x mail N` か `ESC x mail-switch` で切り替えられ、最後に使った名前を次に起動したときに開きます。

| もの | 場所 |
|---|---|
| 設定 | `~/.config/N/accounts.toml` |
| 状態（下書き・送信ジョブ・ログ・迷惑メールの学習データなど） | `~/.local/state/N/` |
| アドレス帳 | `~/.local/share/N/contacts/` |
| 画面の並び | `~/.local/state/N/N.ge-workspace` |

## 5. コマンドラインの引数

| コマンド | 内容 |
|---|---|
| `imapprovider [-config パス]` | Provider を起動する |
| `imapprovider hash-password` | 標準入力の 1 行目を bcrypt にして表示する |
| `imapprovider check-permissions [-config パス] [--fix]` | 設定・鍵・パスワード・Maildir・POP3 の対応表の権限を確かめる（`--fix` でグループ・ほかの利用者の権限を外す） |
| `gemail [ge の引数]` | ge と同じ。メールの画面は `ESC x mail` で開く |
