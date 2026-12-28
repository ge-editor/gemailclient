# 外部 IMAP 接続（backend/imapclient）・Core（mailcore/core）・account

English: [imapclient-core.md](imapclient-core.md)

開発者向けの文書。設定の書き方は [configuration.ja.md](configuration.ja.md)。

```
Leaf ── mailcore.Core（mailcore/core） ── mailcore.Backend（backend/imapclient） ── IMAP Provider / 外部 IMAP サーバー
                                       └─ smtp.Sender（送信済み保存は Core.Append）
account：設定ファイルから上のすべてを組み立てる
```

方式 A（IMAP Provider）も方式 B（外部サーバー）も、Backend は IMAP クライアント 1 つ。
テストの相手は自前の IMAP Provider と専用 Dovecot（127.0.0.1:10143）だけで、実在のサーバーには接続しない。

## backend/imapclient

go-imap v2 の imapclient（ge-editor/go-imap のフォーク、docs/imapprovider.ja.md）を使う。

| 項目 | 内容 |
|---|---|
| 接続 | IMAPS（`tls`、既定）／STARTTLS（広告が無ければ認証前に失敗）／平文（`none`、loopback のみ）。TLS 1.2 以上、証明書は常に検証（`RootCAs` で CA を足せる。検証を切る設定は無い） |
| 認証 | LOGIN、AUTHENTICATE PLAIN（既定は AUTH=PLAIN があれば PLAIN）、XOAUTH2、OAUTHBEARER。トークンは `TokenSource` から（OAuth のフローは持たない） |
| 能力 | CAPABILITY → `BackendCaps`（MOVE、UIDPLUS、OBJECTID、SORT、CONDSTORE、SPECIAL-USE。IMAP4rev2 は MOVE・UIDPLUS 込み）。`DisableCaps` で個別に使わないようにできる（不具合の回避とテスト） |
| メールボックス | LIST（RETURN SUBSCRIBED / CHILDREN / SPECIAL-USE、OBJECTID があれば STATUS (MAILBOXID)）、CREATE / DELETE / RENAME / SUBSCRIBE、STATUS。名前は UTF-8 で受け渡し、修正 UTF-7 は go-imap が変換 |
| 一覧 | UID SEARCH（CHARSET UTF-8）、SORT があれば UID SORT（無ければ `KindUnsupported` → Core が並べる） |
| 取得 | FETCH UID FLAGS ENVELOPE INTERNALDATE RFC822.SIZE BODYSTRUCTURE と References ヘッダ。本文は BODY.PEEK[section]（既読にしない） |
| 変更 | STORE、UID COPY / MOVE（COPYUID から新しい UID）、UID EXPUNGE、APPEND（APPENDUID） |
| MOVE 無し | COPY → STORE +\Deleted → UID EXPUNGE。UIDPLUS も無ければ、他の \Deleted を一時的に外して EXPUNGE し、付け直す |
| 更新通知 | `Watch` が専用の接続で SELECT（読み取り専用）＋ IDLE（無ければ NOOP のポーリング）。EXISTS / EXPUNGE / FETCH を受けた順にシーケンス番号 → UID の表を直し、Added / Removed / FlagsChanged にする。他のメールボックスは STATUS のポーリング、LIST の比較で MailboxesChanged。見張りを始めたら Status を 1 度流す |
| 切断 | 読むだけの操作は 1 度張り直してやり直す。書く操作はやり直さない（二重適用を避ける）。`Watch` は Lost を流して `KindUnavailable` で戻り、張り直しと指数バックオフは Core が行う |
| 取り消し | ctx が取り消されたらコマンド用の接続を閉じて `KindCanceled`（次の呼び出しで張り直す） |
| UIDVALIDITY | 呼び出しに渡された値と SELECT の値が違えば `KindStale` |
| キャッシュ | 一覧用の情報を (メールボックス名, UIDVALIDITY, UID) をキーにメモリに持つ（LRU、2 万件）。UID と UIDVALIDITY が同じなら中身は変わらないので矛盾しない。フラグは毎回取る |
| エラー | 応答コード（AUTHENTICATIONFAILED、NONEXISTENT、ALREADYEXISTS、OVERQUOTA など）とネットワークのエラーを `mailcore.ErrorKind` に変換 |

## mailcore/core（Core の実装）

- **API はすべて ctx 付きでブロックする**。Leaf は UI ゴルーチンから直接呼ばず、自分のゴルーチンで呼んで結果を `screen.Post` で戻す（パッケージの doc に明記）。
- **MailboxID**：
  - サーバーが OBJECTID を返せば `<account>:x<MAILBOXID>`。
  - 返さなければ `<account>:t<乱数>` を割り当て、名前との対応を `<StateDir>/<account>/mailboxes.json` に原子的に保存する。
  - ge から改名したときは対応表を書き換えて ID を保つ（子も）。ge の外で改名・削除されたものは、次の LIST で対応を捨てる。
- **MessageID**：`<MailboxID>#<UIDVALIDITY>.<UID>`。
  - UIDVALIDITY が今と違えば `KindStale`。同時に `EventMailboxInvalidated` を出す。
  - OBJECTID のサーバーでメールボックスが消されて作り直された（MAILBOXID が変わった）場合は `KindNotFound`。
- **一覧**：
  - SORT があればサーバーで並べ、無ければ全件の一覧情報を取って Core で並べる。並べ方は件名の Re:/Fwd: を除く、日付が無ければ INTERNALDATE を使う、の 2 点で IMAP SORT に近づけた。
  - ページングは Offset / Limit（既定 100 件）。
  - 添付の有無の絞り込みは BODYSTRUCTURE で行う。
- **本文**：
  - BODYSTRUCTURE から本文のパートを選ぶ。multipart/alternative では text/plain と text/html の両方、mixed では最初のもの。
  - 添付は、名前付きのパートか、text 以外の末端。
  - `Text` は転送符号化（base64 / QP）を外し、UTF-8 に変換する。
    - 対応する文字コード：ISO-2022-JP、Shift_JIS（cp932・windows-31j などの別名を含む）、EUC-JP、その他 WHATWG のもの。
    - charset の指定が無い・不明・us-ascii なのに 8 ビットのときは推測する（ESC → ISO-2022-JP、UTF-8 として正しい → UTF-8、EUC の範囲 → EUC-JP、それ以外 → Shift_JIS）。
  - 原文は `OpenRaw` / `OpenPart` でそのまま取れる。
  - ヘッダの値は RFC 2047 をデコードし、符号化されていない生の 8 ビットも推測して直す。
- **削除**：
  - 既定はゴミ箱へ移動する。ゴミ箱は SPECIAL-USE の `\Trash`、無ければ Trash などのよくある名前で探し、それも無ければ作る。
  - ゴミ箱の中のメールを消すと、\Deleted を付けてそのメールだけ EXPUNGE する。
  - mark（印だけ）と expunge（すぐ消す）も選べる。
- **複数 ID の操作**：メールボックスごとにまとめて Backend を呼ぶ。一部だけ失敗したら `Error.Partial` に内訳を入れる。
- **イベント**：
  - アカウントごとのゴルーチンが、接続と `Watch` を指数バックオフ（1 秒〜5 分）で繰り返す。認証の失敗では自動で再試行せず、`Connect` を待つ。
  - Backend の更新を `EventMessagesAdded` / `Removed` / `FlagsChanged` / `MailboxStatus` / `MailboxesChanged` にする。
  - 見張りが切れたら `EventResync` を出す。張り直した見張りが始まったら、もう一度 `EventResync` を出す（切れていた間の変更を取り直させるため）。
  - Core 自身の変更（フラグ、移動、削除、追加）でもイベントを出す。
  - 購読チャネルがあふれたら、溜まっていたものを捨てて `EventResync` を 1 つ入れる。
- **接続状態**：Online / Offline / Connecting / Error（認証）。Offline の間は前回の一覧（メールボックス）を返す。
  - Connecting は最初の接続（と `Connect`）の間だけ。接続できなければ Offline になり、`Account.LastError`（理由）と
    `Account.RetryAt`（次の自動再接続）を持つ。再試行の間は Offline のまま変えない（表示が接続中と入れ替わらない）。
  - 再接続を待っている間の `Mailboxes` は接続を試さずにすぐ返る（応答しないサーバーで呼び出し側を待たせない）。
  - 接続の失敗・認証の失敗・接続できたことは Options.Logger に書く（同じ失敗は 1 度だけ。パスワードは含まれない）。

## account

設定ファイル（accounts.toml）を読み、検証して、Backend・Core・Sender を組み立てる。キーの一覧は
[configuration.ja.md](configuration.ja.md) の 1 章、テンプレートは [contrib/config/accounts.toml.ja](../contrib/config/accounts.toml.ja)。

- パスワードの取り出し方は、使うたびに環境変数・ファイル（1 行目）・キーリング（Linux は `secret-tool`）のどれか 1 つ。
  - `password` の平文も書けるが勧めない。
  - `secret-tool` が無い環境ではエラーで、環境変数かファイルを使うよう案内する（テストは `secret-tool` の代わりのスクリプトで行う）。
- `Build` が作るもの：
  - Backend → Core。
  - SMTP があれば `smtp.Sender`。送信済みは Core の Append で `\Sent`（無ければ `Sent` を作る）に `\Seen` で保存する。送信後の下書きは、ゴミ箱に入れずにそのメールだけ消す。
- OAuth2（xoauth2 / oauthbearer）のトークンは `BuildOptions.Tokens` で渡す。

## テスト

```bash
go test -race ./backend/... ./mailcore/... ./account
GEMAIL_DOVECOT_IT=1 go test -race ./backend/... ./mailcore/...   # 専用 Dovecot でも
```

- backend：同じスイートを Provider と専用 Dovecot で実行する。
  - CAPABILITY / DisableCaps。
  - 日本語フォルダの作成・子の改名・購読・削除。MAILBOXID が改名で変わらないこと（Provider）、Dovecot では空であること。
  - ISO-2022-JP のメールの取得。エンベロープは日本語、RFC 2231 の添付名、PEEK、キャッシュ。
  - フラグ・キーワード、古い UIDVALIDITY で KindStale。
  - SEARCH：日本語の件名、OR、未読、本文。SORT（Provider と Dovecot。SORT を切ると KindUnsupported）。
  - MOVE / UIDPLUS を切った代替手順。他の \Deleted を巻き込まないことも確かめた。
  - IDLE とポーリングでの Added / FlagsChanged / Removed、他のメールボックスの STATUS、メールボックスの増減。
  - TCP プロキシで切断したとき：張り直しと Lost、サーバー停止中の KindUnavailable、取り消し。
  - 認証の失敗（パスワードはエラーに出ない）、LOGIN / PLAIN、STARTTLS の無いサーバーに認証情報を送らないこと、XOAUTH2 の形式。
- core：Provider（OBJECTID あり）、Provider（OBJECTID を切る → 対応表の経路）、専用 Dovecot（OBJECTID 無し → 対応表の経路）で実行する。
  - ID の形式。改名で ID（子とメールも）が変わらないこと。対応表の保存と再起動後の一致。
  - ISO-2022-JP（①・髙を含む）、生の Shift_JIS の件名、charset の無い EUC-JP の変換。添付、原文の一致。
  - 日付順・到着順の逆順とページング、未読・添付の絞り込み、全メールボックスの検索。一部失敗の Partial。
  - ゴミ箱への削除（MOVE / UIDPLUS を切った場合も）、ゴミ箱の中からの削除、移動の新しい ID。
  - 消して作り直したメールボックス：対応表の経路では KindStale と EventMailboxInvalidated、OBJECTID の経路では KindNotFound。
  - IDLE からの EventMessagesAdded とその ID での取得、切断 → Offline → バックオフで再接続 → Resync → 再び通知が届くこと。
  - イベントのあふれ、フィルタ。
- account：設定の検証、パスワードの取り出し、設定のテンプレート（TestTemplates）。Provider と模擬 SMTP での送信 → 送信済み保存 → 下書きの削除。

## 残課題

- **gemail 側のキャッシュはメモリだけ**。再起動すると一覧情報を取り直す（方式 A では IMAP Provider がディスクに一覧の情報をキャッシュするので速い。[imapprovider.ja.md](imapprovider.ja.md)）。本文のオフラインキャッシュ（つながらないときの閲覧）は未実装。
- **一覧の取り方**：
  - SORT の無いサーバーで日付順などにすると、全件の一覧情報を取る。大きいメールボックスでは遅い（IMAP Provider は SORT に対応している）。
  - CONDSTORE / QRESYNC による差分同期は未使用。
- **本文の取り方**：
  - `FetchSection` はメモリに読んでから返す（大きな添付でメモリを使う）。
  - `FetchSectionPartial`（`mailcore.PartialFetcher`）は `BODY.PEEK[section]<offset.size>`。多く返すサーバーにも size で切る。
  - PREVIEW は未対応で、`Summary.Preview` は空。
- **見張り**：
  - IDLE で見張れるのは 1 つ目のメールボックスだけ。残りはポーリング（既定 1 分）。NOTIFY は未対応。
  - Watch の接続はアカウントにつき 1 本。
- **アカウントをまたぐ移動・コピー**は未対応（KindUnsupported）。
- **キーリング**：secret-tool（libsecret）を呼ぶだけ。macOS / Windows のキーリングは未対応。
- **OAuth2**：トークンの取得・更新は未実装（TokenSource を渡す形だけ）。
- **ge の外で改名されたメールボックス**は、OBJECTID の無いサーバーでは別の ID になる（仕様どおり）。
- 返信・転送の下書き作り（Composer）と Drafts への保存（DraftStore）は `mailcore/compose` にある。
