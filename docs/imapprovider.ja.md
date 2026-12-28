# IMAP Provider（imapprovider/、cmd/imapprovider/）

English: [imapprovider.md](imapprovider.md)

Maildir を IMAP で提供する別プロセス（方式 A）。ge は常に IMAP で接続する（backend/imapclient）。

- Maildir ごとに 1 つの Provider だけが書く。Dovecot とは同時に動かさない（どちらか一方）。
- 複数の IMAP クライアント（ge の複数のウィンドウ、他のメーラー）が同時に接続してよい。
- UID・キーワード・フォルダ・購読は maildir パッケージ（Dovecot 互換）で読み書きするので、
  Provider を止めれば同じ Maildir をそのまま Dovecot で開ける（結合テストで確認済み）。
- MAILBOXID（RFC 8474）は dovecot-uidlist のメールボックス GUID（maildir.Store.GUID）。
  Dovecot の `doveadm mailbox status guid` と同じ値（結合テストで確認済み）。

## IMAP サーバーライブラリの選定

**採用：github.com/emersion/go-imap/v2 v2.0.0-beta.10 の imapserver**（2026-12-11 公開、MIT）。
ただし OBJECTID を足すため、ge-editor/go-imap にフォークしてパッチを当て、go.mod の `replace` で使う
（下の「go-imap のフォーク」）。

調べたこと：

| 項目 | go-imap v2 imapserver | go-imap v1（v1.2.1、2022-05） |
|---|---|---|
| 保守 | 開発中（beta だが 2024-02 の beta.1 から 2026-12 まで更新が続いている） | 止まっている |
| IMAP4rev1 クライアント互換 | IMAP4rev1 と IMAP4rev2 の両方。Caps で IMAP4rev1 だけにできる | IMAP4rev1 |
| IDLE | 標準（MailboxTracker / SessionTracker で他接続への通知も用意されている） | 拡張パッケージ |
| MOVE / UIDPLUS（APPENDUID・COPYUID） | 標準 | 別の拡張パッケージ |
| NAMESPACE / UNSELECT / ENABLE / LIST-EXTENDED / LIST-STATUS / STATUS=SIZE / SPECIAL-USE | あり | 一部のみ |
| OBJECTID（MAILBOXID） | **無い**（定数 CapObjectID だけ） | 無い |
| クライアント | 同じモジュールに imapclient（ge の backend/imapclient にも使える） | 別 API |

採用理由：

1. IDLE・MOVE・UIDPLUS が標準で、他接続への EXISTS / EXPUNGE / FETCH FLAGS の通知の仕組み
   （MailboxTracker）があり、「複数クライアントの同時接続」をそのまま作れる。
2. ENVELOPE・BODYSTRUCTURE・BODY[...] の切り出しと SEARCH の解析がそろっていて、
   Provider は Maildir の読み書きに集中できる。
3. 同じモジュールの imapclient を ge 側（backend/imapclient）でも使え、パッチ（MAILBOXID の
   読み取り）も共有できる。
4. v1 は保守が止まっている。

beta であること（API が変わりうる）は、版を固定したフォークのコミットを使うことで吸収する。

### go-imap のフォーク

- フォーク：https://github.com/ge-editor/go-imap （公開。本家 emersion/go-imap には PR などは送らない）
- ブランチ：
  - `ge/v2.0.0-beta.10`：v2.0.0-beta.10 のタグから作ったベース
  - `ge/objectid`：パッチ。ベースへの PR は https://github.com/ge-editor/go-imap/pull/1
  - `ge/sort`：`ge/objectid` の上に SORT（imapserver 側）を足したもの（PR はまだ作っていない）
- パッチの中身：
  - STATUS の MAILBOXID 項目（LIST RETURN (STATUS (MAILBOXID)) でも使える）
  - SELECT / EXAMINE の `* OK [MAILBOXID (id)]`
  - CREATE の成功応答の `[MAILBOXID (id)]`
  - CAPABILITY の OBJECTID
  - imapclient が STATUS と SELECT の MAILBOXID を読む
  - imapserver：IDLE 中に接続が切れたとき、Session.Idle の終了を待ってから戻る（-race で見つけた競合）
  - imapserver：SORT / UID SORT（RFC 5256）。`SessionSort` を実装したセッションで使え、Options.Caps に
    SORT があれば広告する。並べるのはセッション（Provider）、サーバーは引数の解析と `* SORT` の応答だけ
- 使い方：ルートと leaf の go.mod で
  `replace github.com/emersion/go-imap/v2 => github.com/ge-editor/go-imap/v2 <疑似バージョン>`。
  フォークの go.mod のモジュール名は github.com/emersion/go-imap/v2 のまま（replace なので import は変えない）。
- 今はブランチ `ge/sort` のコミット（c041caf）を指している。**PR がマージされたら、ベースブランチの
  マージ後のコミットに差し替える**：

  ```bash
  GOWORK=off go mod edit -replace github.com/emersion/go-imap/v2=github.com/ge-editor/go-imap/v2@<コミット>
  GOWORK=off go mod tidy
  (cd leaf && GOWORK=off go mod edit -replace github.com/emersion/go-imap/v2=github.com/ge-editor/go-imap/v2@<コミット> && GOWORK=off go mod tidy)
  ```

- 上流の新しい版を取り込むときは、そのタグからベースブランチ（例 `ge/v2.0.0-beta.11`）を作り、パッチのブランチを
  そこへ載せ直して同じように PR する。

## 構成

```
cmd/imapprovider/main.go   設定を読んで起動。SIGINT/SIGTERM で止まる。hash-password・check-permissions サブコマンド
imapprovider/config.go     設定（TOML）、bcrypt、loopback の判定
imapprovider/provider.go   Provider（imapserver.Server、利用者、定期 Sync）
imapprovider/user.go       利用者ごとの Maildir、メールボックスの一覧・作成・改名・削除・購読
imapprovider/mailbox.go    1 つのメールボックスの共有状態（mutex、キャッシュ、tracker、Sync の差分）
imapprovider/session.go    1 接続（imapserver.Session）。SELECT 以降の各コマンド
imapprovider/message.go    1 通（FETCH、フラグ変換、SEARCH）
imapprovider/cache.go      一覧の情報のキャッシュ（メモリとディスク）
imapprovider/stamp.go      Maildir に変化が無ければ Sync を飛ばす
imapprovider/sort.go       SORT
internal/dovecottest/      Dovecot 結合テスト用の専用インスタンス（maildir と共用）
```

### 並行性と通知

- メールボックスごとに 1 つの `mailbox` を全接続で共有し、操作は `mailbox.mu` で直列にする。
  ロックの順は `user.mu → mailbox.mu`。2 つの `mailbox.mu` を同時に持たない（COPY / MOVE は
  移動元で操作してロックを離してから移動先を Sync する）。
- Maildir の書き込み自体は maildir パッケージが dovecot-uidlist のドットロックで守る。
- 変更は `imapserver.MailboxTracker` に流し、各接続の `SessionTracker` が
  - IDLE 中なら即座に、
  - そうでなければ次のコマンドの後（FETCH / STORE / SEARCH の後は EXPUNGE を保留）
  に EXISTS / EXPUNGE / FETCH (FLAGS) を書く。STORE した接続自身には二重に送らない。
- go-imap の tracker は 1 回の EXISTS で 2 通以上増えると通し番号の変換を誤るので、1 通ずつ知らせる。

### 外部配送の検出（Sync）

- 起動時に全メールボックスを Sync する（未登録のファイルに UID を振り、消えたファイルの行を消す）。
- SELECT 中のメールボックスは `sync_interval`（既定 10 秒）ごとに Sync し、差分（新着・消えたもの・
  フラグの変化）を通知する。POP3 で new/ に入ったメールもここで見つかる。
- それとは別に、各コマンドの後（前回の Sync から 1 秒以上たっていれば）と SELECT / STATUS /
  APPEND / COPY / MOVE の時にも Sync する。
- inotify は使っていない（まずは簡単な定期 Sync）。
- 変化が無ければ Sync を飛ばす（imapprovider/stamp.go）。Maildir の変化は cur/・new/ の中の名前の変化か、
  dovecot-uidlist・dovecot-keywords の書き換え（rename）なので、この 4 つの mtime・大きさ・i-node が前の
  Sync のときと全部同じなら読み直さない（STATUS は前の数を返す）。mtime の粒度が粗いことがあるので、
  印の mtime が印を取った時刻より 2 秒以上前のときだけ信用し、新しいうちは毎回読み直す。
  時計のずれたネットワークのファイルシステムは考えていない。

### 一覧の情報のキャッシュ（imapprovider/cache.go）

- メールのファイルは中身が変わらないので、ファイル名の Base（`:` の前）をキーに、1 通ごとの
  ENVELOPE・BODYSTRUCTURE・RFC822.SIZE（CRLF での大きさ）・INTERNALDATE・ヘッダ（`Received`・
  `DKIM-Signature`・`ARC-*` など大きくて一覧で使わないフィールドを除いたもの）を覚える。
- 1 通目の FETCH（ENVELOPE / BODYSTRUCTURE / W= の無いメールの RFC822.SIZE / キャッシュのヘッダで
  足りる `BODY.PEEK[HEADER.FIELDS (...)]`）でファイルを丸ごと読んで作り、以後はファイルを読まない。
  SEARCH の日付・大きさ・ヘッダの条件（除いたフィールドを除く）もキャッシュを使う。本文（BODY[TEXT] など）、
  除いたフィールド、HEADER.FIELDS.NOT、範囲指定のある部分はファイルから読む。
- メモリ：Provider 全体で上限つきの LRU（`cache_entries`、既定 20000 件）。
- ディスク：`<cache_dir>/<利用者>/<メールボックス>.cache`（ディレクトリ 0700、ファイル 0600）。名前は URL の
  %XX の形にし、255 バイトを超えるときは頭だけを残して名前全体の SHA-256 を付ける。1 行目が
  見出し（形式の名前・版・UIDVALIDITY）、2 行目からが「Base<TAB>JSON」の 1 通 1 行で、足すときは末尾に
  書き足す。開くときは各行の位置だけを読み、使うときにその行を読む。
  - 版や UIDVALIDITY が違う・見出しが壊れている・途中の行が壊れているときは、捨てて作り直す。
    末尾の書きかけの行（書いている途中で止まった）は切り捨てる。
  - 消えたメールの行は無効にし、無効な行が多くなったら（1000 行より多く、かつ有効な行より多い）
    一時ファイルに書き直して rename する。DELETE・RENAME したメールボックスのファイルは消す。
  - 書けないときはメモリだけで続ける（ログに出す）。

## 設定

設定ファイル（既定 `~/.config/gemail/imapprovider.toml`）の全キーは [configuration.ja.md](configuration.ja.md) の 2 章、
全キーを書いたテンプレートは [contrib/config/imapprovider.toml.ja](../contrib/config/imapprovider.toml.ja)。

- 平文（TLS なし）の待受は 127.0.0.0/8・::1・localhost だけ許す。それ以外のアドレスは起動しない。
- loopback 以外で STARTTLS のときは、STARTTLS するまで LOGIN / AUTHENTICATE を受け付けない。
- パスワードは bcrypt のハッシュだけを書く。知らない利用者でも同じ時間をかけて失敗させる。
- `debug = true` で IMAP の送受信をログに出す（パスワードも出るので普段は使わない）。
- `cache_dir` の既定は `$XDG_STATE_HOME/imapprovider/cache`（無ければ `~/.local/state/imapprovider/cache`）。
  既定を決めるのは cmd/imapprovider で、ライブラリとして使うときに空ならディスクには置かない。

```bash
go build -o bin/imapprovider ./cmd/imapprovider
read -rs PW && printf '%s\n' "$PW" | bin/imapprovider hash-password; unset PW
bin/imapprovider -config ~/.config/gemail/imapprovider.toml
```

### 権限の確認（check-permissions）

起動のときに、設定ファイルとそのディレクトリ、TLS の鍵、POP3 の `password_file`、各利用者の Maildir の
ルート（ディレクトリだけ。中のメールのファイルは見ない・変えない）、POP3 の対応表（`<Maildir>/gemail-pop3/`
の下すべて）に、グループ・ほかの利用者の権限が無いかを確かめ、あればログに `warning: N files or
directories are readable by others` を出す（起動は止めない）。

```bash
bin/imapprovider check-permissions            # 一覧を出す（緩いものがあれば終了コード 1）
bin/imapprovider check-permissions --fix      # グループ・ほかの利用者の権限を外す（ファイル 0600、ディレクトリ 0700）
```

`-config` で設定ファイルを変えられる。シンボリックリンク（リンクの先は変えない）とほかの利用者のものは
直さずに一覧に出す。Maildir の中のメールのファイルは、Maildir のルートを 0700 にすればほかの利用者は
たどれないので変えない。gemail 側の設定・状態は gemail の `ESC x mail-fix-permissions` で直す。

## 対応しているコマンド

CAPABILITY、NOOP、LOGOUT、LOGIN、AUTHENTICATE PLAIN、STARTTLS（設定時）、ENABLE、NAMESPACE、
LIST / LSUB（LIST-EXTENDED、RETURN (STATUS / SUBSCRIBED / CHILDREN / SPECIAL-USE)）、
CREATE / DELETE / RENAME / SUBSCRIBE / UNSUBSCRIBE、STATUS（MESSAGES、UIDNEXT、UIDVALIDITY、UNSEEN、
DELETED、SIZE、RECENT（常に 0）、MAILBOXID）、SELECT / EXAMINE（MAILBOXID）、
FETCH（FLAGS、UID、RFC822.SIZE、INTERNALDATE、ENVELOPE、BODYSTRUCTURE、BODY[...]、BODY.PEEK[...]）、STORE、SEARCH（UID、通し番号、フラグ、キーワード、日付、SENT*、LARGER / SMALLER、
HEADER / FROM / TO / SUBJECT…、TEXT、BODY、NOT、OR、$）、COPY / MOVE（COPYUID）、EXPUNGE /
UID EXPUNGE、APPEND（APPENDUID、フラグ・キーワード・日時）、IDLE、CLOSE / UNSELECT、
SORT / UID SORT（ARRIVAL、DATE、FROM、TO、CC、SUBJECT、SIZE、REVERSE、検索の条件つき）。

補足：

- 名前は IMAP では修正 UTF-7、Provider の中とディスク上は maildir パッケージに任せる
  （ディスク上も修正 UTF-7）。階層の区切りは `.`（Dovecot の Maildir++ と同じ）。
- `Drafts` `Sent` `Trash` `Junk` `Archive` という名前には SPECIAL-USE の属性を付ける。
- RENAME は子のメールボックスと購読も一緒に付け替える。MAILBOXID と UIDVALIDITY は変わらない。
- INTERNALDATE はファイルの mtime（Dovecot と同じ）。APPEND の日時は mtime に書く。
- RFC822.SIZE はファイル名の W=（CRLF での大きさ）。無ければ読んで数える。
- ENVELOPE の件名はヘッダの生の値（encoded-word のまま）。名前は UTF-8 の encoded-word で返す。
- SEARCH は件名や本文の charset（ISO-2022-JP など）を解いてから比べる（大文字小文字は区別しない）。
- EXAMINE 中の STORE / EXPUNGE / MOVE は NO、FETCH BODY[] でも \Seen を付けない。
- SORT（imapprovider/sort.go）は一覧の情報のキャッシュから並べる。DATE は Date ヘッダを UTC にしたもの
  （無い・読めなければ受信日時）、FROM・TO・CC は最初のアドレスの @ の前、SUBJECT は Re: / Fwd: などと頭の
  [タグ] を除いて小文字にした件名（mailcore/subject.Base）。同じ値は通し番号の小さい順。専用 Dovecot と
  同じ結果になることを結合テスト（TestDovecotSort）で確かめている。gemail はサーバーに SORT があると、
  日付順・差出人順・件名順・大きさ順でも表示する 1 ページ分だけを取る。

## 未対応と残課題

- CONDSTORE / QRESYNC（MODSEQ）、EMAILID / THREADID（OBJECTID の FETCH 項目）、THREAD、SORT=DISPLAY、
  ESEARCH、MULTIAPPEND、QUOTA、METADATA、NOTIFY、COMPRESS、ID、IMAP4rev2 の広告。
- \Recent は保存しない（常に無し、RECENT は 0）。
- CREATE で親が無い名前（`a.b` で `a` が無い）は `a.b` だけを作る。LIST で `a` は出ない
  （Dovecot は `a` を \NoSelect で出す）。
- INBOX の RENAME（IMAP では中身を移す特別な動作）は未対応。
- 選択中のメールボックスが他の接続で DELETE / RENAME されたときの扱いは最小限
  （DELETE なら以後の操作がエラー、RENAME なら新しい名前で続く）。
- 大きなメールボックスでの性能：変化があったときの Sync は cur/ と new/ を全部読む（3 万通で約 1 秒）。
- go-imap v2 は beta。上流の更新を取り込むときは、フォークにベースブランチを作ってパッチを載せ直す
  （上の「go-imap のフォーク」）。

## テスト

```bash
go test -race ./imapprovider                     # go-imap v2 のクライアントを使った結合テスト
GEMAIL_DOVECOT_IT=1 go test -run 'TestDovecotCompat|TestDovecotSort' -v ./imapprovider
```

- TestBasicCommands：上の各コマンド（日本語フォルダ、ISO-2022-JP の ENVELOPE / BODYSTRUCTURE /
  SEARCH、APPENDUID、COPYUID、EXPUNGE 後に UID を再利用しないこと、RENAME 後の MAILBOXID と購読、
  EXAMINE で書けないこと）。
- TestTwoClientsNotified：2 接続。一方の APPEND / STORE / EXPUNGE / MOVE が、IDLE 中のもう一方に
  EXISTS / FETCH FLAGS / EXPUNGE として届くこと、NOOP でも届くこと、両方から UID が同じこと。
- TestExternalDelivery：Provider を通さず new/ に置いたメールが定期 Sync で IDLE 中の接続に届くこと。
- キャッシュ・Sync の省略・SORT：cache_test.go・stamp_test.go・sort_test.go（壊れたキャッシュの作り直し、
  書きかけの行の切り捨て、作り直しの条件、外からの変更に追いつくこと、各並べ方）。
- TestTemplates：contrib/config のテンプレートが読め、docs/configuration のキーと一致すること。
- TestDovecotCompat（GEMAIL_DOVECOT_IT=1）：Provider で操作して止め、同じ Maildir を専用の Dovecot で
  開いて、LIST・LSUB・STATUS（MESSAGES・UIDNEXT・UIDVALIDITY）・UID ごとのフラグ・大きさ・件名が
  一致すること、MAILBOXID が doveadm の mailbox GUID と一致すること。続けて Dovecot で変更して止め、
  Provider で開き直して一致すること。
