# Thunderbird のメールを Maildir に変換する

`tb2maildir` は、Thunderbird の 1 アカウントのメール（mbox 形式）を、フォルダの階層を保って新しい Maildir に変換します。
元のデータは読むだけで、既存の Maildir には書きません。

```bash
go build -o bin/tb2maildir ./cmd/tb2maildir
bin/tb2maildir -n ~/.thunderbird/<プロファイル>/Mail/<サーバー>                  # 通数の一覧だけ
bin/tb2maildir    ~/.thunderbird/<プロファイル>/Mail/<サーバー> ~/Maildirs/<新しい名前>
```

- 変換の前に Thunderbird を終了してください。そのプロファイルを開いている間は変換しません（`-n` は使えます）。
- `<新しい名前>.partial` に作り、書いた内容を元と照合してから改名します。失敗したときは `.partial` が残るので、消してからやり直します。
- 変換先がすでにあるとき、空き容量が足りないとき、フォルダの名前が重なるときは、何も書きません。

## 変換の内容

| 元 | 変換後 |
|---|---|
| `Inbox` | INBOX（Maildir のルート） |
| `A.sbd/B` | `A.B`（ディレクトリ名は修正 UTF-7） |
| 名前の `.` と `/` | `_`（`.` は Maildir++ の階層の区切りのため） |
| Thunderbird が 8 桁の符号で縮めた名前 | `folderCache.json` の名前と符号が合えば元の名前。合わなければそのまま |
| 既読・返信済み・転送済み・スター | `S`・`R`・`P`・`F` |
| タグ | IMAP のキーワード（`$label1` など） |
| 未読 | `cur/` に置く（新着としては扱わせない） |
| 日付 | いちばん上の `Received`。無ければ `Date`、mbox の区切りの順 |

- 削除済みの印があるメール（フォルダを最適化するまで mbox に残る）は移しません。
- 原文は、Thunderbird が先頭に足した行（`X-Mozilla-Status`・`X-Mozilla-Status2`・`X-Mozilla-Keys`・`X-Account-Key`・`X-UIDL`）だけを除きます。文字コードは変換しません。
- 本文の `>From ` は、引用と区別できないのでそのまま残し、行数を表示します。
- 状態の記録がないメールは未読になります。
- 検索フォルダ、フィルター、アドレス帳は対象外です。Thunderbird の Maildir 形式の保存には対応していません。
