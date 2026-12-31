# キー一覧

メールの各窓のキーです（どの窓でも `?` で同じ一覧が出ます）。窓の移動・分割・閉じる（`C-x o`・`C-x 2`・`C-x 0` など）、
ge 自身の ESC x のコマンド、本文・作成の窓の中の編集キーは ge と同じです。`M-x` は `Alt+x` か `ESC x` です。

この一覧はテストで窓の定義と比べています。キーを変えたら `(cd leaf && GEMAIL_UPDATE_DOCS=1 go test -p 1 ./...)` で
書き直してください。English: [keys.md](keys.md)

## ESC x のコマンド

どの窓でも使えるもの。窓ごとのコマンドは下の各窓の表にある。

<!-- keys:global -->
| コマンド | 内容 |
|---|---|
| `mail` | メールの画面（RootTree "mail"）に切り替える。無ければ作って 3 つの窓を並べる。名前を付ける（mail work）とその名前に切り替える |
| `mail-switch` | メールの名前を切り替える（設定・状態・アドレス帳・画面の組。Tab で補完） |
| `mail-new` | 新しいメールを作る（メールの画面で） |
| `mail-send` | このメールを送信する |
| `mail-save-draft` | 下書きを保存する（ファイルと Drafts） |
| `mail-attach` | ファイルを添付する |
| `mail-discard` | 作成をやめる |
| `mail-insert-group` | アドレス帳のグループ（タグ）の全員を宛先に足す |
| `mail-insert-signature` | 署名を選んで入れる |
| `mail-insert-template` | 定型文を選んで本文に入れる |
| `mail-save-eml` | メール全体の原文を .eml ファイルに保存する（原文のバッファではそのメール） |
| `mail-contacts` | アドレス帳の一覧を出す（引数で絞り込み、#タグ） |
| `mail-contact-edit` | アドレス帳の連絡先（vCard）をエディタで開く。無ければ作る |
| `mail-key-hints` | メールの窓の下端のキー案内行を出す・隠す |
| `mail-reload-config` | accounts.toml を読み直し、変わったアカウントだけを作り直す（誤りがあれば今のまま） |
| `mail-fix-permissions` | 設定・パスワード・状態・アドレス帳のファイルとディレクトリの権限を確かめ、グループ・ほかの利用者の権限を外す |
<!-- /keys:global -->

## 窓ごとのキー

<!-- keys:dir -->
```text
メールボックスの窓 のキー

【メールボックスの操作】
  Enter                       開く
  f                           絞り込み
  + / Right                   開く
  - / Left                    たたむ
  M-n                         新規
  Tab                         購読のみ
  u                           未読ありのみ
  M-c                         再接続
  Insert                      作成
  Delete                      削除
  F2                          改名
  m                           移動
  S                           購読の切り替え
  C-l                         取り直す

【カーソル】
  Down / C-n / j              下へ
  Up / C-p / k                上へ
  PgDn / C-v                  次のページ
  PgUp / M-v                  前のページ
  Home / ESC <                先頭
  End / ESC >                 末尾

【絞り込みの入力中（f で入る）】
  Enter / C-g                 入力を抜ける（絞り込みはそのまま）
  Backspace / C-h             1 文字消す
  C-u                         全部消す（絞り込みの解除）

【その他】
  ?                           全キー
  ESC x mail-reload-config    設定（accounts.toml）を読み直す
  ESC x mail-fix-permissions  設定・状態のファイルの権限を直す
```

ESC x のコマンド（この窓で）

| コマンド | 内容 |
|---|---|
| `mail-dir-refresh` | メールボックスの一覧を取り直す |
| `mail-create-mailbox` | 選んだメールボックスの下にメールボックスを作る |
| `mail-delete-mailbox` | 選んだメールボックスを削除する |
| `mail-rename-mailbox` | 選んだメールボックスの名前を変える |
| `mail-move-mailbox` | 選んだメールボックスを、下のメールボックスごと別の場所へ移す |
| `mail-toggle-subscribe` | 選んだメールボックスの購読を切り替える |
| `mail-toggle-subscribed-only` | 購読しているものだけを表示する／すべて表示する |
| `mail-compose` | 選んだアカウントで新しいメールを作る |
| `mail-connect` | 選んだアカウントに今すぐ接続し直す |
<!-- /keys:dir -->

<!-- keys:list -->
```text
一覧の窓 のキー

【メールの操作】
  Enter                 表示
  Space / C-@           印
  m                     移動
  d                     削除
  f                     絞り込み
  s / C-s               検索

  M-r / ESC r           返信
  M-a / ESC a           全員に返信
  M-f / ESC f           転送
  M-n / ESC n           新規

  u                     既読・未読
  !                     フラグ
  c                     コピー
  o                     ソートの項目
  O                     昇順・降順
  U                     未読だけ
  R                     振り分けを実行（印のもの、無ければこのメールボックスの全部）
  J                     迷惑メールに指定・解除（迷惑メールの中では受信箱に戻す、J の印なら印を外す）
  z / C-_               メールの移動を元に戻す（移動・削除・迷惑メール・振り分け。C-/）
  S                     アカウント全体を検索
  b                     検索を解除
  M-e                   削除済みを消去（expunge）
  C-c C-b               アドレス帳に登録
  C-l                   取り直す

【カーソル】
  Down / C-n / j        下へ
  Up / C-p / k          上へ
  PgDn / C-v            次のページ
  PgUp / M-v            前のページ
  Home / ESC <          先頭
  End / ESC >           末尾

【絞り込みの入力中（f で入る）】
  Enter / C-g           入力を抜けて一覧に戻る（絞り込みはそのまま）
  Backspace / C-h       1 文字消す
  C-u                   全部消す（絞り込みの解除）

【その他】
  ?                     全キー
```

ESC x のコマンド（この窓で）

| コマンド | 内容 |
|---|---|
| `mail-list-refresh` | 一覧を取り直す |
| `mail-delete` | 選んだ（印を付けた）メールを削除する（既定はゴミ箱へ） |
| `mail-toggle-seen` | 既読・未読を切り替える |
| `mail-toggle-flagged` | フラグを切り替える |
| `mail-toggle-mark` | 選んだメールに印を付ける・外す |
| `mail-move` | メールを別のメールボックスに移動する |
| `mail-undo` | 最後にメールを動かした操作（移動・削除・迷惑メールの指定と解除・振り分けの実行）を元に戻す（続けて実行すると、その前の操作） |
| `mail-copy` | メールを別のメールボックスにコピーする |
| `mail-sort` | 並べ方を変える |
| `mail-sort-reverse` | 並び順を逆にする |
| `mail-search` | このメールボックスを検索する |
| `mail-search-account` | アカウントのすべてのメールボックスを検索する |
| `mail-list-back` | 検索結果から元のメールボックスに戻る |
| `mail-compose` | 新しいメールを作る |
| `mail-reply` | 返信する |
| `mail-reply-all` | 全員に返信する |
| `mail-forward` | 転送する |
| `mail-contact-add` | 差出人・宛先をアドレス帳に登録する（タグでグループ分け） |
| `mail-expunge` | 削除の印（\Deleted）が付いたメールを消去する |
| `mail-apply-rules` | 振り分けの規則（rules.toml）を今あるメールに当てる（印があれば印のもの、無ければこのメールボックスの全部。件数と行き先を見せて確かめる） |
| `mail-dedupe` | 重複したメールを、一番先に届いた 1 通を残して削除する（印があれば印のもの、無ければこのメールボックスの全部の中で。件数を見せて確かめる） |
| `mail-dedupe-account` | アカウントのメールボックスを 1 つずつ調べて、それぞれの中の重複したメールを削除する（ゴミ箱と下書きは除く。件数を見せて確かめる） |
| `mail-mark-copies` | 未読のメールのうち、同じメールがゴミ箱やほかのメールボックスに先に届いているものに印を付ける（取り込み直しで戻ったものを探す。動かしはしない） |
| `mail-toggle-junk` | 選んだ（印を付けた）メールを迷惑メールに指定する。迷惑メールのメールボックスの中と、J の印の付いたものは解除する |
| `mail-junk` | 選んだ（印を付けた）メールを迷惑メールに指定して、迷惑メールのメールボックスに移す |
| `mail-not-junk` | 迷惑メールの指定を解除して、受信箱に戻す |
| `mail-spam-train` | 手元の迷惑メールのフィルタに、印のメール（無ければこのメールボックスの全部）を迷惑か正常かを選んで学ばせる |
| `mail-spam-why` | 選んだメールを手元の迷惑メールのフィルタで判定し、点数と効いた語を見せる |
<!-- /keys:list -->

<!-- keys:preview -->
```text
本文の窓 のキー

【メールの操作】
  M-r                   返信
  M-a                   全員に返信
  M-f / C-c C-f         転送
  M-n                   新規
  Space                 半ページ送る
  C-c C-o               添付・URL を開く
  C-c C-s               添付・.eml を保存
  M-t                   HTML・テキスト
  M-h                   全ヘッダ
  C-c C-u               未読にする
  ! / C-c C-t           フラグ
  Delete / C-c C-d      削除
  C-_                   メールの移動を元に戻す（移動・削除・迷惑メール・振り分け。C-/）
  C-c C-v               原文を表示
  C-c C-l               省いた本文も読み込む
  C-c C-b               アドレス帳に登録

【ge のエディタのキー（代表的なもの）】
  C-s                   本文の中を検索
  C-Space               範囲選択の始め
  M-w                   コピー
  C-x o                 ほかの窓へ
  M-u                   マークの一覧（ge）
  M-p                   ファイルを開く（ge のクイックオープン）

【その他】
  C-c ?                 全キー
```

ESC x のコマンド（この窓で）

| コマンド | 内容 |
|---|---|
| `mail-preview-refresh` | メールを取り直す |
| `mail-toggle-headers` | すべてのヘッダを表示する／主なものだけにする |
| `mail-toggle-html` | HTML 本文（テキスト化）と text/plain 本文を切り替える |
| `mail-save-attachment` | 添付ファイルを保存する |
| `mail-mark-unread` | 未読に戻す |
| `mail-toggle-flagged` | フラグを切り替える |
| `mail-delete` | このメールを削除する |
| `mail-undo` | 最後にメールを動かした操作（移動・削除・迷惑メールの指定と解除・振り分けの実行）を元に戻す（続けて実行すると、その前の操作） |
| `mail-reply` | 返信する |
| `mail-reply-all` | 全員に返信する |
| `mail-forward` | 転送する |
| `mail-contact-add` | 差出人・宛先をアドレス帳に登録する（タグでグループ分け） |
| `mail-raw` | メールの原文を表示する（base64 の塊はまとめる） |
| `mail-raw-full` | メールの原文を全部表示する（上限なし、まとめない） |
| `mail-load-all` | 上限で省いた本文も全部読み込む |
<!-- /keys:preview -->

<!-- keys:compose -->
```text
作成の窓 のキー

【メールの操作】
  C-c C-c               送信
  C-x C-s               下書き保存
  C-c C-k               破棄
  C-c C-a               添付
  C-c C-o               添付を開く（Attach: の行。ほかは URL）
  C-c C-s               添付を別の場所に保存（Attach: の行）
  C-c Tab / F3          宛先の補完
  C-c C-r               グループ
  C-c C-w               署名
  C-c C-t               定型文

【ge のエディタのキー（代表的なもの）】
  C-s                   検索
  C-Space               範囲選択の始め
  M-w / C-w             コピー / 切り取り
  C-y                   貼り付け
  C-x i                 クリップボードから貼り付け
  C-_                   元に戻す（C-/）

【その他】
  C-c ?                 全キー
```

ESC x のコマンド（この窓で）

| コマンド | 内容 |
|---|---|
| `mail-send-retry` | 失敗した送信を再試行する |
| `mail-send-force` | 届いたか不明の送信を、二重に届くことを承知で送り直す |
<!-- /keys:compose -->

<!-- keys:contacts -->
```text
アドレス帳の窓 のキー

【連絡先の操作】
  Enter                 編集
  f                     絞り込み
  Space / C-@           印
  m                     メール作成
  M-n                   新規
  d / Delete            削除
  t                     タグ
  c                     アドレスをコピー
  E                     vCard を直接開く
  C-l                   取り直す

【カーソル】
  Down / C-n / j        下へ
  Up / C-p / k          上へ
  PgDn / C-v            次のページ
  PgUp / M-v            前のページ
  Home / ESC <          先頭
  End / ESC >           末尾

【絞り込みの入力中（f で入る）】
  Enter / C-g           入力を抜ける（絞り込みはそのまま）
  Backspace / C-h       1 文字消す
  C-u                   全部消す（絞り込みの解除）

【その他】
  ?                     全キー
```

ESC x のコマンド（この窓で）

| コマンド | 内容 |
|---|---|
| `mail-contacts-refresh` | アドレス帳を読み直す |
| `mail-contact-new` | 新しい連絡先を作る |
| `mail-contact-delete` | 連絡先を削除する |
<!-- /keys:contacts -->

