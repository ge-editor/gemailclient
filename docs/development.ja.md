# 開発の手引き

English: [development.md](development.md)

gemailclient に手を入れる人向けの文書。使い方は [getting-started.ja.md](getting-started.ja.md)。

## モジュールとビルド

| モジュール | 場所 | ge への依存 |
|---|---|---|
| `github.com/ge-editor/gemailclient` | リポジトリの一番上 | 無い（mailcore などが誤って gecore を import するとビルドエラーで気づける） |
| `github.com/ge-editor/gemailclient/leaf` | `leaf/` | ある（gecore・editorleaf など。ルートは `replace ../` で同じリポジトリのものを使う） |
| `gemailclient/verify/gomaildir` | `verify/gomaildir/` | 無い（go-maildir と Dovecot の互換を調べた検証プログラム） |

```bash
scripts/gen-gowork.sh ../ge     # go.work（コミットしない）。ge の clone か、go.work のある ge の開発用ディレクトリ
cmd/gemail/build.sh             # bin/gemail
go build -o bin/imapprovider ./cmd/imapprovider
```

- go.work は手元の ge のソースを使う。go.work なし（`GOWORK=off`）では leaf/go.mod に書いた公開版の ge のモジュールを使う。
  両方で通ることを確かめる。
- ge-dev にモジュールが増えたら（ビルドで `cannot find module providing package github.com/ge-editor/…`）、
  `scripts/gen-gowork.sh` で go.work を作り直す。
- `cmd/gemail/build.sh` は ge の main パッケージを必要とするので、go.work に ge のソースが要る。
- go-imap v2 はフォーク（github.com/ge-editor/go-imap）を `replace` で使う。差し替え方は
  [imapprovider.ja.md](imapprovider.ja.md) の「go-imap のフォーク」。

## テスト

```bash
gofmt -l . leaf                                            # 何も出なければよい
go vet ./... && go test -race ./...                        # ルート
(cd leaf && go vet ./... && go test -race ./...)           # 窓（go.work あり）
(cd leaf && GOWORK=off go test -race ./...)                # 窓（公開版の ge）
LANG=C go test ./...                                       # ロケールに依らないこと
GEMAIL_DOVECOT_IT=1 go test -race ./maildir ./imapprovider ./backend/imapclient ./mailcore/core
cmd/gemail/build.sh /tmp/gemail-check                      # ビルドできること
cmd/gemail/check-keys.sh                                   # メールの窓のキーが ge のキーに奪われないこと
```

- テストはすべて 127.0.0.1 の模擬サーバー（`internal/mockpop3`、go-smtp の server、自前の IMAP Provider）か、
  専用の Dovecot だけに接続する。実在のメールサーバーには接続しない。
- `GEMAIL_DOVECOT_IT=1` は `internal/dovecottest` が一時ディレクトリにユーザー権限の Dovecot（127.0.0.1:10143）を
  作って使い、終わると止める。システムの Dovecot の設定やサービスには触れない。10143 番が使用中なら失敗する。
- テストは設定・状態のディレクトリを一時ディレクトリに向ける（`GEMAIL_STATE_DIR`・`XDG_STATE_HOME`・
  `XDG_CONFIG_HOME`）。利用者の `~/.config`・`~/.local` に書かない。

## 文書とテストの照合

文書の一部は定義から作り、テストで食い違いを見つける。

| 文書 | 元 | テスト | 直し方 |
|---|---|---|---|
| [keys.md](keys.md)・[keys.ja.md](keys.ja.md) の `<!-- keys:… -->` の間 | 窓ごとのキーの表（`ui.KeyDef`）、窓の Ex コマンド、gemail のグローバルな Ex コマンド、i18n のカタログ | `TestKeysDoc`・`TestCommandsDoc`（leaf/） | `(cd leaf && GEMAIL_UPDATE_DOCS=1 go test -p 1 ./...)` |
| [contrib/config/](../contrib/config/) のテンプレート、[configuration.md](configuration.md)・[configuration.ja.md](configuration.ja.md) の 1・2 章の表 | `account.Config`・`imapprovider.Config` の TOML のタグ | `TestTemplates`（account・imapprovider。spam.toml と [spam.ja.md](spam.ja.md) は spam） | 手で直す（テンプレートが読めること、キーの過不足を確かめる） |

設定のキーを足したら、構造体・テンプレート 2 つ（ja・en）・configuration の文書 2 つ（configuration.md・configuration.ja.md）を直す。
キーやコマンドを変えたら keys.md と keys.ja.md を書き直す。

## 文書の決まり

- 文書は英語（`<名前>.md`。こちらが基本）と日本語（`<名前>.ja.md`）の 2 つ。先頭に互いへのリンクを置く。片方を直したらもう片方も直す。
- 画面の文言は `i18n/ja.go`・`i18n/en.go` のカタログ（[leaf.ja.md](leaf.ja.md) の「言語（i18n）」）。
- 例のアドレス・サーバーは例示用のドメイン（`example.jp`・`example.com` など）にする。gemail は例示用のドメインを
  「見本のまま」と知らせるので、それを確かめないテストでは `home.arpa` などを使う。
- 利用者名・ホスト名・実在のドメイン・パスワードを書かない。

## 検証環境

- [verify/dovecot/README.ja.md](../verify/dovecot/README.ja.md)：ユーザー権限の Dovecot 2.3（127.0.0.1:10143）。`./setup.sh` で設定を生成する。
- [verify/gomaildir/README.ja.md](../verify/gomaildir/README.ja.md)：go-maildir v0.6.0 と Dovecot の Maildir 互換表。

## 文書の地図（開発者向け）

| 文書 | 内容 |
|---|---|
| [mailcore-design.ja.md](mailcore-design.ja.md) | mailcore の設計の記録（識別子・層・イベント） |
| [imapclient-core.ja.md](imapclient-core.ja.md) | IMAP クライアント・Core・account の実装 |
| [leaf.ja.md](leaf.ja.md) | ge のメールの窓の作りと動き |
| [imapprovider.ja.md](imapprovider.ja.md) | IMAP Provider の実装とライブラリの選定 |
| [pop3-smtp.ja.md](pop3-smtp.ja.md) | POP3 の受信と SMTP の送信（重複・消失を起こさない順序） |
