# External IMAP connection (backend/imapclient), Core (mailcore/core) and account

日本語: [imapclient-core.md](imapclient-core.md)

A document for developers. For writing the configuration, see [configuration.en.md](configuration.en.md).

```
Leaf ── mailcore.Core (mailcore/core) ── mailcore.Backend (backend/imapclient) ── IMAP Provider / external IMAP server
                                       └─ smtp.Sender (saving to Sent uses Core.Append)
account: builds all of the above from the configuration file
```

Both mode A (IMAP Provider) and mode B (external server) use a single IMAP client as the Backend.
Tests talk only to our own IMAP Provider and a private Dovecot (127.0.0.1:10143), never to real servers.

## backend/imapclient

Uses imapclient of go-imap v2 (the ge-editor/go-imap fork, see [imapprovider.en.md](imapprovider.en.md)).

| Item | Details |
|---|---|
| Connection | IMAPS (`tls`, default) / STARTTLS (fails before authentication if not advertised) / plain (`none`, loopback only). TLS 1.2 or later; certificates are always verified (`RootCAs` can add CAs; there is no setting to disable verification) |
| Authentication | LOGIN, AUTHENTICATE PLAIN (default is PLAIN when AUTH=PLAIN is advertised), XOAUTH2, OAUTHBEARER. Tokens come from a `TokenSource` (no OAuth flow is included) |
| Capabilities | CAPABILITY → `BackendCaps` (MOVE, UIDPLUS, OBJECTID, SORT, CONDSTORE, SPECIAL-USE; IMAP4rev2 implies MOVE and UIDPLUS). `DisableCaps` turns individual ones off (to work around bugs, and for tests) |
| Mailboxes | LIST (RETURN SUBSCRIBED / CHILDREN / SPECIAL-USE, STATUS (MAILBOXID) when OBJECTID exists), CREATE / DELETE / RENAME / SUBSCRIBE, STATUS. Names are passed as UTF-8; go-imap converts modified UTF-7 |
| Listing | UID SEARCH (CHARSET UTF-8), UID SORT when SORT exists (otherwise `KindUnsupported` → Core sorts) |
| Fetching | FETCH UID FLAGS ENVELOPE INTERNALDATE RFC822.SIZE BODYSTRUCTURE and the References header. Bodies with BODY.PEEK[section] (does not mark as read) |
| Changes | STORE, UID COPY / MOVE (new UIDs from COPYUID), UID EXPUNGE, APPEND (APPENDUID) |
| Without MOVE | COPY → STORE +\Deleted → UID EXPUNGE. Without UIDPLUS too, other \Deleted flags are temporarily removed, EXPUNGE is run and they are set again |
| Updates | `Watch` uses a dedicated connection with SELECT (read-only) + IDLE (NOOP polling if IDLE is missing). EXISTS / EXPUNGE / FETCH update the sequence → UID table in the order received and become Added / Removed / FlagsChanged. Other mailboxes are polled with STATUS; comparing LIST gives MailboxesChanged. When watching starts, Status is sent once |
| Disconnection | Read-only operations reconnect once and retry. Writing operations are not retried (to avoid applying them twice). `Watch` sends Lost and returns `KindUnavailable`; reconnecting and exponential backoff are done by Core |
| Cancellation | When ctx is canceled, the command connection is closed and `KindCanceled` returned (the next call reconnects) |
| UIDVALIDITY | `KindStale` if the value passed in differs from the one of SELECT |
| Cache | List data in memory keyed by (mailbox name, UIDVALIDITY, UID) (LRU, 20,000 entries). With the same UID and UIDVALIDITY the content never changes, so it stays consistent. Flags are fetched every time |
| Errors | Response codes (AUTHENTICATIONFAILED, NONEXISTENT, ALREADYEXISTS, OVERQUOTA …) and network errors are mapped to `mailcore.ErrorKind` |

## mailcore/core (the Core implementation)

- **Every API takes ctx and blocks.** Leafs do not call it from the UI goroutine directly; they call it in their own goroutine and bring the result back with `screen.Post` (stated in the package doc).
- **MailboxID**:
  - If the server returns OBJECTID: `<account>:x<MAILBOXID>`.
  - Otherwise `<account>:t<random>` is assigned, and the mapping to names is saved atomically in `<StateDir>/<account>/mailboxes.json`.
  - Renames done from ge rewrite the map and keep the ID (children too). Mailboxes renamed or deleted outside ge lose their mapping at the next LIST.
- **MessageID**: `<MailboxID>#<UIDVALIDITY>.<UID>`.
  - If UIDVALIDITY differs from the current one, `KindStale`, together with `EventMailboxInvalidated`.
  - On an OBJECTID server, if the mailbox was deleted and recreated (MAILBOXID changed), `KindNotFound`.
- **Listing**:
  - With SORT the server sorts; otherwise all list data is fetched and Core sorts. Two points bring it close to IMAP SORT: Re:/Fwd: are removed from subjects, and INTERNALDATE is used when there is no date.
  - Paging is Offset / Limit (default 100).
  - Filtering by attachment uses BODYSTRUCTURE.
- **Bodies**:
  - The body part is chosen from BODYSTRUCTURE: both text/plain and text/html in multipart/alternative, the first one in mixed.
  - Attachments are named parts or non-text leaves.
  - `Text` removes the transfer encoding (base64 / QP) and converts to UTF-8.
    - Supported charsets: ISO-2022-JP, Shift_JIS (including aliases such as cp932 and windows-31j), EUC-JP, and the other WHATWG ones.
    - Without a charset, with an unknown one, or with us-ascii but 8-bit data, it guesses (ESC → ISO-2022-JP, valid UTF-8 → UTF-8, EUC range → EUC-JP, otherwise Shift_JIS).
  - The raw message is available as is with `OpenRaw` / `OpenPart`.
  - Header values are decoded from RFC 2047, and raw 8-bit values without encoding are also guessed and fixed.
- **Deleting**:
  - The default moves to Trash. Trash is SPECIAL-USE `\Trash`, otherwise a common name such as Trash, otherwise it is created.
  - Deleting a message in Trash sets \Deleted and EXPUNGEs only that message.
  - mark (only the flag) and expunge (delete at once) can be chosen too.
- **Operations on several IDs**: grouped per mailbox when calling the Backend. If only some fail, `Error.Partial` holds the details.
- **Events**:
  - A goroutine per account repeats connecting and `Watch` with exponential backoff (1 second to 5 minutes). Authentication failures are not retried automatically; it waits for `Connect`.
  - Backend updates become `EventMessagesAdded` / `Removed` / `FlagsChanged` / `MailboxStatus` / `MailboxesChanged`.
  - When watching is lost, `EventResync` is sent. When the re-established watch starts, `EventResync` is sent again (to fetch changes made while disconnected).
  - Core's own changes (flags, moves, deletes, appends) also produce events.
  - If a subscriber channel overflows, the queued events are dropped and one `EventResync` is put in.
- **Connection state**: Online / Offline / Connecting / Error (authentication). While Offline, the previous mailbox list is returned.
  - Connecting is only during the first connection (and `Connect`). If it cannot connect it becomes Offline with `Account.LastError` (the reason) and `Account.RetryAt` (the next automatic reconnect). It stays Offline between retries (the display does not flip to connecting).
  - While waiting to reconnect, `Mailboxes` returns at once without trying to connect (callers are not kept waiting by an unresponsive server).
  - Connection failures, authentication failures and successful connections are written to Options.Logger (the same failure once; passwords are never included).

## account

Reads the configuration file (accounts.toml), validates it and builds the Backend, Core and Sender. The keys are listed in
chapter 1 of [configuration.en.md](configuration.en.md); the template is [contrib/config/accounts.toml.en](../contrib/config/accounts.toml.en).

- The password is taken each time it is needed from exactly one of an environment variable, a file (first line) or the keyring (`secret-tool` on Linux).
  - Plain-text `password` can be written but is discouraged.
  - Without `secret-tool` it is an error that suggests using an environment variable or a file (tests use a stand-in script for `secret-tool`).
- What `Build` makes:
  - Backend → Core.
  - With SMTP, an `smtp.Sender`. Sent mail is saved with Core's Append to `\Sent` (creating `Sent` if missing) with `\Seen`. After sending, the draft is deleted (only that message, not via Trash).
- Tokens for OAuth2 (xoauth2 / oauthbearer) are passed with `BuildOptions.Tokens`.

## Tests

```bash
go test -race ./backend/... ./mailcore/... ./account
GEMAIL_DOVECOT_IT=1 go test -race ./backend/... ./mailcore/...   # with the private Dovecot too
```

- backend: the same suite runs against the Provider and the private Dovecot.
  - CAPABILITY / DisableCaps.
  - Creating Japanese folders, renaming with children, subscribing, deleting. MAILBOXID unchanged by renames (Provider), empty on Dovecot.
  - Fetching ISO-2022-JP mail: Japanese envelope, RFC 2231 attachment names, PEEK, cache.
  - Flags and keywords, KindStale with an old UIDVALIDITY.
  - SEARCH: Japanese subjects, OR, unread, body. SORT (Provider and Dovecot; KindUnsupported with SORT disabled).
  - The fallback with MOVE / UIDPLUS disabled, including not touching other \Deleted messages.
  - Added / FlagsChanged / Removed by IDLE and by polling, STATUS of other mailboxes, mailboxes added and removed.
  - Disconnecting through a TCP proxy: reconnection and Lost, KindUnavailable while the server is down, cancellation.
  - Authentication failure (the password does not appear in errors), LOGIN / PLAIN, not sending credentials to a server without STARTTLS, the XOAUTH2 format.
- core: runs with the Provider (OBJECTID), the Provider with OBJECTID disabled (the map path) and the private Dovecot (no OBJECTID → the map path).
  - ID formats. IDs (of children and messages too) unchanged by renames. Saving the map and matching after restart.
  - ISO-2022-JP (including ① and 髙), raw Shift_JIS subjects, EUC-JP without a charset. Attachments, raw messages identical.
  - Date order and reversed arrival order with paging, unread and attachment filters, searching all mailboxes. Partial for partial failures.
  - Deleting to Trash (also with MOVE / UIDPLUS disabled), deleting inside Trash, new IDs after moves.
  - Mailboxes deleted and recreated: KindStale and EventMailboxInvalidated on the map path, KindNotFound on the OBJECTID path.
  - EventMessagesAdded from IDLE and fetching by that ID; disconnect → Offline → backoff and reconnect → Resync → notifications arrive again.
  - Event overflow, filters.
- account: configuration validation, taking passwords, the configuration templates (TestTemplates). Sending through the Provider and a mock SMTP → saving to Sent → deleting the draft.

## Open issues

- **gemail's cache is memory only.** List data is fetched again after a restart (in mode A the IMAP Provider caches list data on disk, so it is fast; [imapprovider.en.md](imapprovider.en.md)). An offline body cache (reading while disconnected) is not implemented.
- **Listing**:
  - On servers without SORT, sorting by date etc. fetches the list data of every message. Slow for large mailboxes (the IMAP Provider supports SORT).
  - Incremental sync with CONDSTORE / QRESYNC is not used.
- **Fetching bodies**:
  - `FetchSection` reads into memory before returning (large attachments use memory).
  - `FetchSectionPartial` (`mailcore.PartialFetcher`) is `BODY.PEEK[section]<offset.size>`. It cuts at size even when a server returns more.
  - PREVIEW is not supported; `Summary.Preview` is empty.
- **Watching**:
  - IDLE watches only the first mailbox. The rest are polled (default 1 minute). NOTIFY is not supported.
  - One Watch connection per account.
- **Moving / copying between accounts** is not supported (KindUnsupported).
- **Keyring**: only calls secret-tool (libsecret). macOS / Windows keyrings are not supported.
- **OAuth2**: obtaining and refreshing tokens is not implemented (only the TokenSource hook).
- **Mailboxes renamed outside ge** get a different ID on servers without OBJECTID (by design).
- Building reply / forward drafts (Composer) and saving to Drafts (DraftStore) are in `mailcore/compose`.
