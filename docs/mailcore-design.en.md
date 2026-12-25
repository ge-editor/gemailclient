# mailcore interface design notes (gemailclient plan step 3, updated in step 4)

日本語: [mailcore-design.md](mailcore-design.md)

A design record for developers (as of 2026-12). "The specification" in the text is a working note from development and is not in the repository. For the current implementation, see [imapclient-core.en.md](imapclient-core.en.md) and the package docs.

The types and interfaces made in `design/mailcore` in step 3 were moved to `mailcore/`
(`github.com/ge-editor/gemailclient/mailcore`) in step 4. It does not depend on ge.

**Decisions made on 2026-12-17** (answers to the open questions of step 3):
- The IMAP Provider is a separate process. ge connects over IMAP in both mode A and mode B, and there is a single Backend implementation, `backend/imapclient`.
- `MailboxID` is an ID that does not change on rename (chapter 3 below).
- When UIDVALIDITY changes, old `MessageID`s are an error (`KindStale`), and Leafs fetch the list again.
- The default delete moves to Trash (`DeleteToTrash`).
- Paging is `Offset` / `Limit` for now.

What follows is the step 3 design note with the decisions above applied.

(In phase 4, Core was implemented in `mailcore/core` and the Backend in `backend/imapclient`. The implementation is described in [imapclient-core.en.md](imapclient-core.en.md).)
(The table below lists the files at design time. Packages such as `compose/`, `htmltext/`, `htmlsafe/`, `subject/` and `idn/` were added later.)

| File | Contents |
|---|---|
| `doc.go` | layering and threading rules |
| `ids.go` | identifiers `AccountID` / `MailboxID` / `MessageID` / `PartID` / `SearchID` |
| `types.go` | accounts, mailboxes, messages (Summary / Message / Part), flags, list and search criteria |
| `core.go` | **Core**: the only API Leafs use |
| `backend.go` | **Backend**: the connection of one account (IMAP semantics) |
| `events.go` | change notifications (subscribed through channels) |
| `errors.go` | error type `*Error` and `ErrorKind` |
| `compose.go` | sending `Sender`, drafts `DraftStore`, building replies and forwards `Composer` |
| `requests.go` | values put into `data any` of `DispatchLeafRequest` between Leafs |

## 1. APIs checked in the ge source (read only, not changed)

- **`tree.Leaf`** (`gecore/tree/leaf.go`)
  - Methods: `LeafType()`, `Resize`, `Draw(ctx) bool`, `Kill`, `Active(bool)`, `DispatchKey`, `Resume`, `Init`, `WillClose`, `Commands()`.
  - It has no notion of mail.
- **`tree.LeafType`** (`gecore/tree/leaftype.go`)
  - The Leaf factory: `NewLeaf`, `NewSiblingLeaf(direction, leaf)`.
  - Names: `RealName`, `Name`, `SetRegisteredName`.
  - Also `SetCtx(*LeafContext)`, `CancelManager()`,
    `DispatchLeafRequest(destination, behavior string, flag OpenerFlag, data any, f func(handled bool, err error))`.
- **`tree.DispatchLeafRequest`** (`gecore/tree/leaf_request_dispatch.go`)
  - Only looks up the LeafType by its registered name `destination` and calls its `DispatchLeafRequest`.
  - **Caveats**:
    - `behavior` and `flag` are not used by the dispatcher; a comment even says "not looked at yet".
    - The callback `f` passed by the sender is never called. Errors only go to `gelog.Error`.
    - It is called on the UI goroutine.
- **Receiver example**: `editorleaf/leaftype.go`
  - Receives `tree.OpenRequest` and `tree.ReplaceRequest` with a type switch on `data.(type)`.
  - Which Leaf receives is chosen by the receiving LeafType itself (the last edited editor, otherwise the first one found).
  - The receiver shows errors on the Echo line itself.
- **Sender example**: `explorerleaf/explorerleaf.go:262`
  - `tree.DispatchLeafRequest("editorleaf", "openfile", tree.ActiveOrFirstLeaf, tree.OpenRequest{…}, …)`.
  - The request type is a value struct (not a pointer).
- **`OpenerFlag`**: `ActiveLeaf` / `InactiveLeaf` / `FirstLeaf` / `ActiveAndFirstLeaf` / `ActiveOrFirstLeaf`. There is no type named "Opener", only this flag.
- **Saving to the Workspace** (`gecore/tree/workspace_layout.go`)
  - A Leaf may implement `tree.WorkspaceLeafData` (`MarshalWorkspaceData() (json.RawMessage, error)` and `UnmarshalWorkspaceData`).
  - The data is then saved as JSON in `LayoutNode.Data` of the `.ge-workspace`.
  - On restore, `UnmarshalWorkspaceData` is called right after `LeafType.NewLeaf()`.
  - editorleaf saves the path and the cursor position. On restore it silently drops files that no longer exist.
  - **Mail Leafs that want to save the shown mailbox or message must put identifiers into the JSON.** That is why identifiers are strings.
- **Threads**
  - Drawing and key handling happen on the UI goroutine holding `uiMu` (`ge/main.go`).
  - Other goroutines wake the event queue with `screen.Post(ev)` and ask for redraw with `screen.ForceRedraw()` (`gecore/screen/post.go`, `redraw.go`).
  - **mailcore calls that wait on the network must not be made on the UI goroutine.**

## 2. Layers and the Core / Backend boundary

```
Leaf ──(identifiers only)── Core ──(name, UIDVALIDITY, UID)── Backend ── IMAP server / IMAP Provider / (Maildir)
```

- **Core** (for Leafs) is responsible for:
  - mapping identifiers to (mailbox name, UIDVALIDITY, UID)
  - caching
  - sorting and paging (sorting itself if the Backend cannot SORT)
  - MIME parsing and charset conversion
  - keeping search results
  - delivering change notifications
  - the delete policy (move to Trash or set a flag)
- **Backend** (one account):
  - Defined with **IMAP semantics**. In mode A ge connects to the IMAP Provider over IMAP (figure in 3.1 of the specification); in mode B it connects to an external IMAP server. A single `imapclient` implementation serves both.
  - If "run the Provider inside ge" from chapter 21 of the specification is chosen, a Backend implementation that operates the Maildir directly is added.
  - This keeps the difference between modes A and B below the Backend (2.4 and items 6 and 9 of chapter 22 of the specification).
- `BackendCaps` tells Core the capabilities (SORT, MOVE, UIDPLUS, CONDSTORE, NOTIFY …). Core fills the gaps.
- Errors:
  - Core and Backend return `*mailcore.Error`, holding `Kind`, `Op`, `Account`, `Mailbox`, `Partial`, `Err`.
  - Leafs branch with `errors.Is(err, mailcore.ErrStaleID)` or `mailcore.KindOf(err)`.
  - When an operation on several messages fails only partly, `Partial` holds the succeeded and failed parts.
- Every method takes a `context.Context`. Leafs can pass cancellation with ge's `EventCancelManager` etc.

## 3. Identifier design

- `AccountID`, `MailboxID`, `MessageID`, `PartID` and `SearchID` are all **opaque string types**.
  - They fit into `data any` as is, and can be saved as strings in the Workspace JSON.
  - Leafs only compare, save and pass them. They never split or build them.
- **Maildir file names never appear even in Core.** They are used only inside the Backend.
- **UIDs exist only inside Core.** They are inside a `MessageID`, but Leafs have no way to take them out.
- Internal formats (proposal; Leafs must not depend on them):
  - `AccountID`: a short name set in the configuration, e.g. `home`
  - `MailboxID`: `<account>:<MAILBOXID or the map value>`, e.g. `home:9071af3724c3236bc453000064f7c8a2` (see "Making a stable MailboxID" below)
  - `MessageID`: `<MailboxID>#<UIDVALIDITY>.<UID>`, e.g. `home:9071af3724c3236bc453000064f7c8a2#1797505828.5`
  - `PartID`: the IMAP section number, e.g. `1.2`
- **When UIDVALIDITY changes**:
  - Every `MessageID` of that mailbox becomes stale; passing one returns `KindStale`.
  - At the same time `EventMailboxInvalidated` is sent, and Leafs fetch the list from the beginning.
  - The same applies to an old `MessageID` restored from the Workspace; mailpreviewleaf can simply show "message not found".
- **Move / copy**:
  - As in IMAP, the destination gets a different `MessageID`. `Core.Move` and `Copy` return the new IDs (an empty string when the Backend cannot return UIDPLUS). `Core.Delete` returns where each message is now (`Placement`; empty when it is gone for good).
- **Rename**: the `MailboxID` does not change (nor do `MessageID`s). `EventMailboxRenamed` only reports that the display name changed.
- **Making a stable `MailboxID`** (decided in step 4):
  - If the server returns RFC 8474 OBJECTID (`MAILBOXID`), that value is used.
  - gemailclient's IMAP Provider returns the mailbox GUID of `dovecot-uidlist` (the `G` field) as `MAILBOXID`. The GUID does not change when the directory is renamed.
    - The CAPABILITY of Dovecot 2.3.19 had no OBJECTID (verify/dovecot). It is implemented on the Provider side.
  - For external servers without OBJECTID (mode B), Core keeps an "ID ⇔ name" map per account in the state directory.
    - Renames done from ge rewrite the map and keep the ID.
    - Renames done outside ge look like "delete + create" and get a different ID. Values saved in the Workspace are then lost.
  - Format (proposal): `<account>:<opaque>`, where opaque is the MAILBOXID or the value assigned in the map.

## 4. How the results of step 2 were reflected in the design

| Result of step 2 | Where it went |
|---|---|
| `N` in the uidlist header can be stale (UID 10 existed with N9) | The Backend contract states "UIDNext returns the authoritative value" (`backend.go`). Core never assigns UIDs; the Backend (the Provider or the maildir implementation) does, using `max(N, max UID + 1)` and the index |
| Lines of vanished messages remain in the uidlist | Inside the Backend, "a line without a file is deleted". Core only sees existing UIDs |
| Keyword letters must be remapped on move | Between Core and Backend **keywords are handled by name (`Flag`) only**. The letters (a–z) stay inside the Backend. `Move` returns the new UIDs |
| Concurrent writing with Dovecot is unverified | Since the Provider became a separate process, this is no longer a problem of the ge side (Backend). The Provider (`maildir` package) is assumed to be the only writer of the Maildir (not run together with Dovecot). `BackendCaps.SingleWriter` of step 3 was removed and `ObjectID` added instead |
| Japanese folder names are modified UTF-7 | `MailboxName` between Core and Backend is UTF-8. Conversion happens inside the Backend |
| Dovecot does not care whether `,S=` / `,W=` exist | No effect above Core (a matter of the Backend's Maildir implementation) |

## 5. Change notifications

- `Core.Subscribe(EventFilter)` returns `(<-chan Event, cancel func())`. Channels were chosen for two reasons.
  - ge Leafs must bring work back to the UI goroutine. With callbacks, Leaf code would run directly on Core's goroutine.
  - Core can decide what to do with slow receivers.
- Events carry only IDs and counts, no data. Leafs fetch what they need from Core again (7.3 of the specification).
- When the buffer overflows, Core drops the queued events and sends a single `EventResync`. Core is never blocked by a slow Leaf.
- From the Backend, `BackendUpdate`s arrive through `Watch(ctx, names, ch)`. With IMAP IDLE, one connection can watch one mailbox. NOTIFY is known from CAPS.

## 6. Sending and drafts (compose.go)

- `Sender`, `DraftStore` and `Composer` are interfaces separate from Core.
- Sending is handled as a **job**, with SMTP acceptance and saving to the Sent mailbox as separate states (`SendSent` → `SendSaved`; a failure of the save alone is `SendSaveFailed`). This corresponds to chapter 14 of the specification.
- Preventing double sending:
  - `SendJobID` is made from the Message-ID header. Submitting the same draft twice yields one job.
  - When the connection drops during sending and the result is unknown, it becomes `SendUnknown`. It is not resent automatically; the user must specify `force`.

## 7. Requests between Leafs (requests.go)

Like editorleaf's `tree.OpenRequest`, value structs are received with a type switch.

| Destination | behavior | data |
|---|---|---|
| `maillistleaf` | `select-mailbox` | `ShowMailboxRequest{Mailbox}` |
| `maillistleaf` | `show-search` | `ShowSearchRequest{Search, Title}` |
| `mailpreviewleaf` | `show-message` | `ShowMessageRequest{Message}` |
| `mailcomposeleaf` | `compose` | `ComposeRequest{Account, Kind, Source, Draft}` |

The types live in the mailcore package, not in gecore (2.2 of the specification).

## 8. Open questions

Decided (2026-12-17): the Provider is a separate process, `MailboxID` is stable, old `MessageID`s are errors, the default delete is Trash, paging is Offset/Limit.

Remaining:
1. **The DispatchLeafRequest callback does not return to the sender** (current state of ge).
   - The mail side is designed on the premise that "the receiver shows errors".
   - Not changing ge is the principle (2.1 of the specification), so this stays as is.
2. **Bodies**:
   - `Draft.Body` is text/plain only (as in 6.4 of the specification). Composing HTML is out of scope.
   - Showing and isolating HTML mail is a matter for the Leaf side; Core only returns HTML parts as UTF-8 strings.
3. **Account settings** (servers, credentials, OAuth2) belong to the `account` package and are not in this interface.
   - Later: `account.Build` builds the Backend, Core and Sender from the configuration ([imapclient-core.en.md](imapclient-core.en.md)). Obtaining OAuth2 tokens is not implemented.
4. **The ID map on servers without OBJECTID**:
   - Stored in the state directory (later `<state>/accounts/<id>/mailboxes.json`).
   - Using the same account from several machines gives different IDs per machine, so opening a Workspace on another machine does not find the mailboxes.
5. **Paging for very large mailboxes**: at hundreds of thousands of messages, switching to a cursor method should be considered.
