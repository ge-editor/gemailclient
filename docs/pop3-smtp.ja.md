# POP3 受信（pop3/）と SMTP 送信（smtp/）

English: [pop3-smtp.md](pop3-smtp.md)

開発者向けの文書。設定の書き方は [configuration.ja.md](configuration.ja.md)。

- pop3/ は Provider のプロセスで動き、取得したメールを Maildir の INBOX（new/）に配送する。
  ge は Provider の IMAP で新着を見る。
- smtp/ は ge のプロセスで動く mailcore.Sender の実装。送信済みメールは mailcore.Backend の
  APPEND（IMAP）で保存する。

テストはすべて 127.0.0.1 の模擬サーバーで行い、実在のサーバーには接続しない。

## ライブラリの選定

### POP3：自前の最小限のクライアント（pop3/client.go、約 300 行）

| 候補 | 状況 |
|---|---|
| github.com/knadh/go-pop3 v1.0.2（2026-03、MIT） | POP3S はあるが **STLS が無い**、APOP が無い、RETR をメモリに全部読む（RetrRaw は bytes.Buffer）、context・タイムアウトが無い |
| 自前（net + bufio） | RFC 1939 の必要部分だけ。STLS・APOP・UIDL・RETR のストリーム化・1 行ごとの期限を入れられる |

POP3 は行単位の単純なプロトコルで、必要なコマンドは USER / PASS / APOP / CAPA / STLS / UIDL /
LIST / RETR / DELE / QUIT だけ。外部ライブラリで足りない部分（STLS、ストリーム化）を補うより
自前の方が小さく、取得と削除の順序の制御もしやすいので自前にした。

### SMTP：github.com/emersion/go-smtp v0.26.0（2026-11、MIT）＋ go-sasl

| 項目 | go-smtp | net/smtp（標準） |
|---|---|---|
| 保守 | 継続して更新 | 凍結（"frozen"、新機能を入れない） |
| SMTPS（暗黙の TLS） | NewClient(tls.Client(...)) / DialTLS | 自分で tls.Dial して NewClient |
| STARTTLS | NewClientStartTLS（EHLO・STARTTLS・再 EHLO まで） | StartTLS |
| AUTH | go-sasl：PLAIN、LOGIN、OAUTHBEARER など | PLAIN と CRAM-MD5 のみ（**LOGIN が無い**） |
| DATA の結果 | DataCommand.Close が *SMTPError（サーバーの拒否）とそれ以外（通信の失敗）を区別できる | 区別しにくい |
| テスト用サーバー | 同じモジュールに server がある | 無い |

AUTH LOGIN が必要（仕様）、DATA 後の「拒否」と「届いたか不明」を区別したい（送信状態の管理）、
模擬サーバーを同じライブラリで書ける、の 3 点で go-smtp にした。go-imap と同じ作者で、
go-sasl・go-message を共有する。

### メッセージの組み立て：github.com/emersion/go-message v0.18.2（既に IMAP で使用）

multipart の組み立てと base64 / quoted-printable は go-message に任せ、次の 2 点だけ自前にした。

- 件名の RFC 2047：1 つの encoded-word を短くして空白でつなぐ（go-message のままだと 1 行が
  76 桁を超えて折り返されない）。
- 添付のファイル名：go-message の SetFilename は RFC 2047 にするので、Content-Disposition は
  標準ライブラリの mime.FormatMediaType で RFC 2231（`filename*=utf-8''...`）にし、古いメーラー
  向けに Content-Type の name にも RFC 2047 で入れる。

## POP3

### 設定（imapprovider の設定ファイル）

`[[pop3]]` のキーは [configuration.ja.md](configuration.ja.md) の 2.4、テンプレートは
[contrib/config/imapprovider.toml.ja](../contrib/config/imapprovider.toml.ja)。パスワードは `password_file` か `password_env`
（`password` の平文も書けるが勧めない）。`ca_file` で CA を足せるが、証明書の検証を切る設定は無い。

### 重複も消失も起こさない順序

UIDL と Maildir のキー（ファイル名の Base）の対応表を、アカウントごとに
`<Maildir>/gemail-pop3/<name>.json` に置く（"." で始めないので Maildir++ のフォルダには
見えない）。書き込みは一時ファイル → fsync → rename → ディレクトリの fsync で原子的。
同じアカウントの取得は flock で 1 つずつ。

1 回の取得：

1. 前回の途中を直す（下の表）。
2. 接続・認証・UIDL。サーバーに無くなった UIDL の行を対応表から消す。
3. 対応表に無い UIDL を 1 通ずつ：
   1. RETR を `tmp/gemail-pop3.<アカウントと UIDL のハッシュ>` に流し込んで fsync
   2. 配送先の Base を決め、ヘッダに振り分けの規則（[rules.ja.md](rules.ja.md)）を当てて行き先・フラグ・キーワードを決め
      （行き先が決まらなければ迷惑メールのフィルタで調べる。[spam.ja.md](spam.ja.md)）、
      対応表に `delivering` で書く（行き先なども記録する）
   3. tmp/ から行き先（規則に合わなければ INBOX）の `new/<Base>`（フラグがあれば `cur/<Base>:2,<フラグ>`）に rename、
      fsync、UID を割り当て、キーワードを付ける
   4. 対応表を `delivered` にする
4. 削除の条件に合う `delivered` のメールだけ DELE（すべての配送の後）、QUIT で確定する。

| 止まった所 | 次の取得 | 結果 |
|---|---|---|
| RETR の途中（接続が切れた） | tmp を消してある。対応表に無いので取り直す | 重複なし・消失なし |
| 3-2 の前 | 対応表に無いので取り直す（tmp は同じ名前で上書き） | 同上 |
| 3-2 と 3-3 の間 | `delivering` で tmp/ に残っている → new/ に移して `delivered` | 同上 |
| 3-3 と 3-4 の間 | `delivering` で new/ か cur/ に Base がある → `delivered` に | 同上 |
| DELE の後、QUIT の前 | POP3 では QUIT しないと DELE は無効。次回また DELE する | 同上 |

対応表のサーバー名・利用者名が設定と違うときは取得しない（別のサーバーの対応表で
取りこぼしや誤った DELE をしないため）。

### UIDL の無いサーバー

重複を防ぐ手がかりが無いので、`delete = "immediately"` のときだけ扱う（それ以外はエラーで
取得しない）。全部取って配送し、配送できたものを DELE して QUIT する。QUIT の前に切れると
次回同じメールをもう一度取る（重複はありうるが消失はしない）。

### サーバー側の削除

- `never`：消さない（既定）。
- `immediately`：保存と対応表の書き込みが済んだら同じセッションで消す。
- `after_days`：対応表の取得時刻から N 日たったら消す（毎回の取得で判定）。

## SMTP

### 送信ジョブ

```
Submit → queued → sending → sent（SMTP が受理）→ saved（送信済みに保存して完了）
                         ↘ failed（受理されなかったことが確か）       Retry で再送
                         ↘ unknown（DATA の終わりの後で切れた等）     Retry(force) のときだけ再送
                 sent → save_failed（保存に失敗）                    Retry で保存だけ再試行
```

- ジョブは `StateDir/<ID>/job.json`（状態）と `message.eml`（送るバイト列）。job.json は原子的に
  書く。再送でも同じ message.eml を使い、送信済みには、それに
  Bcc ヘッダ（job.json の `bcc_header`）を足した写しを保存する。saved になったら message.eml を消し、
  job.json は二重送信の防止のために残す。
- ジョブの ID は、下書きの ID があればそれから、無ければ下書きの内容から作る（SHA-256）。
  Message-ID ヘッダも ID から作る。同じ ID のジョブがあれば Submit は新しく作らない
  （送信ボタンの二度押し、完了後の再送信、再起動後の再送信のどれでも送らない）。
- 状態は接続の前に `sending` を書く。DATA の終わり（"."）への応答が *SMTPError なら failed、
  通信の失敗（応答が読めない）なら unknown。それより前の失敗（接続・TLS・認証・MAIL・RCPT・
  DATA 中の書き込み）は failed（"." を送っていないので受理されない）。
- 起動時に `sending` のまま残っていたジョブは `unknown` にする（自動で再送しない）。
  `queued` は送り、`sent` は保存だけ行う。
- SMTP が受理したら下書きを消す（Config.DeleteDraft）。
- 送信済み保存は `SentSaver`。`BackendSentSaver` が mailcore.Backend.Append で `\Seen` を付けて
  APPEND する（APPENDUID から MessageID を作る関数は Core が渡す）。
- Cancel は送っていないジョブ（queued / failed / unknown）だけ。

### メッセージ

- From / To / Cc / Reply-To。Bcc は送るメッセージのヘッダに書かずエンベロープの宛先にだけ入れ、送信済みの写しにだけ書く。宛先は重複を除く。
- 重要度（`Importance`・`Priority`・`X-Priority`）と開封通知の要求（`Disposition-Notification-To`）は、下書きにあるときだけ書く。
- 件名・名前は RFC 2047。本文は text/plain。文字コードは UTF-8（ASCII だけなら quoted-printable、それ以外は
  base64）か、アカウントの `send_charset = "iso-2022-jp"` なら ISO-2022-JP（7bit。表せない文字があればそのメールだけ
  UTF-8）。改行は CRLF。
- 添付は multipart/mixed。種類は拡張子から（不明なら application/octet-stream）。
- ヘッダに入るすべての値（件名、名前、アドレス、添付の名前と種類、Message-ID）に CR・LF・NUL が
  あれば `ErrHeaderInjection` で拒否し、ジョブを作らない。アドレスは net/mail で検証する。

## テスト

```bash
go test -race ./pop3 ./smtp ./imapprovider
```

- pop3（internal/mockpop3 の模擬サーバー）：重複取得なし（再起動後も）、ISO-2022-JP を
  バイト列のまま保存（W= は CRLF の大きさ）、DELE の時点で Maildir と対応表に入っていること、
  コマンドの順序（RETR の後に DELE、最後に QUIT）、サーバーから消えた UIDL の掃除、N 日後の削除、
  RETR の途中で切断 → 部分ファイルを残さず再開、クラッシュ 2 種（rename 前・後）からの回復、
  UIDL の無いサーバー、POP3S・STLS・APOP、信頼できない証明書の拒否、STLS が無いときに平文で
  認証しないこと、パスワードの環境変数・ファイル、対応表の持ち主の不一致。
- smtp（go-smtp の server で作った模擬サーバー）：宛先と Bcc の除去、日本語の件名・名前・添付の
  ファイル名（読み戻して確認、ヘッダは 7 ビットで 78 桁以内）、ヘッダインジェクションの拒否
  （Submit もジョブを作らない）、送信と保存のバイト列の一致、状態の遷移、二重送信の防止
  （二度押し・完了後・再起動後）、保存失敗で再送しないこと、unknown を自動で再送しない
  （再起動後も）こと、sending で止まったら unknown、拒否からの Retry、STARTTLS・SMTPS・
  AUTH PLAIN / LOGIN、信頼できない証明書・パスワード違いで failed。
- imapprovider：模擬 POP3 サーバーから取得したメールが、IDLE 中の IMAP 接続に EXISTS で届き、
  ISO-2022-JP の件名と本文が IMAP で読めること、再取得で増えないこと。

## 残課題

- POP3：
  - 取得を早めるための並列化はしない（1 アカウント 1 接続で順に）。巨大なメールボックスの初回は
    1 通ごとに対応表を 2 回書くので遅い。
  - SASL（AUTH）や OAuth2 は未対応（USER/PASS と APOP だけ）。
  - 手動取得は SIGUSR1 だけ（IMAP 経由や CLI のサブコマンドからは無い）。
  - 取得結果やエラーは Provider のログにだけ出る（ge に知らせる手段は未定）。
- SMTP：
  - 転送で元メールのパートをそのまま付ける（DraftAttachment.FromMessage）は未対応（ErrUnsupported）。
    gemail の作成の窓は、元メールの添付を状態ディレクトリの一時ファイルに取り出して普通の添付として付ける。
  - In-Reply-To / References は Composer（`mailcore/compose`）が元メールのヘッダから下書きに入れる。
  - 本文は text/plain だけ（HTML 本文・format=flowed は無い）。ISO-2022-JP での送信はアカウントの `send_charset` で選べる。
  - EHLO の名前は go-smtp の既定の "localhost"。
  - ジョブの記録（saved）は消さない。古いものを消す仕組みが要る。
