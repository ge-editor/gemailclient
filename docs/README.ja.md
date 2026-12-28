# 文書の目次

English: [README.md](README.md)

どの文書も英語（`<名前>.md`）と日本語（`<名前>.ja.md`）があります。

## 使う人向け（この順に読む）

| 文書 | 内容 |
|---|---|
| [getting-started.ja.md](getting-started.ja.md) | ビルド・設定・起動、画面と主なキー、よくあるトラブル |
| [configuration.ja.md](configuration.ja.md) | 設定ファイル（accounts.toml・imapprovider.toml）の全キー、環境変数、ファイルの場所 |
| [rules.ja.md](rules.ja.md) | 自動振り分けの規則（rules.toml）の書き方と、どこで当てるか |
| [spam.ja.md](spam.ja.md) | 手元の迷惑メールのフィルタ（spam.toml）の使い方としくみ |
| [keys.ja.md](keys.ja.md) | 全キーと ESC x のコマンド |
| [imapprovider.ja.md](imapprovider.ja.md) | IMAP Provider（POP3 で受信するときに使う）のしくみ・対応コマンド・キャッシュ |
| [../SECURITY.md](../SECURITY.md) | 秘密情報の扱いと脆弱性の連絡 |

設定のテンプレート：[../contrib/config/](../contrib/config/)（`accounts.toml.ja`・`accounts.toml.en`・`imapprovider.toml.ja`・`imapprovider.toml.en`）。
systemd のユーザーサービスの例：[../contrib/systemd/](../contrib/systemd/)。

## 開発する人向け

| 文書 | 内容 |
|---|---|
| [development.ja.md](development.ja.md) | モジュール、ビルド、テスト、文書とテストの照合、文書の決まり |
| [mailcore-design.ja.md](mailcore-design.ja.md) | mailcore の設計の記録（識別子・層・イベント） |
| [imapclient-core.ja.md](imapclient-core.ja.md) | IMAP クライアント（backend/imapclient）・Core（mailcore/core）・account |
| [leaf.ja.md](leaf.ja.md) | ge のメールの窓（leaf/）の作りと動き |
| [pop3-smtp.ja.md](pop3-smtp.ja.md) | POP3 の受信と SMTP の送信 |
| [thunderbird.ja.md](thunderbird.ja.md) | Thunderbird のメールを Maildir に変換する（tb2maildir） |
| [../verify/](../verify/) | Dovecot との互換性の検証環境（日本語のみ） |
