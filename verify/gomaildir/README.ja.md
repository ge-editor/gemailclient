# go-maildir × Dovecot 互換検証（gemailclient 計画 ステップ 2）

English: [README.md](README.md)

`github.com/emersion/go-maildir` **v0.6.0**（2026-12-17 時点の最新）で `../dovecot/Maildir` を操作し、
Dovecot 2.3.19.1 から正しく見えるかを確かめた。逆に、Dovecot が IMAP で操作した結果を go-maildir で読めるかも確かめた。
Go 1.27.5 を使用。

## ファイル

| ファイル | 内容 |
|---|---|
| `main.go` | 検証プログラム。`dump`、`ops`、`deliver-only` の 3 つのサブコマンドがある |
| `dovecot.go` | go-maildir が扱わない `dovecot-uidlist` と `dovecot-keywords` を、検証に必要な最小限だけ読み書きする |
| `imap.py` | 引数で渡した IMAP コマンドを順に送り、生の応答を表示する（LOGIN と LOGOUT は自動で付く） |
| `logs/1〜7-*.log` | 各手順の出力（公開版には含めない。手順を実行すると作られる） |

```bash
cd verify/gomaildir                         # リポジトリのルートから
go run . dump ../dovecot/Maildir          # uidlist・ファイル・フラグ・キーワードを照合して表示
go run . ops  ../dovecot/Maildir          # 手順 1 の操作（Dovecot を止めてから実行し、初期状態を前提とする）
go run . deliver-only ../dovecot/Maildir  # uidlist を触らずに 1 通ずつ入れる
python3 imap.py 'SELECT INBOX' 'UID FETCH 1:* (UID FLAGS)'
```

## 手順と結果

0. [../dovecot/README.ja.md](../dovecot/README.ja.md) の手順で Maildir を作り直した。INBOX は UID 1〜4（UIDVALIDITY 1797505828）、
   Archive は空（UIDVALIDITY 1797505829）。ここで Dovecot を停止した。
1. go-maildir で次の操作をした（`logs/1-goops.log`）。
   - new/ へ 3 通配送し、UID 5・6・7 を割り当てた。
   - UID 1 を既読、UID 2 をフラグ付き＋返信済みにした。UID 3 に既読と、キーワード gemail_todo・$Important を付けた。
   - UID 5 を new/ から cur/ へ移して既読にした。UID 7 は削除した。
   - UID 4（既読＋$Important）は .Archive へ移動した。
2. Dovecot を起動し、IMAP で見た（`logs/3-imap-after-goops.log`）。**すべて go-maildir 側で行ったとおりに見えた**。
   - INBOX：`MESSAGES 5 RECENT 1 UIDNEXT 8 UIDVALIDITY 1797505828 UNSEEN 2`
     - UID 1 `\Seen`
     - UID 2 `\Answered \Flagged`
     - UID 3 `\Seen gemail_todo $Important`
     - UID 5 `\Seen`
     - UID 6 `\Recent`
   - Archive：`UIDNEXT 2 UIDVALIDITY 1797505829`。UID 1 `\Seen $Important`（ISO-2022-JP のメール。RFC822.SIZE 379 で元と同じ）
   - UIDVALIDITY は変わらず、UID の振り直しもなかった。ログにエラーも出なかった。
   - その後 `doveadm save` で 1 通追加すると **UID 8** になった。go 側で削除した UID 7 は再利用されなかった。
3. 逆方向として、Dovecot の IMAP で次の操作をした（`logs/4-imap-reverse-ops.log`）。
   - フラグの付け外し、新しいキーワード gemail_later の付与、キーワードの除去を行った。
   - UID 3 を Archive へ MOVE した。UID 1 には \Deleted を付けて残し、UID 8 は EXPUNGE した。
   - フォルダ「仕事」と Archive.2026 を作り、Archive.2026 へ COPY した。

   Dovecot を止めて go-maildir で読むと、フラグもキーワードもすべて正しく解釈できた（`logs/5-dump-after-dovecot-ops.log`）。
4. go-maildir だけで new/ と cur/ に 1 通ずつ入れた。uidlist は触っていない。
   その後 Dovecot を起動すると、Dovecot が自分で **UID 9・10** を振った（`logs/6-imap-deliver-only.log`）。
5. 最後に Dovecot インスタンスを停止した。システムの dovecot には触れていない。

## 互換表

| 操作 | go-maildir だけで足りるか | 自前で実装したこと | Dovecot から正しく見えたか |
|---|---|---|---|
| new/ への配送 | ○ `NewDelivery` | uidlist への UID 割り当て（下の注意を参照）。Delivery がキーを返さないので、配送したファイルは new/ の一覧から探した | ○ UID 5・6 として見えた。登録しなくても Dovecot が自分で UID を振った（9・10） |
| cur/ への直接追加 | ○ `Dir.Create(flags)` | 同上 | ○ |
| 既読・フラグ付き・返信済み・下書き・\Deleted | ○ `SetFlags`。S F R D T の大文字がそのまま使える | なし | ○ |
| new/ にある 1 通を既読化 | △ `Unseen()` は new/ の**全件**を cur/ へ移してしまう | `os.Rename(new/KEY, cur/KEY:2,S)` | ○ |
| new/ の一覧取得（移動しない） | ✕ `Messages()` と `Walk()` は cur/ しか見ない | `os.ReadDir(new)` | ― |
| キーワード付与・除去 | △ 小文字のフラグ（a〜z）としては扱える | `dovecot-keywords` の名前と番号の対応、未知のキーワードの追加 | ○ |
| フォルダ間の移動 | △ `MoveTo` はファイル名（キーワード文字を含む）をそのまま持っていく | 移動元の uidlist から消し、移動先で UID を割り当てる。**キーワード文字を移動先の dovecot-keywords の番号に付け替える**（INBOX の `b` が Archive では `a` になった） | ○ |
| 削除 | ○ `Remove`（ただし cur/ のメールのみ） | uidlist から除く。N は戻さない | ○ UID は再利用されなかった |
| コピー | ○ `CopyTo`（新しいキーで作る） | 移動と同じく、UID の割り当てとキーワードの付け替え | 未検証（Dovecot から見た逆方向の COPY は ○） |
| Dovecot のファイルを読む | ○ `Key()` は `,S=..,W=..` を含むベース名で、uidlist のキーと一致する | なし | ― |
| Dovecot が付けたフラグ・キーワードを読む | ○ 小文字もそのまま Flag として返る | キーワード文字を名前に戻す処理 | ○ |
| サブフォルダ（Maildir++） | △ `maildirpp.Split` と `Join` は `.A.B` ⇔ `[A B]` だけを扱う | 一覧の取得、`maildirfolder` の作成、mUTF-7 のデコード | ○ `.Archive`、`.Archive.2026` |
| 日本語のフォルダ名 | ✕ | 修正 UTF-7 への変換（「仕事」はディスク上で `.&TtVOiw-` になる。※ 検証で IMAP から作った `&TtVOyw-` は手入力の誤りで、実際は「仕介」だった。Phase 1 の mutf7 実装で判明） | ― |
| UIDVALIDITY・UIDNEXT・UID | ✕ | uidlist のすべて | ○ 衝突も変化もなかった |
| 購読（subscriptions） | ✕ | 今回は触っていない | ― |
| dovecot.index* | ✕ | 触っていない。Dovecot が自分で再同期した | ○ 問題なし |

## ファイル名形式の違い

| | Dovecot | go-maildir v0.6.0 |
|---|---|---|
| キーの形 | `1797505828.M934211P21444.host1,S=255,W=265` | `1797505954.2215410001d2af31d467a0cc64354e.host1` |
| 中身 | `<秒>.M<マイクロ秒>P<PID>.<ホスト>` に `,S=<実サイズ>,W=<CRLF換算サイズ>` が付く | `<秒>.<PID><カウンタ><乱数16進>.<ホスト>`。S= も W= も付けない |
| フラグ部 | `:2,` の後に大文字をアルファベット順、続けてキーワードの小文字 | 同じ（rune の順に並べ替えるので、大文字が先・小文字が後になる） |
| new/ のファイル | `:2,` を付けない | 同じ（`NewDelivery`） |

- go-maildir のキーには S= も W= も無いが、Dovecot は問題なく扱えた。RFC822.SIZE は Dovecot が本文を読んで計算した（219）。
  ただし、大量のメールでは初回のサイズ計算でファイルを読みに行くことになる。ge 側で書くときに `,S=` と `,W=` を自前で付けるかは要検討。
- go-maildir は既存ファイルの `,S=`、`,W=` をキーの一部として保つので、フラグを変えても消えない。
- Dovecot が go-maildir のファイルを COPY した先は `...host1,W=219` のように W= だけが付いた。
- ホスト名に含まれる `/` と `:` のエスケープ方法は両者で違う（go-maildir は `\057` と `\072`）。この環境のホスト名では関係なかった。

## 自前実装が必要な部分（ge の maildir パッケージに入れるもの）

1. **dovecot-uidlist の読み書き。** UID の割り当て、エントリの削除、ドットロック（`dovecot-uidlist.lock` を O_EXCL で作って書き込み、rename で置き換える）。
2. **dovecot-keywords の管理と、移動・コピー時のキーワード文字の付け替え。**
3. new/ の一覧取得と、1 通だけ cur/ へ移す処理。
4. Maildir++ のフォルダ一覧の取得と作成、修正 UTF-7 の変換。
5. subscriptions の読み書き（今回は未着手）。

## 問題点・注意（重要）

- **uidlist ヘッダの `N` は当てにならない。** Dovecot は新しい行を末尾に追記するだけで、ヘッダを書き直さないことがある。
  最終状態の INBOX はヘッダが `N9` なのに、UID 10 までの行があった。`N` だけを見て割り当てると、**既存の UID 9 と衝突する**。
  検証コードでは `max(N, 最大UID+1)` を使ったので問題なかった。
  ただし、これは今回観察した Dovecot の振る舞いに頼った方法で、仕様として保証されているものではない。
  UIDNEXT の本当の値は `dovecot.index*` 側にある（IMAP の UIDNEXT は uidlist の N より先に進んでいた）。
  **ge が書き込むときは、Dovecot を止めているか、Dovecot と同じロックを取る必要がある。また、`dovecot.index.log` の next_uid も照合するのが安全。** この点は次の検証課題とする。
- **uidlist には、すでに無いメールの行が残る。** MOVE した UID 3 と EXPUNGE した UID 8 の行は、ファイルが無いのに残っていた。
  読む側は「ファイルが無い行は削除済み」として扱う必要がある。
- go-maildir の `MoveTo` はキーワード文字をそのまま持っていく。付け替えないと、移動先で別のキーワードになってしまう。
- go-maildir の Delivery はキーを返さない。配送したファイルを特定するには new/ の差分を見るしかない（検証では一番新しいファイルを採るという割り切りをした）。
- 今回の検証はすべて「Dovecot を止めた状態で ge が書く」形だった。**Dovecot が動いている間の同時書き込みは未検証**（仕様書 9.5 のとおり別の課題）。
- `\Deleted`（T）を付けただけのメールは、EXPUNGE されるまでファイルが残る。go-maildir では `FlagTrashed` という名前になっている。
