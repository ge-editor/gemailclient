# はじめに：ビルド・設定・実行

English: [getting-started.md](getting-started.md)

設定ファイルの全キーは [configuration.ja.md](configuration.ja.md)、キーの一覧は [keys.ja.md](keys.ja.md) にある。

gemailclient は 2 つのプロセスで動く。

- **gemail**（`bin/gemail`）：ge エディタにメールの画面（Leaf）を加えたもの。IMAP サーバーに接続し、SMTP で送信する。
- **IMAP Provider**（`bin/imapprovider`）：Maildir を 127.0.0.1 の IMAP で提供する。POP3 の取得もここで行う。

使い方は 2 通り。

| 方式 | 受信 | 要るもの |
|---|---|---|
| 方式 B（外部 IMAP） | gemail が外部の IMAP サーバーに直接つなぐ | gemail だけ |
| 方式 A（POP3＋Provider） | Provider が POP3 で取得して Maildir に保存し、gemail は Provider に IMAP でつなぐ | gemail と Provider |

## 1. 前提

| もの | 内容 |
|---|---|
| Go | go.mod の `go 1.26.4` 以上 |
| ge のソース | <https://github.com/ge-editor/ge> の clone か、ge の各モジュールを並べた開発用のディレクトリ（`go.work` があるもの）。gemail のビルドはこれを読むだけで、変更しない |
| secret-tool | 任意。`keyring = true` を使うときだけ要る（libsecret） |
| Dovecot | 任意。開発者向けの結合テストだけ |

## 2. ビルド

リポジトリの一番上で実行する。

```bash
git clone https://github.com/ge-editor/ge.git ../ge     # ge のソース（まだ無ければ）
scripts/gen-gowork.sh ../ge                        # go.work を作る（コミットしない）
cmd/gemail/build.sh                                # bin/gemail（ge にメールの Leaf を加えたもの）
go build -o bin/imapprovider ./cmd/imapprovider    # IMAP Provider（方式 A のときだけ）
```

- `scripts/gen-gowork.sh [場所]`：引数（無ければ環境変数 `GE_DEV`）で ge のソースの場所を渡す。省くと `~/go/ge-dev`、`../ge` の順に探す。
  ge の clone なら ge だけを、`go.work` のある開発用のディレクトリならそこに並んだモジュールを全部 go.work に入れる。
- `cmd/gemail/build.sh [出力先]`：既定の出力先は `bin/gemail`。ge の Makefile と同じビルドタグを足すときは
  `GE_TAGS="cts hunspell" cmd/gemail/build.sh`。
- `build.sh` は `go build -overlay` で、ge の main パッケージに `cmd/gemail/zz_gemail.go.in` を `zz_gemail.go`
  （`gemail.Init()` を呼ぶだけ）として置いたものとしてビルドする。ディスク上の ge のソースには何も書かない。
- `bin/` はコミットしない（.gitignore）。

## 3. gemail の設定（accounts.toml）

テンプレートを写して直す。全キーは [configuration.ja.md](configuration.ja.md)。

```bash
mkdir -p ~/.config/gemail
install -m 600 contrib/config/accounts.toml.ja ~/.config/gemail/accounts.toml
```

置き場所は `$GEMAIL_CONFIG`、無ければ `~/.config/gemail/accounts.toml`（メールの名前が gemail のとき。5 章）。
知らないキーがあるとエラーになる（メールの画面にエラーが出る）。アカウントは `[[account]]` を並べる。
いちばん小さい例（方式 B）：

```toml
[[account]]
id = "home"                      # 必須。英数字で始まり、英数字と . _ -
name = "自宅"
address = "me@example.jp"        # 既定の差出人。送信するなら必須
mode = "external"                # external（既定）/ provider（方式 A）

[account.imap]
server = "imap.example.jp:993"
username = "me@example.jp"
password_file = "~/.config/gemail/home.pass"

[account.smtp]                   # 無ければ送信しない
server = "smtp.example.jp:465"
username = "me@example.jp"
password_file = "~/.config/gemail/home.pass"
```

方式 A のアカウントは `mode = "provider"`、`[account.imap]` の `server` を Provider の `listen`（既定 `127.0.0.1:1143`）、
`username` を Provider の `[[users]]` の `name` にする（`security` の既定は `none`）。

### パスワードの渡し方

`username` があるサーバーには、次のうち **ちょうど 1 つ**を書く。パスワードは使うたびに取り出し、メモリに持ち続けない。

| キー | 内容 |
|---|---|
| `password_file` | ファイルの 1 行目（末尾の改行は無視）。`~/` は展開する。権限は 600 にする |
| `password_env` | 環境変数の名前。gemail を起動するシェルで設定しておく |
| `keyring = true` | `secret-tool lookup service gemailclient account <id> protocol imap\|smtp`。登録は `secret-tool store --label=gemail service gemailclient account <id> protocol imap` |
| `password` | 平文。書けるが勧めない |

パスワードのファイルを作るときは、端末の履歴に残らないようにする：

```bash
(umask 077; read -rs PW && printf '%s\n' "$PW" > ~/.config/gemail/home.pass; unset PW)
```

Gmail・Outlook.com・Microsoft 365 は OAuth2 が要るので、今は使えない（`auth = "xoauth2"` は受け付けるが接続できない）。

### 設定を変えたら

accounts.toml はメールの画面を最初に開いたときに読む。動いている gemail で書き換えると、メールボックスの窓と
エコー行に「設定が変わりました（ESC x mail-reload-config で読み直し）」と出る。`ESC x mail-reload-config` で
読み直す（起動し直しても同じ）。SMTP だけを変えたならそのアカウントの送信だけ、それ以外ならすべての接続を
作り直す。設定に誤りがあれば今の設定のまま使い続けてエラーを出す。パスワードのファイルの中身は送るたびに
読むので、読み直しは要らない。

address や server が見本（example.jp など）のままだと、メールボックスの窓のアカウントの行に「注意 N 件」が出る。

### ファイルの権限

設定・パスワード・状態のファイルがほかの利用者に読める権限（0644 など）だと、メールボックスの窓に
「権限が緩いファイル N 件（ESC x mail-fix-permissions）」と出る（ge が作る予備ファイル
`accounts.toml.~日時~` も 0644 になる）。`ESC x mail-fix-permissions` で一覧を確かめ、y で直す
（ファイル 0600、ディレクトリ 0700）。

## 4. IMAP Provider（方式 A のときだけ）

### 4.1 設定

```bash
install -m 600 contrib/config/imapprovider.toml.ja ~/.config/gemail/imapprovider.toml
read -rs PW && printf '%s\n' "$PW" | bin/imapprovider hash-password; unset PW
```

`hash-password` は標準入力の 1 行目を bcrypt にして表示する。表示された `$2a$10$...` を `[[users]]` の `password_hash` に
書く（gemail の accounts.toml の方には、元のパスワードを `password_file` などで渡す）。`maildir` は Maildir++ のルート
（Dovecot と同じ形式）。POP3 で取得するときは `[[pop3]]` の「# 」を外して直す。全キーは [configuration.ja.md](configuration.ja.md) の 2 章、
Provider のしくみは [imapprovider.ja.md](imapprovider.ja.md)。

既定の置き場所は `~/.config/gemail/imapprovider.toml`（`-config` で変えられる）。知らないキーがあると起動しない。

### 4.2 起動

```bash
bin/imapprovider                                   # 既定の設定ファイルを読む
bin/imapprovider -config path/to/imapprovider.toml
```

`imapprovider: listening on 127.0.0.1:1143` と出れば待ち受けている。ログは標準エラーに出る。止めるときは Ctrl+C（SIGINT）か
SIGTERM。`kill -USR1 <PID>` で POP3 をすぐ取得する。権限は次で確かめる（`--fix` でグループ・ほかの利用者の権限を外す）：

```bash
bin/imapprovider check-permissions
```

gemail は Provider を起動しない。**systemd のユーザーのサービスとして動かすのを勧める**（ログインしている間
動き続け、gemail を閉じても POP3 の取得が続き、複数の ge 端末から同じ Provider を使える）。ユニットは
`contrib/systemd/imapprovider.service`、置くのは `scripts/install-imapprovider-service.sh`（自分で実行する）：

```bash
scripts/install-imapprovider-service.sh                     # ~/.config/systemd/user/imapprovider.service を置く
systemctl --user daemon-reload
systemctl --user enable --now imapprovider.service          # 今すぐ起動し、次のログインからも起動する
```

- スクリプトは ExecStart をこのリポジトリの `bin/imapprovider` と設定ファイル
  （既定 `~/.config/gemail/imapprovider.toml`、`--config FILE` で変更）の絶対パスに書き換えて置くだけ。
  ユニットが既にあれば `--force` が無い限り上書きしない。`--enable` を付けると上の systemctl も実行する。
- 手で置くなら `contrib/systemd/imapprovider.service` を `~/.config/systemd/user/` に写し、ExecStart のパス
  （`%h` はホーム）を直す。
- `Restart=on-failure`（落ちたら 5 秒後に起動し直す）、`UMask=0077`、`NoNewPrivileges=yes`。

```bash
systemctl --user status imapprovider               # 状態
journalctl --user -u imapprovider -f               # ログ（標準エラー）
systemctl --user reload imapprovider               # POP3 を今すぐ取得（SIGUSR1。設定は読み直さない）
systemctl --user restart imapprovider              # 設定や bin/imapprovider を変えたら
systemctl --user disable --now imapprovider        # やめる
```

ログアウトしても動かし続けたいときは `loginctl enable-linger`（管理者の操作が要る場合がある）。

Provider が動いていないと、メールボックスの窓のアカウントの行に「オフライン」、モード行に
「connection refused」が出て、gemail は自動で再接続を続ける（起動すればつながる）。

**注意**：同じ Maildir を Dovecot なども使っている場合、同時に書き込むことは確かめていない。Provider を唯一の書き手にする。

## 5. メールの名前

設定・状態・アドレス帳・メールの画面の場所は「メールの名前」（既定 `gemail`）で決まる。実行ファイル名
（ge の `--exe-name`）には依らないので、gemail 対応で作った ge を `ge` の名前で使っていても、ESC x mail は
同じ設定・同じ状態を使う。

| もの | 場所 |
|---|---|
| アカウント設定 | `~/.config/<名前>/accounts.toml`（`GEMAIL_CONFIG` で上書き） |
| 状態（下書き・送信待ち・対応表・履歴・ログ） | `~/.local/state/<名前>/`（`$XDG_STATE_HOME/<名前>`。`GEMAIL_STATE_DIR` で上書き） |
| アドレス帳 | `~/.local/share/<名前>/contacts`（`[addressbook] path` で上書き） |
| メールの画面（ワークスペース） | `~/.local/state/<名前>/<名前>.ge-workspace`（ワークスペースの名前も `<名前>`） |

- 起動したときの名前は、環境変数 `GEMAIL_NAME` があればそれ、無ければ最後に使った名前（切り替えたときに
  `~/.local/state/gemail/last-name` に記録する。0600）、それも無ければ gemail。記録が読めない・使えない名前の
  ときは gemail で開いて知らせる。動いている間は `ESC x mail 名前`（例 `ESC x mail work`）か
  `ESC x mail-switch`（ミニバッファで聞く。Tab で使ったことのある名前を補完）で切り替える。切り替えると、
  前の名前のメールの画面を保存して閉じ、接続を切ってから、新しい名前の設定で開き直す。
- 名前に使えるのは英小文字・数字・`-`・`_`。大文字は小文字にそろえて扱う（`Work` は `work`）。空と `ge`
  （ge 本体の `~/.config/ge`・`~/.local/state/ge` と重なる）、`default`（ge の既定のワークスペース
  `default.ge-workspace` と重なる）は使えない。設定ファイルの場所が名前で決まるので、名前は設定ファイルには書けない。
- 1 つのプロセスで開くメールの名前は 1 つ（同時に 2 つの名前を使うなら、もう 1 つの gemail を別に起動する）。
- 名前が gemail のとき、状態は bin/gemail の ge 自身の状態（`default.ge-workspace`・`marks.json` など）と同じ
  `~/.local/state/gemail` に入るが、ファイルの名前は重ならない。

## 6. 起動と終了

1. （方式 A）`bin/imapprovider` を動かしておく（4.2）。
2. `bin/gemail` を起動する（ge と同じ。`bin/gemail ファイル` やディレクトリも開ける）。
3. `ESC x mail` でメールの画面に切り替える。メールの画面はメール専用のワークスペース
   （状態ディレクトリの `<名前>.ge-workspace`）に置き、エディタとしての ge の既定のワークスペース（default）には
   足さない。アカウントの読み込みと接続はこのとき始まる（ge の起動は遅くならない）。元の画面には C-x p
   （ワークスペース・RootTree の切り替え）で戻る。
4. 終了は ge と同じ（`C-x C-c`）。メールの画面の配置と選んでいたメールボックス・メール・作成中の下書きは
   `<名前>.ge-workspace` に保存される（ge の自動保存と同じく 5 秒ごとと終了のとき）。次に**引数なしで**
   `bin/gemail`（または `ge --exe-name gemail`）を起動すると、前回のメールの画面が戻る（`--work` で
   `<名前>.ge-workspace` を渡したのと同じ）。
   - 実行ファイル名が gemail 以外（`ge` など）のとき、ファイル・ディレクトリ・`--work`・`--default-work`・
     標準入力を渡したときは素の ge と同じ動き（メールの画面は ESC x mail で開く）。
   - `<名前>.ge-workspace` が無い最初の起動と、`GEMAIL_NO_RESTORE=1 bin/gemail` のときは、新しい画面で始まる。
   - 同じ状態ディレクトリを使う gemail が 2 つ同時に動いているとき（bin/gemail と、ge からの ESC x mail
     など）、`<名前>.ge-workspace` を使うのは先に開いた方だけ（`<名前>.ge-workspace.lock` のロック）。もう一方の
     メールの画面は「保存しません」と知らせて一時のファイル（状態ディレクトリの `workspace-tmp/`、12 時間後に
     消す）に書く。
   - これは gemail 対応の ge だけの動き（ge 本体の仕様は変えていない）。

## 7. 画面と主なキー

`ESC x mail` でメールの画面（RootTree `mail`）に切り替わり、左からメールボックス・一覧・本文の
3 列の窓が並ぶ（初めては幅の約 19%・39%・42%。直した分割はワークスペースに保存され、次からはそれが戻る）。
窓の移動は ge と同じ `C-x o`。`ESC x mail-new` で新しいメール。

各窓の下端（モード行の下）の 1 行（キー案内行）に、その窓で今使える主なキーが出る。全部のキーはメールボックス・一覧・
アドレス帳の窓で `?`、本文・作成の窓で `C-c ?`。ミニバッファに一覧が出て、文字を打つと絞り込み、Enter でそのキーの
動作を実行し、C-g で閉じる。案内行は `ESC x mail-key-hints` で出す・隠すを切り替えられる。全キーとコマンドは [keys.ja.md](keys.ja.md)。

| 窓 | よく使うキー |
|---|---|
| メールボックス | カーソルで一覧に表示、Enter 一覧の窓へ、f 絞り込み、u 未読があるものだけ、Insert 作成、Delete 削除、F2 改名、m 移動、M-c 再接続、M-n 新規 |
| 一覧 | カーソルで本文を表示、Enter 本文の窓へ（既読にする）、Space 印、m 移動、d 削除、f 絞り込み、s 検索、M-r 返信、M-a 全員に返信、M-f 転送、M-n 新規、u 既読・未読、U 未読だけ、! フラグ、o・O 並べ替え |
| 本文 | Space 半画面送る、M-h ヘッダ全表示、M-t HTML とテキスト、C-c C-s 添付を保存、C-c C-o 添付・URL を開く、M-r M-a M-f 返信・全員に返信・転送 |
| 作成 | C-c C-c 送信、C-x C-s 保存（ファイルと Drafts）、C-c C-a 添付、C-c C-w 署名、C-c C-t 定型文、C-c C-k 破棄、To・Cc・Bcc の行で C-c Tab（F3）か「,」で宛先の補完、From の行で C-c Tab（F3）なら差出人をほかのアカウントに |

`M-` は `ESC` を先に押しても打てる（M-r は ESC r）。

下書きを選んだとき・返信・新規は、本文の窓が作成の窓に入れ替わる（分割しない）。送るかやめると本文に戻る。
書きかけのまま一覧で別のメールを選んでも、作成の窓はそのまま（エコー行で知らせる）。本文・作成の窓のファイルは
`.eml` で、ge の言語モード Mail でヘッダ・アドレス・引用・署名が色分けされる。

作成の窓の下書きは次の形のテキスト（書けるヘッダは From・To・Cc・Bcc・Reply-To・Subject・Importance・Disposition-Notification-To・Attach）。
いつも入れる Cc・Bcc・重要度・開封通知の要求と署名は、accounts.toml の `[compose]` と `[[signature]]` で決められる（定型文は `[[template]]`。[configuration.ja.md](configuration.ja.md) の 1.5〜1.7）。
ヘッダの誤りは送信・保存のときにその行へカーソルが移り、理由がエコー行に出る。送信の前に、宛先の一覧と、
件名なし・添付の書き忘れ・外部ドメイン・重複の注意を出して y/n で確かめる。

```
From: 山田 太郎 <me@example.jp>
To: 佐藤 <sato@example.jp>
Subject: 見積もりの件
Attach: ~/doc/見積書.pdf

本文
```

アドレス帳（vCard）は `ESC x mail-contacts` でアドレス帳の窓を開く（f 絞り込み、Enter 編集、M-n 新規、d 削除、
m 印の人にメール、? 全キー）。編集は「名前: / メール: / 組織: / 電話: / タグ: / メモ:」の簡単な形式で、保存（C-x C-s）
すると vCard に書き戻す。グループはタグで表す（`営業部/1課` のように階層にできる）。

窓ごとの動きの詳しいことは [leaf.ja.md](leaf.ja.md)。

## 8. ログと状態ディレクトリ

| もの | 場所 |
|---|---|
| gemail の状態 | `$GEMAIL_STATE_DIR`、無ければ実行ファイル名に依らず `$XDG_STATE_HOME/<名前>`、無ければ `~/.local/state/<名前>`（名前の既定は gemail） |
| gemail のログ | 状態ディレクトリの `gemail.log`（接続の失敗・認証の失敗・接続できたこと。画面を壊さないよう標準エラーには出さない） |
| メールボックスの対応表・送信ジョブ | 状態ディレクトリの `accounts/<id>/` |
| 作成中の下書き・添付の一時ファイル | 状態ディレクトリの `compose/`（下書きは `.eml` と `.json`、権限 600。送信・破棄で消す） |
| 本文の窓が表示するファイル | 状態ディレクトリの `preview/`（権限 444。窓を閉じると消す） |
| C-c C-o で開いた添付 | 状態ディレクトリの `open/`（権限 600。12 時間後、次に開くときに消す） |
| メールの画面の作業領域 | 状態ディレクトリの `<名前>.ge-workspace`（ロックは `<名前>.ge-workspace.lock`） |
| ge の作業領域 | `<ge の状態ディレクトリ>/default.ge-workspace`（ge の状態ディレクトリは `~/.local/state/<実行ファイル名>`。メールの画面は入らない） |
| Provider のログ | Provider の標準エラー（systemd なら `journalctl --user -u imapprovider`） |
| Provider のキャッシュ | `~/.local/state/imapprovider/cache/`（`cache_dir`） |
| POP3 の対応表 | `<Maildir>/gemail-pop3/<name>.json` |

## 9. よくあるトラブル

| 症状 | 原因と対処 |
|---|---|
| アカウントの行が「接続中…」のまま／「オフライン 12秒後に再接続」 | サーバーに接続できない。アカウントを選ぶとモード行に理由が出る（`connection refused` なら待ち受けているものが無い。方式 A なら `bin/imapprovider` が動いているか、`listen` と `imap.server` のポートが同じかを確かめる。`i/o timeout` ならアドレスやファイアウォール）。`gemail.log` にも出る。M-c で今すぐ再接続 |
| 「認証エラー」 | 利用者名かパスワードが違う。方式 A では `imap.username` が Provider の `[[users]] name` と同じか、パスワードが `hash-password` に渡したものと同じかを確かめる。自動では再試行しないので、直したら M-c |
| 送信で「secret-tool is not installed」 | `keyring = true` だが secret-tool が無い。`password_file` か `password_env` に変える |
| メールの画面に「unknown keys」 | 設定ファイルに知らないキーがある（綴りを確かめる） |
| accounts.toml を直したのに、送信が前のサーバーのまま | 設定は最初に読んだものを使い続ける。`ESC x mail-reload-config` で読み直す。失敗した送信を `ESC x mail-send-retry` で送り直すと今の設定のサーバーで送るが、差出人は作ったときのままなので、address を直したなら新しく作って送る |
| 送信の失敗の文 | 「アカウント home（自宅）、SMTP host:port、<段階> で失敗: …」。段階が接続ならサーバー名・ポート、TLS なら証明書、認証なら username とパスワードを確かめる |
| 「password_file is empty」「needs exactly one of password, password_env, password_file, keyring」 | パスワードの指定が無いか 2 つ以上ある |
| 「mode provider needs a loopback imap server」 | `mode = "provider"` で imap.server が 127.0.0.1 などでない。外部のサーバーなら `mode = "external"` |
| Provider が「plaintext IMAP is allowed only on a loopback address」で起動しない | `listen` が loopback でないのに `[tls]` が無い |
| 方式 A でいつも「認証エラー」 | テンプレートの `password_hash`（`REPLACE.WITH…`）を `hash-password` の出力に置き換えていない |
| 使わない見本のアカウント（example.jp など）があって遅い | 接続できないアカウントは再接続を繰り返す。他のアカウントの表示は止めないが、使わないものは accounts.toml から外す |

テストの動かし方は [README.ja.md](../README.ja.md#テスト) と [development.ja.md](development.ja.md)。
