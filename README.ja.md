# gemailclient

[ge エディタ](https://github.com/ge-editor/ge) の中で動く、端末のメールクライアントです。
ge の Leaf の仕組みにメールの窓（メールボックス・一覧・本文・作成・アドレス帳）を加えた `gemail` と、
Maildir を IMAP で提供する小さなサーバー `imapprovider` からなります。

English: [README.md](README.md)

> **状態：開発中（まだ版は付けていません）。** 動作を確かめているのは Linux だけです。

![gemailclient の画面。左からメールボックス、一覧、本文（添付の画像を表示）](docs/images/screenshot.png)

## できること

- **受信**
  - 外部の IMAP サーバーに直接つなぐ（TLS・STARTTLS、自己署名の CA の追加）。
  - POP3 で取得して Maildir に保存し、それを同じ機械の IMAP Provider で読む。サーバーに残す・何日後に消す、APOP。
  - 新着は IDLE（1 つ目のメールボックス）とポーリングで知らせる。
- **読む**
  - 並べ替え（Provider とサーバーの SORT を使う）、絞り込み、サーバー検索。
  - 本文、HTML のテキスト化、原文表示、巨大なメールの分割表示、`.eml` への保存。
  - 添付の保存・開く、HTML を外部のブラウザで開く（スクリプト・外部の画像は止める）、Kitty 端末での画像表示。
- **書く**
  - 新規・返信・全員に返信・転送、添付、下書き（IMAP の Drafts に保存）。
  - 宛先の補完（アドレス帳と送信の履歴）、ISO-2022-JP での送信。
  - 署名・定型文を選んで挿入、いつも入れる Cc・Bcc・重要度・開封通知の要求（全体とアカウントごと）。
  - 送信は確認してから行い、途中で落ちても黙って二重に送らない。
- **管理**
  - メールボックスの作成・改名・移動・削除・購読、フラグ・キーワード、ゴミ箱への削除、コピー・移動、動かしたメールを元に戻す（`z`）。
  - 重複したメールの削除（`mail-dedupe`。原文を比べて 1 通を残す）。
  - アドレス帳（vCard。1 連絡先 1 ファイル）。
  - 自動振り分け（`rules.toml`。差出人・宛先・件名・本文・ヘッダで移動・既読・フラグ・キーワード。POP3 の取り込み・外部 IMAP の新着・今あるメール。[docs/rules.ja.md](docs/rules.ja.md)）。
  - 手元で学習する迷惑メールのフィルタ（`spam.toml`。使うかは任意。[docs/spam.ja.md](docs/spam.ja.md)）。
- **そのほか**
  - 日本語と英語の画面。各窓の下端のキー案内と `?` の全キー一覧。
  - 設定の読み直し、ファイルの権限の確認と修正。
  - 「メールの名前」ごとに設定・状態・アドレス帳・画面を分ける（`ESC x mail-switch`）。

## まだできないこと

- **Gmail・Outlook.com・Microsoft 365 は使えません。** OAuth2 のトークンの取得・更新がありません（設定の `auth = "xoauth2"` は受け付けますが、接続できません）。
  アプリ パスワードで IMAP・SMTP にログインできるサーバーなら使えます。
- 1 アカウントで複数の差出人、スレッド表示、デスクトップの新着通知
- HTML メールの作成、format=flowed、PGP・S/MIME
- サーバーの Sieve、送信予約・送信の取り消し
- 本文のオフラインキャッシュ、CONDSTORE/QRESYNC、アカウントをまたぐ移動
- パスワードのキーリングは Linux の `secret-tool` のみ。macOS・Windows は確かめていません。
- Dovecot などと同じ Maildir に同時に書き込む使い方は確かめていません（Provider を唯一の書き手にしてください）。

## 必要なもの

| もの | 内容 |
|---|---|
| Go | 1.26.4 以上 |
| ge のソース | `gemail` のビルドに使う（<https://github.com/ge-editor/ge>） |
| 端末 | ge が動く端末。画像の表示は Kitty のグラフィックスプロトコルに対応した端末だけ |
| secret-tool | 任意。`keyring = true` のとき（libsecret） |
| Dovecot | 任意。開発者向けの結合テストだけ |

## ビルド

```bash
git clone https://github.com/ge-editor/gemailclient.git
git clone https://github.com/ge-editor/ge.git           # gemailclient と同じ階層に置く
cd gemailclient
scripts/gen-gowork.sh ../ge                              # go.work を作る（コミットしない）
go build -o bin/imapprovider ./cmd/imapprovider          # IMAP Provider（POP3 を使うときだけ要る）
cmd/gemail/build.sh                                      # bin/gemail（ge にメールの窓を加えたもの）
```

- `gemail` は ge の main パッケージに 1 ファイル（`cmd/gemail/zz_gemail.go.in`）を足してビルドします（`go build -overlay`。ge のソースは書き換えません）。
- ge のビルドタグを足すときは `GE_TAGS="cts hunspell" cmd/gemail/build.sh`。
- ge の各モジュールを並べた開発用のディレクトリ（`go.work` があるもの）を渡すと、それを全部使います：`scripts/gen-gowork.sh ~/go/ge-dev`。

## 使い始める

1. `~/.config/gemail/accounts.toml` にアカウントを書きます（雛形は [contrib/config/accounts.toml.ja](contrib/config/accounts.toml.ja)、手順は [docs/getting-started.ja.md](docs/getting-started.ja.md)、全キーは [docs/configuration.ja.md](docs/configuration.ja.md)）。パスワードは別のファイル（0600）か環境変数かキーリングに置きます。
2. `bin/gemail` を起動し、`ESC x mail` でメールの画面を開きます。
3. どの窓でも `?` でキーの一覧が出ます（[docs/keys.ja.md](docs/keys.ja.md)）。

POP3 で受信するときは、IMAP Provider を設定して動かします（[docs/getting-started.ja.md](docs/getting-started.ja.md) の 4 章、systemd のユーザーサービスの例は [contrib/systemd/](contrib/systemd/)）。

## ドキュメント

docs/ の文書はすべて英語版（`名前.md`）と日本語版（`名前.ja.md`）がある。目次は [docs/README.ja.md](docs/README.ja.md)。

| 文書 | 内容 |
|---|---|
| [docs/getting-started.ja.md](docs/getting-started.ja.md) | ビルド・設定・実行の手順 |
| [docs/configuration.ja.md](docs/configuration.ja.md) | 設定ファイルの全キー、環境変数、ファイルの場所 |
| [contrib/config/](contrib/config/) | 設定ファイルの雛形（全キー入り、日本語コメントの `.ja` と英語コメントの `.en`） |
| [docs/keys.ja.md](docs/keys.ja.md) | 全キーとコマンドの一覧 |
| [docs/development.ja.md](docs/development.ja.md) | 開発：テスト・Dovecot との互換テスト・文書の生成 |
| [docs/leaf.ja.md](docs/leaf.ja.md) | ge のメールの窓（組み込み方・動き・テスト） |
| [docs/imapprovider.ja.md](docs/imapprovider.ja.md) | IMAP Provider（対応コマンド・キャッシュ・go-imap のフォーク） |
| [docs/imapclient-core.ja.md](docs/imapclient-core.ja.md) | IMAP クライアントと Core |
| [docs/pop3-smtp.ja.md](docs/pop3-smtp.ja.md) | POP3 の受信と SMTP の送信 |
| [docs/thunderbird.ja.md](docs/thunderbird.ja.md) | Thunderbird のメールを Maildir に変換する（tb2maildir） |
| [docs/mailcore-design.ja.md](docs/mailcore-design.ja.md) | mailcore の設計 |
| [SECURITY.md](SECURITY.md) | 秘密情報の扱いと脆弱性の連絡 |

## しくみ

```
gemail（ge ＋ leaf/*） ──IMAP/SMTP──▶ 外部のサーバー                 （方式 B）
        │
        └──IMAP（127.0.0.1）──▶ imapprovider ──▶ Maildir ◀── POP3   （方式 A）
```

- gemail は方式 A でも B でも IMAP でつなぎます。gemail のプロセスは Maildir に触れません。
- Maildir は Dovecot 互換（Maildir++、`dovecot-uidlist`、`dovecot-keywords`、`subscriptions`）です。互換性の検証は [verify/](verify/) にあります。
- 窓はメールを識別子（アカウント・メールボックス・メッセージの ID）だけで扱い、Maildir のファイル名や IMAP の UID を見ません。
- ルートのモジュールは ge に依存しません。ge に依存するのは `leaf/` のモジュールだけです。

### ディレクトリ

```
mailcore/            窓が使う API（Core）と interface。core/（実装）・compose/（返信・転送・下書き）・htmltext/・htmlsafe/・subject/・idn/
backend/imapclient/  IMAP クライアント（方式 A・B 共通）
account/             設定ファイルから Core と送信を組み立てる
smtp/                SMTP の送信
addressbook/         アドレス帳（vCard）
i18n/                画面の文言（日本語・英語）
permcheck/           ファイルの権限の確認
imapprovider/        Maildir を IMAP で提供するサーバー
maildir/             Dovecot 互換の Maildir++
pop3/                POP3 の取得
cmd/imapprovider/    Provider の実行ファイル
tbimport/            Thunderbird のメールの変換
cmd/tb2maildir/      変換の実行ファイル
cmd/gemail/          gemail のビルド
leaf/                ge のメールの窓（別モジュール）：maildirleaf・maillistleaf・mailpreviewleaf・mailcomposeleaf・contactsleaf・gemail・mailmode
internal/            テスト用の模擬サーバー・専用 Dovecot など
verify/              Dovecot との互換性の検証環境
```

## テスト

```bash
go vet ./... && go test ./...                            # ルート
(cd leaf && go vet ./... && go test ./...)               # 窓
GEMAIL_DOVECOT_IT=1 go test ./maildir ./imapprovider ./backend/imapclient ./mailcore/core   # Dovecot との結合テスト（任意）
```

結合テストは一時ディレクトリにユーザー権限の Dovecot（127.0.0.1:10143）を作って使い、終わると止めます。
システムの Dovecot には触れません。テストは外部のサーバーにはつながりません。

## ライセンス

[MIT](LICENSE)。他のプロジェクトを元にしたコードと依存のライセンスは [NOTICE.md](NOTICE.md) にあります。
