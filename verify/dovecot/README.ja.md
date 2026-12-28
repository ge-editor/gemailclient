# Dovecot 検証環境（gemailclient 計画 ステップ 1）

English: [README.md](README.md)

開発マシンのシステム Dovecot 2.3.19.1（`/usr/sbin/dovecot`）を使い、**ユーザー権限で動く別インスタンス**を
このディレクトリだけで起動する。`/etc/dovecot` とシステムの dovecot サービスには一切触れない。

- 待受: `127.0.0.1:10143`（IMAP のみ、平文、SSL なし）
- テストユーザー: `testuser` / パスワード `testpass`（`users.passwd`、PLAIN）
- メール保存先: `verify/dovecot/Maildir`（Maildir++、既定 LAYOUT、区切り文字 `.`）
- base_dir=`run/` state_dir=`state/` ログ=`log/`
- 内部ユーザー・ログインユーザーとも、setup.sh を実行した利用者（`$USER`）

> `dovecot.conf` と `users.passwd` は、このディレクトリの絶対パスと実行ユーザー名を含むので
> コミットしない。テンプレート `dovecot.conf.in`・`users.passwd.in` から `./setup.sh` で生成する
> （`@DIR@` `@USER@` `@GROUP@` `@UID@` `@GID@` を置き換える）。設定を変えるときはテンプレートを編集する。

## ファイル

| ファイル | 内容 |
|---|---|
| `dovecot.conf.in` | 専用設定のテンプレート（`/etc/dovecot` を読まない単独ファイル） |
| `users.passwd.in` | passwd-file（passdb/userdb 兼用）のテンプレート。テストユーザー 1 名 |
| `setup.sh` | テンプレートから `dovecot.conf`・`users.passwd` を生成し、`run/ state/ log/ Maildir/` を作る |
| `mail/*.eml` | 投入用テストメール 4 通（`04-iso2022jp.eml` は件名・差出人・本文とも ISO-2022-JP） |
| `imap-session.py` | IMAP を生ソケットで 1 行ずつ送って応答を記録するスクリプト（手打ちの代わり） |
| `imap-session.log` | 上記の実行結果（生の IMAP 対話）。各自の実行で作るもので、リポジトリには入れない（`.gitignore`） |
| `.gitignore` | `run/ state/ log/ Maildir/` と生成した `dovecot.conf`・`users.passwd`、`imap-session.log` を除外 |

## 起動・停止

`/usr/sbin` は PATH に入っていないのでフルパスで呼ぶ。`doveadm` は `/usr/bin` にある。

```bash
cd verify/dovecot                                 # リポジトリのルートから
./setup.sh                                       # 設定の生成（初回とテンプレート変更後）
/usr/sbin/dovecot -c "$PWD/dovecot.conf" -n      # 設定確認
/usr/sbin/dovecot -c "$PWD/dovecot.conf"         # 起動（デーモン化）
/usr/sbin/dovecot -c "$PWD/dovecot.conf" stop    # 停止
```

`doveadm` も同じ設定を指定する（`run/` 内のソケットに繋がる）:

```bash
C="-c $PWD/dovecot.conf"
doveadm $C user testuser
doveadm $C auth test testuser testpass
doveadm $C mailbox list -u testuser -s
doveadm $C fetch -u testuser 'uid flags hdr.subject' mailbox INBOX
```

システムの dovecot（`/usr/sbin/dovecot -F`、別 PID）とは base_dir・ポートが別なので同時に動く。
`state/instances` にこのインスタンス（`instance_name = gemail-verify`）が登録される。

## テストデータの作り直し

```bash
/usr/sbin/dovecot -c "$PWD/dovecot.conf" stop
rm -rf Maildir && mkdir Maildir
/usr/sbin/dovecot -c "$PWD/dovecot.conf"
C="-c $PWD/dovecot.conf"
for f in mail/*.eml; do doveadm $C save -u testuser -m INBOX < "$f"; done
doveadm $C mailbox create -u testuser -s Archive
python3 imap-session.py | tr -d '\r' > imap-session.log
```

※ 下の観察結果は、最初の投入をいったん `doveadm expunge` してから入れ直したため INBOX の UID が 5〜8 から始まっている
（UID は再利用されないことの確認にもなった）。上の手順で作り直すと UID は 1〜4 になる。

※ `imap-session.py` は当初 UID 5〜8 を直書きしていたため、ステップ 2 で UID 1〜4 用に直した。
現在の `Maildir/` と `imap-session.log` はステップ 2（`../gomaildir`）の検証で上書きされている。
下の観察結果は最初の実行（UID 5〜8）のもの。

## 動作確認の結果（2026-12-17）

すべて成功。ログ（`log/dovecot.log`）にエラー・警告なし。

1. `dovecot -c` で起動 → `127.0.0.1:10143` で LISTEN、`doveadm -c` で user / auth test / mailbox / fetch / save / expunge が動作。
2. `doveadm save` で 4 通投入、`doveadm mailbox create -s Archive` で作成と購読。
3. IMAP（`imap-session.log` 参照）:
   - LOGIN（PLAIN 平文）成功。CAPABILITY に `UIDPLUS MOVE CONDSTORE QRESYNC IDLE` などがあり、`SPECIAL-USE` は無い。
   - LIST → `Archive`, `INBOX`（区切り `.`）。LSUB → `Archive`（`-s` で作った時点で購読済み。INBOX は購読一覧に出ない）。
   - 既読化 `UID STORE 5 +FLAGS (\Seen)`、フラグ `UID STORE 6 +FLAGS (\Flagged)`、
     キーワード `UID STORE 8 +FLAGS (\Seen $Important gemail_todo)` → 未知のキーワードは自動で FLAGS/PERMANENTFLAGS に追加された。
   - 移動 `UID MOVE 7 Archive` → `COPYUID 1797505649 7 1`（Archive 側 UID 1）。
   - 削除 `UID STORE 6 +FLAGS (\Deleted)` → `EXPUNGE`。
   - 最終状態: INBOX = UID 5（\Seen）, UID 8（\Seen $Important gemail_todo）、Archive = UID 1（未読）。
4. curl でも確認: `curl imap://127.0.0.1:10143/ --user testuser:testpass`（LIST）、
   `-X 'UID SEARCH ALL'`、`imap://.../INBOX;UID=8`（本文取得。ISO-2022-JP の ESC シーケンスがそのまま 7bit で返る）。

### ISO-2022-JP メール

```
From: =?iso-2022-jp?b?GyRCOzNFREJATzobKEI=?= <yamada@example.jp>      (山田太郎)
Subject: =?iso-2022-jp?b?GyRCRnxLXDhsN29MPiROJUYlOSVIGyhC?=         (日本語件名のテスト)
Content-Type: text/plain; charset="iso-2022-jp"
Content-Transfer-Encoding: 7bit
```

Dovecot はヘッダをデコードせずそのまま返す（デコードはクライアントの仕事）。

## Maildir の観察結果（停止後の状態）

```
Maildir/
├── cur/
│   ├── 1797505656.M148636P20589.host1,S=255,W=265:2,S      UID 5  \Seen
│   └── 1797505656.M219592P20592.host1,S=369,W=379:2,Sab    UID 8  \Seen + keyword 0,1
├── new/                     （空。doveadm save 直後は 4 通ともここにあった。IMAP SELECT で cur/ へ移動）
├── tmp/
├── .Archive/                サブフォルダ（Maildir++ なので先頭ドット + 区切り「.」）
│   ├── cur/1797505656.M193276P20591.host1,S=255,W=265:2,    UID 1  フラグなし（移動後もファイル名の基本部は同じ）
│   ├── new/  tmp/
│   ├── maildirfolder                 0 バイト（サブフォルダの目印。INBOX 直下には無い）
│   ├── dovecot-uidlist               97 B
│   ├── dovecot.index.log             676 B（バイナリ）
│   └── dovecot.index.cache           876 B（バイナリ）
├── dovecot-uidlist                   143 B
├── dovecot-keywords                  27 B
├── subscriptions                     13 B
├── dovecot-uidvalidity               8 B
├── dovecot-uidvalidity.6b23c271      0 B
├── dovecot.index.log                 3340 B（バイナリ）
├── dovecot.index.cache               2356 B（バイナリ）
├── dovecot.list.index.log            1232 B（バイナリ、メールボックス一覧のインデックス）
└── dovecot.mailbox.log               24 B（バイナリ、削除・改名の記録）
```

`dovecot.index`（本体）はまだ作られていない。この規模では変更がすべて `dovecot.index.log`（トランザクションログ）に
積まれるだけで、ログが大きくなったときに初めて `dovecot.index` に書き出される。

### ファイル名

`<時刻>.M<マイクロ秒>P<PID>.<ホスト名>,S=<バイト数>,W=<CRLF換算サイズ>:2,<フラグ>`

- `S=` は実ファイルサイズ（LF 改行）、`W=` は CRLF 換算サイズ（= IMAP の RFC822.SIZE）。
- `:2,` の後ろがフラグ。標準フラグは大文字のアルファベット順: `D`(Draft) `F`(Flagged) `P`(Passed) `R`(Answered) `S`(Seen) `T`(Deleted)。
- キーワードは小文字 `a`〜`z`。`dovecot-keywords` の番号 0→`a`, 1→`b`…。
- `new/` のファイルには `:2,` が付かない。`\Recent` はファイル名に現れない（インデックス側の状態）。
- `\Deleted`+EXPUNGE したファイルは即削除（ゴミ箱には行かない）。
- フォルダ移動ではファイル名の基本部（`1797505656.M193276P20591.host1`）は変わらず、UID は移動先で新しく振られる。

### dovecot-uidlist（INBOX）

```
3 V1797505648 N9 Gfcacd52370c2236b4a50000064f7c8a2
5 :1797505656.M148636P20589.host1,S=255,W=265
8 :1797505656.M219592P20592.host1,S=369,W=379
```

- 1 行目: バージョン 3、`V`=UIDVALIDITY、`N`=次の UID、`G`=メールボックス GUID。
- 以降: `UID :ファイル名の基本部`（フラグ部 `:2,…` は含まない）。

`.Archive/dovecot-uidlist`:

```
3 V1797505649 N1 G9e97142a70c2236b4e50000064f7c8a2
1 :1797505656.M193276P20591.host1,S=255,W=265
```

※ ここでは `N1` のままだが IMAP の UIDNEXT は 2。uidlist のヘッダは必ずしも最新ではなく、正はインデックス側。
（クライアントが Maildir を直接読む場合は `N` を信用せず、最大 UID + 1 以上とみなす必要がある。）

### dovecot-keywords

```
0 $Important
1 gemail_todo
```

### subscriptions

```
V<TAB>2
<空行>
Archive
```

1 行目がバージョン、空行の後に購読フォルダ名が 1 行ずつ。

### dovecot-uidvalidity

中身は `6b23c271`（16 進、= 1797505649。最後に割り当てた UIDVALIDITY）。同名の拡張子付き空ファイル
`dovecot-uidvalidity.6b23c271` も作られる。

## うまくいかなかった点・注意

- 最初の設定で `service stats { unix_listener ... { user = $USER` のように 1 行に `{` と設定を続けたら
  `Garbage after '{'` で弾かれた。Dovecot の設定は `{` の後で改行が必要。
- 最初の ISO-2022-JP メールは Python の書き方を誤り、From が UTF-8 の encoded-word になってしまったため作り直した
  （INBOX の UID が 5 から始まっているのはこのため）。
- `doveadm -c` 実行時に Pigeonhole（managesieve）の capability 表示が出るが、protocols は imap のみなので無害。
