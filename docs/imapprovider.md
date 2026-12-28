# IMAP Provider (imapprovider/, cmd/imapprovider/)

日本語: [imapprovider.ja.md](imapprovider.ja.md)

A separate process that serves a Maildir over IMAP (mode A). ge always connects over IMAP (backend/imapclient).

- Only one Provider writes to a given Maildir. Do not run it together with Dovecot (one or the other).
- Several IMAP clients (several ge windows, other mail clients) may connect at the same time.
- UIDs, keywords, folders and subscriptions are read and written by the maildir package (Dovecot-compatible), so after
  stopping the Provider the same Maildir can be opened by Dovecot as is (checked by the integration tests).
- MAILBOXID (RFC 8474) is the mailbox GUID of dovecot-uidlist (maildir.Store.GUID), the same value as Dovecot's
  `doveadm mailbox status guid` (checked by the integration tests).

## Choice of the IMAP server library

**Chosen: imapserver of github.com/emersion/go-imap/v2 v2.0.0-beta.10** (published 2026-12-11, MIT).
To add OBJECTID it is forked to ge-editor/go-imap with patches and used through `replace` in go.mod (see "go-imap fork" below).

What was compared:

| Item | go-imap v2 imapserver | go-imap v1 (v1.2.1, 2022-05) |
|---|---|---|
| Maintenance | in development (beta, but updated continuously from beta.1 in 2024-02 to 2026-12) | stopped |
| IMAP4rev1 client compatibility | both IMAP4rev1 and IMAP4rev2; Caps can restrict it to IMAP4rev1 | IMAP4rev1 |
| IDLE | built in (MailboxTracker / SessionTracker also notify other connections) | extension package |
| MOVE / UIDPLUS (APPENDUID, COPYUID) | built in | separate extension packages |
| NAMESPACE / UNSELECT / ENABLE / LIST-EXTENDED / LIST-STATUS / STATUS=SIZE / SPECIAL-USE | yes | partly |
| OBJECTID (MAILBOXID) | **no** (only the constant CapObjectID) | no |
| Client | imapclient in the same module (usable by ge's backend/imapclient) | different API |

Reasons:

1. IDLE, MOVE and UIDPLUS are built in, and there is a mechanism (MailboxTracker) to notify other connections of
   EXISTS / EXPUNGE / FETCH FLAGS, so "several clients at once" works directly.
2. Extracting ENVELOPE, BODYSTRUCTURE and BODY[...] and parsing SEARCH are provided, so the Provider can concentrate on reading
   and writing the Maildir.
3. The imapclient of the same module is used on the ge side (backend/imapclient) too, sharing the patch (reading MAILBOXID).
4. v1 is no longer maintained.

That it is a beta (the API may change) is absorbed by using a pinned commit of the fork.

### go-imap fork

- Fork: https://github.com/ge-editor/go-imap (public. Nothing such as PRs is sent to upstream emersion/go-imap)
- Branches:
  - `ge/v2.0.0-beta.10`: base made from the v2.0.0-beta.10 tag
  - `ge/objectid`: the patch. PR to the base: https://github.com/ge-editor/go-imap/pull/1
  - `ge/sort`: `ge/objectid` plus SORT on the imapserver side (no PR yet)
- What the patches do:
  - MAILBOXID item of STATUS (also usable in LIST RETURN (STATUS (MAILBOXID)))
  - `* OK [MAILBOXID (id)]` for SELECT / EXAMINE
  - `[MAILBOXID (id)]` in the success response of CREATE
  - OBJECTID in CAPABILITY
  - imapclient reads MAILBOXID of STATUS and SELECT
  - imapserver: when the connection drops during IDLE, wait for Session.Idle to end before returning (a race found with -race)
  - imapserver: SORT / UID SORT (RFC 5256). Available for sessions implementing `SessionSort`, and advertised when
    Options.Caps contains SORT. The session (the Provider) sorts; the server only parses the arguments and writes `* SORT`
- Use: in the root and leaf go.mod,
  `replace github.com/emersion/go-imap/v2 => github.com/ge-editor/go-imap/v2 <pseudo-version>`.
  The module name in the fork's go.mod stays github.com/emersion/go-imap/v2 (it is a replace, so imports do not change).
- It currently points to a commit of branch `ge/sort` (c041caf). **When the PRs are merged, switch to the merged commit of the
  base branch**:

  ```bash
  GOWORK=off go mod edit -replace github.com/emersion/go-imap/v2=github.com/ge-editor/go-imap/v2@<commit>
  GOWORK=off go mod tidy
  (cd leaf && GOWORK=off go mod edit -replace github.com/emersion/go-imap/v2=github.com/ge-editor/go-imap/v2@<commit> && GOWORK=off go mod tidy)
  ```

- To take in a new upstream version, create a base branch from that tag (e.g. `ge/v2.0.0-beta.11`), rebase the patch branches
  onto it and make PRs in the same way.

## Structure

```
cmd/imapprovider/main.go   reads the configuration and starts. Stops on SIGINT/SIGTERM. hash-password and check-permissions subcommands
imapprovider/config.go     configuration (TOML), bcrypt, loopback check
imapprovider/provider.go   Provider (imapserver.Server, users, periodic Sync)
imapprovider/user.go       Maildir of each user; listing, creating, renaming, deleting and subscribing mailboxes
imapprovider/mailbox.go    shared state of one mailbox (mutex, cache, tracker, Sync differences)
imapprovider/session.go    one connection (imapserver.Session); the commands after SELECT
imapprovider/message.go    one message (FETCH, flag conversion, SEARCH)
imapprovider/cache.go      cache of the message list data (memory and disk)
imapprovider/stamp.go      skipping Sync when the Maildir has not changed
imapprovider/sort.go       SORT
internal/dovecottest/      private Dovecot instance for the integration tests (shared with maildir)
```

### Concurrency and notifications

- One `mailbox` per mailbox is shared by all connections, and operations are serialized with `mailbox.mu`.
  Lock order is `user.mu → mailbox.mu`. Two `mailbox.mu` are never held at once (COPY / MOVE operate on the source, release the
  lock, then Sync the destination).
- Writing to the Maildir itself is protected by the maildir package with the dot-lock of dovecot-uidlist.
- Changes go to `imapserver.MailboxTracker`, and each connection's `SessionTracker` writes EXISTS / EXPUNGE / FETCH (FLAGS)
  - immediately during IDLE,
  - otherwise after the next command (EXPUNGE is held back after FETCH / STORE / SEARCH).
  The connection that did the STORE does not get it twice.
- go-imap's tracker mistranslates sequence numbers when one EXISTS adds two or more messages, so they are reported one by one.

### Detecting external delivery (Sync)

- At startup every mailbox is synced (unregistered files get UIDs, lines of vanished files are removed).
- The selected mailbox is synced every `sync_interval` (default 10 seconds) and differences (new, vanished, flag changes) are
  notified. Mail that POP3 put into new/ is found here too.
- In addition, it is synced after each command (if a second or more has passed since the last Sync) and on SELECT / STATUS /
  APPEND / COPY / MOVE.
- inotify is not used (a simple periodic Sync first).
- Sync is skipped when nothing changed (imapprovider/stamp.go). A Maildir changes by names changing in cur/ or new/, or by
  dovecot-uidlist or dovecot-keywords being rewritten (rename), so if the mtime, size and i-node of these four are all the same
  as at the previous Sync, nothing is re-read (STATUS returns the previous counts). Because mtime granularity can be coarse, a
  stamp is trusted only when its mtime is at least 2 seconds older than the time it was taken; while it is newer, it is re-read
  every time. Network file systems with skewed clocks are not considered.

### Cache of the message list data (imapprovider/cache.go)

- Message files never change, so for each message, keyed by the Base of the file name (before `:`), it remembers ENVELOPE,
  BODYSTRUCTURE, RFC822.SIZE (size with CRLF), INTERNALDATE and the header (minus large fields not used in lists such as
  `Received`, `DKIM-Signature`, `ARC-*`).
- The first FETCH (ENVELOPE / BODYSTRUCTURE / RFC822.SIZE of mail without W= / `BODY.PEEK[HEADER.FIELDS (...)]` answerable from
  the cached header) reads the whole file to build it; after that the file is not read. Date, size and header conditions of
  SEARCH (except the removed fields) also use the cache. Bodies (BODY[TEXT] etc.), removed fields, HEADER.FIELDS.NOT and
  partial ranges are read from the file.
- Memory: an LRU bounded for the whole Provider (`cache_entries`, default 20000).
- Disk: `<cache_dir>/<user>/<mailbox>.cache` (directory 0700, file 0600). The mailbox name is
  percent-encoded; if the file name would exceed 255 bytes it is cut and the SHA-256 of the whole name is added. The first line is a header (format name, version,
  UIDVALIDITY); from the second line on, one line per message, "Base<TAB>JSON", appended at the end. On open only the positions
  of the lines are read; a line is read when used.
  - A different version or UIDVALIDITY, a broken header or a broken line in the middle: the file is discarded and rebuilt.
    A half-written last line (stopped while writing) is truncated.
  - Lines of vanished messages are invalidated; when invalid lines are many (more than 1000 and more than the valid ones), the
    file is rewritten to a temporary file and renamed. Files of DELETEd and RENAMEd mailboxes are removed.
  - If it cannot be written, it continues with memory only (and logs it).

## Configuration

Every key of the configuration file (default `~/.config/gemail/imapprovider.toml`) is in chapter 2 of
[configuration.md](configuration.md); a template with every key is
[contrib/config/imapprovider.toml.en](../contrib/config/imapprovider.toml.en).

- Plain-text (no TLS) listening is allowed only on 127.0.0.0/8, ::1 and localhost. Other addresses refuse to start.
- With STARTTLS on a non-loopback address, LOGIN / AUTHENTICATE are refused until STARTTLS.
- Only the bcrypt hash of a password is written. Unknown users fail after the same amount of time.
- `debug = true` logs the IMAP conversation (passwords included; do not use it normally).
- The default of `cache_dir` is `$XDG_STATE_HOME/imapprovider/cache` (otherwise `~/.local/state/imapprovider/cache`).
  cmd/imapprovider decides this default; used as a library, an empty value means no disk cache.

```bash
go build -o bin/imapprovider ./cmd/imapprovider
read -rs PW && printf '%s\n' "$PW" | bin/imapprovider hash-password; unset PW
bin/imapprovider -config ~/.config/gemail/imapprovider.toml
```

### Checking permissions (check-permissions)

At startup it checks that the configuration file and its directory, the TLS key, POP3 `password_file`s, each user's Maildir
root (the directory only; message files inside are neither inspected nor changed) and the POP3 maps (everything under
`<Maildir>/gemail-pop3/`) have no group / other permissions; if some do, it logs `warning: N files or directories are readable
by others` (startup continues).

```bash
bin/imapprovider check-permissions            # list them (exit code 1 if any are loose)
bin/imapprovider check-permissions --fix      # remove group / other permissions (files 0600, directories 0700)
```

`-config` changes the configuration file. Symbolic links (their targets are not changed) and files owned by other users are
listed without fixing. Message files in the Maildir are not changed, because other users cannot reach them once the Maildir
root is 0700. gemail's own settings and state are fixed with gemail's `ESC x mail-fix-permissions`.

## Supported commands

CAPABILITY, NOOP, LOGOUT, LOGIN, AUTHENTICATE PLAIN, STARTTLS (when configured), ENABLE, NAMESPACE,
LIST / LSUB (LIST-EXTENDED, RETURN (STATUS / SUBSCRIBED / CHILDREN / SPECIAL-USE)),
CREATE / DELETE / RENAME / SUBSCRIBE / UNSUBSCRIBE, STATUS (MESSAGES, UIDNEXT, UIDVALIDITY, UNSEEN,
DELETED, SIZE, RECENT (always 0), MAILBOXID), SELECT / EXAMINE (MAILBOXID),
FETCH (FLAGS, UID, RFC822.SIZE, INTERNALDATE, ENVELOPE, BODYSTRUCTURE, BODY[...], BODY.PEEK[...]), STORE, SEARCH (UID,
sequence numbers, flags, keywords, dates, SENT*, LARGER / SMALLER, HEADER / FROM / TO / SUBJECT…, TEXT, BODY, NOT, OR, $),
COPY / MOVE (COPYUID), EXPUNGE / UID EXPUNGE, APPEND (APPENDUID, flags, keywords, date), IDLE, CLOSE / UNSELECT,
SORT / UID SORT (ARRIVAL, DATE, FROM, TO, CC, SUBJECT, SIZE, REVERSE, with search criteria).

Notes:

- Names are modified UTF-7 in IMAP; inside the Provider and on disk they are left to the maildir package (modified UTF-7 on
  disk too). The hierarchy separator is `.` (same as Dovecot's Maildir++).
- The names `Drafts`, `Sent`, `Trash`, `Junk` and `Archive` get SPECIAL-USE attributes.
- RENAME also moves child mailboxes and subscriptions. MAILBOXID and UIDVALIDITY do not change.
- INTERNALDATE is the file's mtime (as in Dovecot). The date of APPEND is written to the mtime.
- RFC822.SIZE is W= of the file name (size with CRLF); without it the file is read and counted.
- The ENVELOPE subject is the raw header value (encoded-words as is). Names are returned as UTF-8 encoded-words.
- SEARCH decodes the charset of subjects and bodies (ISO-2022-JP etc.) before comparing (case-insensitive).
- STORE / EXPUNGE / MOVE under EXAMINE are NO; FETCH BODY[] does not set \Seen either.
- SORT (imapprovider/sort.go) sorts from the message list cache. DATE is the Date header in UTC (the internal date if missing
  or unreadable); FROM, TO and CC are the part before @ of the first address; SUBJECT is the subject lower-cased with Re: / Fwd:
  etc. and leading [tags] removed (mailcore/subject.Base). Equal values are ordered by ascending sequence number. The
  integration test (TestDovecotSort) checks that the results match the private Dovecot. When the server has SORT, gemail
  fetches only the one page it shows, also for date, sender, subject and size order.

## Not supported and open issues

- CONDSTORE / QRESYNC (MODSEQ), EMAILID / THREADID (FETCH items of OBJECTID), THREAD, SORT=DISPLAY,
  ESEARCH, MULTIAPPEND, QUOTA, METADATA, NOTIFY, COMPRESS, ID, advertising IMAP4rev2.
- \Recent is not stored (never set, RECENT is 0).
- CREATE of a name without a parent (`a.b` without `a`) creates only `a.b`. LIST does not show `a`
  (Dovecot shows `a` as \NoSelect).
- RENAME of INBOX (a special operation in IMAP that moves its contents) is not supported.
- Handling of a selected mailbox being DELETEd / RENAMEd by another connection is minimal
  (after DELETE operations fail; after RENAME it continues under the new name).
- Performance with large mailboxes: when something changed, Sync reads all of cur/ and new/ (about 1 second for 30,000 messages).
- go-imap v2 is a beta. To take in upstream updates, create a base branch in the fork and rebase the patches onto it
  ("go-imap fork" above).

## Tests

```bash
go test -race ./imapprovider                     # integration tests using the go-imap v2 client
GEMAIL_DOVECOT_IT=1 go test -run 'TestDovecotCompat|TestDovecotSort' -v ./imapprovider
```

- TestBasicCommands: the commands above (Japanese folders, ISO-2022-JP ENVELOPE / BODYSTRUCTURE / SEARCH, APPENDUID, COPYUID,
  UIDs not reused after EXPUNGE, MAILBOXID and subscriptions after RENAME, no writes under EXAMINE).
- TestTwoClientsNotified: two connections. APPEND / STORE / EXPUNGE / MOVE on one reach the other, idling, as EXISTS /
  FETCH FLAGS / EXPUNGE; they also arrive with NOOP; both see the same UIDs.
- TestExternalDelivery: mail placed in new/ without the Provider reaches an idling connection through the periodic Sync.
- Cache, Sync skipping, SORT: cache_test.go, stamp_test.go, sort_test.go (rebuilding a broken cache, truncating a half-written
  line, the rebuild conditions, catching up with external changes, each sort order).
- TestTemplates: the templates in contrib/config load, and their keys match docs/configuration.
- TestDovecotCompat (GEMAIL_DOVECOT_IT=1): operate with the Provider and stop it, open the same Maildir with the private Dovecot,
  and check that LIST, LSUB, STATUS (MESSAGES, UIDNEXT, UIDVALIDITY), and per-UID flags, sizes and subjects match, and that
  MAILBOXID equals doveadm's mailbox GUID. Then change things with Dovecot, stop it, reopen with the Provider and check again.
