# mailcore インターフェース設計メモ（gemailclient 計画 ステップ 3、ステップ 4 で更新）

English: [mailcore-design.md](mailcore-design.md)

開発者向けの、設計の記録（2026-12 時点）。文中の「仕様書」は開発時の作業メモで、リポジトリには入れていない。今の実装は [imapclient-core.ja.md](imapclient-core.ja.md) と各パッケージの doc を見る。

ステップ 3 で `design/mailcore` に作った型と interface を、ステップ 4 で `mailcore/`
（`github.com/ge-editor/gemailclient/mailcore`）に移した。ge には依存しない。

**2026-12-17 に確定した方針**（ステップ 3 の未決事項への回答）:
- IMAP Provider は別プロセス。ge は方式 A でも B でも IMAP で接続し、Backend 実装は `backend/imapclient` の 1 つ。
- `MailboxID` は改名しても変わらない ID にする（下の 3 章）。
- UIDVALIDITY が変わったら古い `MessageID` はエラー（`KindStale`）にし、Leaf は一覧を取り直す。
- 削除の既定はゴミ箱へ移動（`DeleteToTrash`）。
- ページングは当面 `Offset` / `Limit`。

以下はステップ 3 の設計メモに、上の決定を反映したもの。

（Phase 4 で Core を `mailcore/core`、Backend を `backend/imapclient` に実装した。実装の内容は [imapclient-core.ja.md](imapclient-core.ja.md)。）
（下の表は設計の時点のファイル。その後、`compose/`・`htmltext/`・`htmlsafe/`・`subject/`・`idn/` などのパッケージが加わった。）

| ファイル | 内容 |
|---|---|
| `doc.go` | 層の構成とスレッドの約束 |
| `ids.go` | 識別子 `AccountID` / `MailboxID` / `MessageID` / `PartID` / `SearchID` |
| `types.go` | アカウント、メールボックス、メール（Summary / Message / Part）、フラグ、一覧・検索条件 |
| `core.go` | **Core**：Leaf が使う唯一の API |
| `backend.go` | **Backend**：アカウント 1 つ分の接続（IMAP の意味論） |
| `events.go` | 変更通知（チャネルで購読する） |
| `errors.go` | エラー型 `*Error` と `ErrorKind` |
| `compose.go` | 送信 `Sender`、下書き `DraftStore`、返信・転送の組み立て `Composer` |
| `requests.go` | Leaf 間で `DispatchLeafRequest` の `data any` に入れる値 |

## 1. ge のソースで確認した API（読むだけで変更なし）

- **`tree.Leaf`**（`gecore/tree/leaf.go`）
  - メソッド：`LeafType()`、`Resize`、`Draw(ctx) bool`、`Kill`、`Active(bool)`、`DispatchKey`、`Resume`、`Init`、`WillClose`、`Commands()`。
  - メールの概念は無い。
- **`tree.LeafType`**（`gecore/tree/leaftype.go`）
  - Leaf の工場：`NewLeaf`、`NewSiblingLeaf(direction, leaf)`。
  - 名前：`RealName`、`Name`、`SetRegisteredName`。
  - そのほか `SetCtx(*LeafContext)`、`CancelManager()`、
    `DispatchLeafRequest(destination, behavior string, flag OpenerFlag, data any, f func(handled bool, err error))`。
- **`tree.DispatchLeafRequest`**（`gecore/tree/leaf_request_dispatch.go`）
  - 登録名 `destination` から LeafType を探し、その `DispatchLeafRequest` を呼ぶだけ。
  - **注意点**：
    - `behavior` と `flag` はディスパッチャでは使われない。コメントにも「まだ見ていない」とある。
    - 送り手が渡した callback `f` は呼ばれない。エラーは `gelog.Error` に出るだけ。
    - 呼び出しは UI ゴルーチンで行われる。
- **受け手の実例**：`editorleaf/leaftype.go`
  - `data.(type)` の型 switch で `tree.OpenRequest` と `tree.ReplaceRequest` を受ける。
  - どの Leaf が受けるかは、受け手の LeafType が自分で選ぶ（最後に編集した editor、無ければ最初に見つかった editor）。
  - 受け手は、エラーを自分で Echo に表示している。
- **送り手の実例**：`explorerleaf/explorerleaf.go:262`
  - `tree.DispatchLeafRequest("editorleaf", "openfile", tree.ActiveOrFirstLeaf, tree.OpenRequest{…}, …)`。
  - 要求の型は値の構造体（ポインタではない）。
- **`OpenerFlag`**：`ActiveLeaf` / `InactiveLeaf` / `FirstLeaf` / `ActiveAndFirstLeaf` / `ActiveOrFirstLeaf`。「Opener」という名前の型は無く、このフラグだけがある。
- **Workspace への保存**（`gecore/tree/workspace_layout.go`）
  - Leaf が任意で `tree.WorkspaceLeafData`（`MarshalWorkspaceData() (json.RawMessage, error)` と `UnmarshalWorkspaceData`）を実装する。
  - すると `.ge-workspace` の `LayoutNode.Data` に JSON で保存される。
  - 復元は `LeafType.NewLeaf()` の直後に `UnmarshalWorkspaceData` が呼ばれる。
  - editorleaf はパスとカーソル位置を保存している。復元時にファイルが無ければ黙って捨てる。
  - **メール Leaf も、表示中のメールボックスやメールを保存したければ、識別子を JSON に入れる必要がある。** そのため識別子は文字列にした。
- **スレッド**
  - 描画とキー処理は `uiMu` を持った UI ゴルーチンで行われる（`ge/main.go`）。
  - ほかのゴルーチンからは `screen.Post(ev)` でイベントキューを起こし、`screen.ForceRedraw()` で再描画を頼む（`gecore/screen/post.go`、`redraw.go`）。
  - **ネットワークを待つ mailcore の呼び出しを UI ゴルーチンでしてはならない。**

## 2. 層の構成と Core / Backend の境界

```
Leaf ──(識別子だけ)── Core ──(名前・UIDVALIDITY・UID)── Backend ── IMAP サーバー / IMAP Provider / (Maildir)
```

- **Core**（Leaf 向け）が受け持つこと：
  - 識別子と (メールボックス名, UIDVALIDITY, UID) の対応
  - キャッシュ
  - ソート・ページング（Backend が SORT できなければ自分で並べる）
  - MIME 解析と文字コード変換
  - 検索結果の保持
  - 変更通知の配信
  - 削除方針（ゴミ箱へ移動するか、印を付けるか）
- **Backend**（アカウント 1 つ）の考え方：
  - **IMAP の意味論**で定義した。方式 A は ge が IMAP Provider に IMAP で接続し（仕様書 3.1 の図）、方式 B は外部 IMAP サーバーに接続する。どちらも `imapclient` 実装 1 つで済む。
  - 仕様書 21 章の「Provider を ge 内部で動かす」を選ぶ場合は、Maildir を直接操作する Backend 実装を足す。
  - こうして、方式 A / B の違いを Backend の下に閉じ込める（仕様書 2.4、22 章の 6・9）。
- `BackendCaps` で能力（SORT、MOVE、UIDPLUS、CONDSTORE、NOTIFY など）を Core に伝える。足りない部分は Core が補う。
- エラー：
  - Core と Backend は `*mailcore.Error` を返す。中身は `Kind`、`Op`、`Account`、`Mailbox`、`Partial`、`Err`。
  - Leaf は `errors.Is(err, mailcore.ErrStaleID)` や `mailcore.KindOf(err)` で分岐する。
  - 複数のメールに対する操作で一部だけ失敗したときは、`Partial` に成功分と失敗分を入れる。
- すべてのメソッドが `context.Context` を取る。Leaf は ge の `EventCancelManager` などで取り消しを渡せる。

## 3. 識別子の設計

- `AccountID`、`MailboxID`、`MessageID`、`PartID`、`SearchID` は、いずれも **不透明な文字列型**にした。
  - `data any` にそのまま入り、Workspace の JSON にも文字列として保存できる。
  - Leaf は比較・保存・受け渡しだけをする。中身の分解・組み立てはしない。
- **Maildir のファイル名は Core にも出てこない**。Backend の中だけで使う。
- **UID は Core の中だけ**にある。`MessageID` の中に入っているが、Leaf から取り出す手段は無い。
- 内部の形式（案。Leaf は依存してはならない）：
  - `AccountID`：設定で付ける短い名前。例：`home`
  - `MailboxID`：`<account>:<MAILBOXID または対応表の値>`。例：`home:9071af3724c3236bc453000064f7c8a2`（下の「不変な MailboxID の作り方」を参照）
  - `MessageID`：`<MailboxID>#<UIDVALIDITY>.<UID>`。例：`home:9071af3724c3236bc453000064f7c8a2#1797505828.5`
  - `PartID`：IMAP の section 番号。例：`1.2`
- **UIDVALIDITY が変わったら**：
  - そのメールボックスの `MessageID` はすべて古くなる。渡されると `KindStale` を返す。
  - 同時に `EventMailboxInvalidated` を出す。Leaf は一覧を最初から取り直す。
  - Workspace から古い `MessageID` を復元したときも同じで、mailpreviewleaf は「メールが見つからない」と表示すればよい。
- **移動・コピー**：
  - IMAP と同じく、移動先では別の `MessageID` になる。`Core.Move` と `Copy` は新しい ID を返す（Backend が UIDPLUS を返せないときは空文字列）。`Core.Delete` は今の場所（`Placement`。完全に消したら空）を返す。
- **改名・移動**：`MailboxID` は変わらない（`MessageID` も変わらない）。`EventMailboxRenamed` は表示名が変わったことだけを知らせる。
- **不変な `MailboxID` の作り方**（ステップ 4 で決定）：
  - サーバーが RFC 8474 の OBJECTID（`MAILBOXID`）を返すなら、その値を使う。
  - gemailclient の IMAP Provider は、`dovecot-uidlist` のメールボックス GUID（`G` フィールド）を `MAILBOXID` として返す。GUID はディレクトリを改名しても変わらない。
    - Dovecot 2.3.19 の CAPABILITY には OBJECTID が無かった（verify/dovecot）。Provider 側で実装する。
  - OBJECTID を返さない外部サーバー（方式 B）では、Core がアカウントごとに「ID ⇔ 名前」の対応表を ge の状態ディレクトリに持つ。
    - ge から行った改名は、対応表を書き換えて ID を保つ。
    - ge の外で改名されたものは「削除＋作成」に見え、別の ID になる。この場合 Workspace に保存した値は失われる。
  - 形式（案）：`<account>:<opaque>`。opaque は MAILBOXID か、対応表で割り当てた値。

## 4. ステップ 2 の結果を設計にどう反映したか

| ステップ 2 の結果 | 反映先 |
|---|---|
| uidlist ヘッダの `N` は古いことがある（N9 なのに UID 10 があった） | Backend の約束として「UIDNext は権威ある値を返す」と明記した（`backend.go`）。Core は UID の採番をしない。採番は Backend（Provider や maildir 実装）の中で、`max(N, 最大UID+1)` と索引の値で行う |
| uidlist に消えたメールの行が残る | Backend の中で「ファイルが無い行は削除済み」として扱う。Core には存在する UID だけが見える |
| 移動時にキーワード文字の付け替えが必要 | Core と Backend の間では**キーワードを名前（`Flag`）でだけ**扱う。文字（a〜z）は Backend の中に閉じ込める。`Move` は新しい UID を返す |
| Dovecot との同時書き込みは未検証 | Provider が別プロセスに決まったので、ge 側（Backend）の問題ではなくなった。Provider（`maildir` パッケージ）が Maildir の唯一の書き手であることを前提とする（Dovecot と同時に動かさない）。ステップ 3 の `BackendCaps.SingleWriter` は削除し、代わりに `ObjectID` を加えた |
| 日本語フォルダ名は修正 UTF-7 | Core と Backend の間の `MailboxName` は UTF-8 にした。変換は Backend の中で行う |
| `,S=` / `,W=` の有無で Dovecot は困らない | Core 以上には影響しない（Backend の Maildir 実装の課題） |

## 5. 変更通知

- `Core.Subscribe(EventFilter)` は `(<-chan Event, cancel func())` を返す。チャネル方式にした理由は 2 つ。
  - ge の Leaf は UI ゴルーチンに処理を戻す必要がある。callback 方式だと、Core のゴルーチンから Leaf のコードが直接走ってしまう。
  - 受け手が遅いときの扱いを Core 側で決められる。
- イベントには ID と件数だけを入れ、データは入れない。Leaf は必要なものを Core から取り直す（仕様書 7.3）。
- バッファがあふれたら、Core は溜まっているイベントを捨てて `EventResync` を 1 つだけ送る。Core が Leaf の遅れで止まることはない。
- Backend からは `Watch(ctx, names, ch)` で `BackendUpdate` を受ける。IMAP IDLE では、1 本の接続で見張れるメールボックスは 1 つ。NOTIFY は CAPS で分かる。

## 6. 送信と下書き（compose.go）

- `Sender`、`DraftStore`、`Composer` は Core とは別の interface にした。
- 送信は**ジョブ**として扱い、SMTP の受理と送信済みメールボックスへの保存を別の状態にした（`SendSent` → `SendSaved`、保存だけの失敗は `SendSaveFailed`）。仕様書 14 章に対応する。
- 二重送信の防止：
  - `SendJobID` は Message-ID ヘッダから作る。同じ下書きを 2 回 Submit しても、ジョブは 1 つになる。
  - 送信中に接続が切れて結果が分からないときは `SendUnknown` にする。自動では再送せず、利用者の `force` 指定がいる。

## 7. Leaf 間の要求（requests.go）

editorleaf の `tree.OpenRequest` と同じく、値の構造体を型 switch で受ける形にした。

| 送り先 | behavior | data |
|---|---|---|
| `maillistleaf` | `select-mailbox` | `ShowMailboxRequest{Mailbox}` |
| `maillistleaf` | `show-search` | `ShowSearchRequest{Search, Title}` |
| `mailpreviewleaf` | `show-message` | `ShowMessageRequest{Message}` |
| `mailcomposeleaf` | `compose` | `ComposeRequest{Account, Kind, Source, Draft}` |

型は gecore ではなく mailcore パッケージに置いた（仕様書 2.2）。

## 8. 未決事項

決定済み（2026-12-17）：Provider は別プロセス、`MailboxID` は不変、古い `MessageID` はエラー、削除の既定はゴミ箱、ページングは Offset/Limit。

残っている事項：
1. **DispatchLeafRequest の callback が送り手に返らない**（ge 側の現状）。
   - メール側は「受け手がエラーを表示する」前提で設計した。
   - ge を変えないのが原則（仕様書 2.1）なので、このまま進めるつもり。
2. **本文**：
   - `Draft.Body` は text/plain だけにした（仕様書 6.4 のとおり）。HTML 作成は対象外。
   - HTML メールの表示と隔離は Leaf 側の課題として、Core は HTML パートを UTF-8 の文字列で返すだけにした。
3. **アカウント設定**（サーバー、認証情報、OAuth2）は `account` パッケージの範囲として、この interface には入れていない。
   - その後：`account.Build` が設定から Backend・Core・Sender を組み立てる形にした（[imapclient-core.ja.md](imapclient-core.ja.md)）。OAuth2 のトークンの取得は未実装。
4. **OBJECTID の無いサーバーでの ID 対応表**：
   - 保存場所は状態ディレクトリ（その後 `<状態>/accounts/<id>/mailboxes.json` にした）。
   - 複数の端末で同じアカウントを使うと、端末ごとに別の ID になる。その結果、Workspace を別の端末で開くとメールボックスが見つからない。
5. **大規模メールボックスのページング**：数十万通規模では、カーソル方式への切り替えを検討する。
