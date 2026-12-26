# Receiving with POP3 (pop3/) and sending with SMTP (smtp/)

日本語: [pop3-smtp.md](pop3-smtp.md)

A document for developers. For writing the configuration, see [configuration.en.md](configuration.en.md).

- pop3/ runs in the Provider process and delivers fetched mail to the INBOX (new/) of the Maildir.
  ge sees new mail through the Provider's IMAP.
- smtp/ is the mailcore.Sender implementation running in the ge process. Sent mail is saved with APPEND (IMAP) of
  mailcore.Backend.

All tests use mock servers on 127.0.0.1 and never connect to real servers.

## Choice of libraries

### POP3: a small client of our own (pop3/client.go, about 300 lines)

| Candidate | Situation |
|---|---|
| github.com/knadh/go-pop3 v1.0.2 (2026-03, MIT) | has POP3S but **no STLS**, no APOP, reads RETR wholly into memory (RetrRaw is a bytes.Buffer), no context or timeouts |
| our own (net + bufio) | only the needed parts of RFC 1939. STLS, APOP, UIDL, streaming RETR and per-line deadlines can be included |

POP3 is a simple line-based protocol, and the needed commands are only USER / PASS / APOP / CAPA / STLS / UIDL / LIST / RETR /
DELE / QUIT. Writing our own was smaller than filling the gaps of an external library (STLS, streaming), and makes it easier to
control the order of fetching and deleting.

### SMTP: github.com/emersion/go-smtp v0.26.0 (2026-11, MIT) + go-sasl

| Item | go-smtp | net/smtp (standard) |
|---|---|---|
| Maintenance | updated continuously | frozen (no new features) |
| SMTPS (implicit TLS) | NewClient(tls.Client(...)) / DialTLS | tls.Dial yourself, then NewClient |
| STARTTLS | NewClientStartTLS (EHLO, STARTTLS, EHLO again) | StartTLS |
| AUTH | go-sasl: PLAIN, LOGIN, OAUTHBEARER etc. | PLAIN and CRAM-MD5 only (**no LOGIN**) |
| Result of DATA | DataCommand.Close distinguishes *SMTPError (rejected by the server) from other errors (communication failure) | hard to distinguish |
| Test server | a server in the same module | none |

go-smtp was chosen for three reasons: AUTH LOGIN is required (specification); after DATA we need to distinguish "rejected"
from "unknown whether delivered" (send state management); and the mock server can be written with the same library. It is
by the same author as go-imap and shares go-sasl and go-message.

### Building messages: github.com/emersion/go-message v0.18.2 (already used for IMAP)

Multipart building and base64 / quoted-printable are left to go-message; only two things are our own:

- RFC 2047 for the subject: one encoded-word is split into short ones joined with spaces (with go-message as is, one line
  exceeds 76 columns and is not folded).
- Attachment file names: go-message's SetFilename uses RFC 2047, so Content-Disposition is written with the standard library's
  mime.FormatMediaType as RFC 2231 (`filename*=utf-8''...`), and for old mail clients the name is also put into the name
  parameter of Content-Type with RFC 2047.

## POP3

### Configuration (the imapprovider configuration file)

The keys of `[[pop3]]` are in 2.4 of [configuration.en.md](configuration.en.md); the template is
[contrib/config/imapprovider.toml.en](../contrib/config/imapprovider.toml.en). The password is given with `password_file` or
`password_env` (plain-text `password` is accepted but discouraged). `ca_file` adds a CA, but there is no setting to disable
certificate verification.

### Ordering that causes neither duplicates nor loss

A map from UIDL to the Maildir key (the Base of the file name) is kept per account in `<Maildir>/gemail-pop3/<name>.json`
(it does not start with ".", so it is not seen as a Maildir++ folder). It is written atomically: temporary file → fsync →
rename → fsync of the directory. Fetches of the same account run one at a time under flock.

One fetch:

1. Repair what the previous run left half done (table below).
2. Connect, authenticate, UIDL. Remove lines of UIDLs no longer on the server from the map.
3. For each UIDL not in the map, one by one:
   1. Stream RETR into `tmp/gemail-pop3.<hash of account and UIDL>` and fsync
   2. Decide the destination Base, apply the sorting rules ([rules.en.md](rules.en.md)) to the header to decide the
      destination mailbox, flags and keywords (if no destination, ask the spam filter; [spam.en.md](spam.en.md)), and write it to the map as `delivering` (with the destination etc.)
   3. Rename from tmp/ to `new/<Base>` of the destination (INBOX when no rule matches; `cur/<Base>:2,<flags>` with
      flags), fsync, assign a UID, add the keywords
   4. Mark it `delivered` in the map
4. DELE only `delivered` messages meeting the deletion condition (after all deliveries), and commit with QUIT.

| Where it stopped | Next fetch | Result |
|---|---|---|
| During RETR (connection dropped) | the tmp file has been removed; not in the map, so fetched again | no duplicates, no loss |
| Before 3-2 | not in the map, so fetched again (tmp is overwritten under the same name) | same |
| Between 3-2 and 3-3 | `delivering` and still in tmp/ → moved to new/ and marked `delivered` | same |
| Between 3-3 and 3-4 | `delivering` and the Base is in new/ or cur/ → marked `delivered` | same |
| After DELE, before QUIT | in POP3, DELE is void without QUIT. DELE again next time | same |

If the server or user name in the map differs from the configuration, nothing is fetched (so that a map from another server
cannot cause missed mail or wrong DELEs).

### Servers without UIDL

Without anything to prevent duplicates, they are handled only with `delete = "immediately"` (otherwise it is an error and
nothing is fetched). Everything is fetched and delivered, delivered messages are DELEd and QUIT is sent. If the connection
drops before QUIT, the same mail is fetched again next time (duplicates are possible, loss is not).

### Deleting on the server

- `never`: never delete (default).
- `immediately`: delete in the same session once saving and the map write are done.
- `after_days`: delete N days after the fetch time recorded in the map (checked at every fetch).

## SMTP

### Send jobs

```
Submit → queued → sending → sent (accepted by SMTP) → saved (saved to Sent, done)
                         ↘ failed (certainly not accepted)               resent by Retry
                         ↘ unknown (dropped after the end of DATA etc.)  resent only by Retry(force)
                 sent → save_failed (saving failed)                      Retry retries only the save
```

- A job is `StateDir/<ID>/job.json` (state) and `message.eml` (the bytes to send). job.json is written atomically. Resending
  uses the same message.eml; the copy saved to Sent is message.eml plus a Bcc header (`bcc_header` in job.json). When saved, message.eml is deleted and job.json is kept to prevent sending twice.
- The job ID is made from the draft ID if there is one, otherwise from the draft content (SHA-256). The Message-ID header is
  also made from the ID. If a job with the same ID exists, Submit does not create a new one (a double press of send, resending
  after completion, resending after restart: none of them send).
- `sending` is written before connecting. If the response to the end of DATA (".") is an *SMTPError, failed; a communication
  failure (response unreadable), unknown. Failures before that (connect, TLS, authentication, MAIL, RCPT, writing during DATA)
  are failed ("." was not sent, so it was not accepted).
- At startup, jobs left in `sending` become `unknown` (not resent automatically). `queued` are sent; `sent` are only saved.
- When SMTP accepts, the draft is deleted (Config.DeleteDraft).
- Saving to Sent is `SentSaver`. `BackendSentSaver` APPENDs with `\Seen` through mailcore.Backend.Append (the function that makes
  a MessageID from APPENDUID is provided by Core).
- Cancel applies only to jobs not sent (queued / failed / unknown).

### Messages

- From / To / Cc / Reply-To. Bcc is not written to the header of the message sent, only to the envelope recipients and to the copy in Sent. Duplicate recipients are removed.
- The importance (`Importance`, `Priority`, `X-Priority`) and the read-receipt request (`Disposition-Notification-To`) are written only when the draft has them.
- Subjects and names are RFC 2047. The body is text/plain. The charset is UTF-8 (quoted-printable for ASCII only, otherwise
  base64), or with the account's `send_charset = "iso-2022-jp"`, ISO-2022-JP (7bit; a message with characters it cannot
  represent is sent as UTF-8). Line endings are CRLF.
- Attachments use multipart/mixed. The type comes from the extension (application/octet-stream if unknown).
- If any value going into a header (subject, names, addresses, attachment names and types, Message-ID) contains CR, LF or NUL,
  it is rejected with `ErrHeaderInjection` and no job is created. Addresses are validated with net/mail.

## Tests

```bash
go test -race ./pop3 ./smtp ./imapprovider
```

- pop3 (mock server internal/mockpop3): no duplicate fetches (also after restart), ISO-2022-JP saved as bytes (W= is the CRLF
  size), mail is in the Maildir and the map by the time of DELE, command order (DELE after RETR, QUIT last), cleanup of UIDLs gone
  from the server, deletion after N days, disconnect during RETR → resumes without leaving partial files, recovery from two kinds
  of crash (before and after rename), servers without UIDL, POP3S, STLS, APOP, rejecting untrusted certificates, not
  authenticating in plain text when STLS is missing, passwords from environment variables and files, a map owned by someone else.
- smtp (mock server made with go-smtp's server): recipients and Bcc removal, Japanese subjects, names and attachment file names
  (read back; headers are 7-bit within 78 columns), rejecting header injection (Submit creates no job either), identical bytes
  sent and saved, state transitions, prevention of double sending (double press, after completion, after restart), no resend
  after a save failure, no automatic resend of unknown (also after restart), unknown after stopping in sending, Retry after a
  rejection, STARTTLS, SMTPS, AUTH PLAIN / LOGIN, failed with an untrusted certificate or a wrong password.
- imapprovider: mail fetched from the mock POP3 server reaches an idling IMAP connection as EXISTS, its ISO-2022-JP subject and
  body can be read over IMAP, and fetching again does not add more.

## Open issues

- POP3:
  - Fetching is not parallelized (one connection per account, in order). The first fetch of a huge mailbox is slow because the
    map is written twice per message.
  - SASL (AUTH) and OAuth2 are not supported (USER/PASS and APOP only).
  - Fetching on demand is only by SIGUSR1 (not through IMAP or a CLI subcommand).
  - Fetch results and errors appear only in the Provider's log (no way to tell ge yet).
- SMTP:
  - Attaching parts of the original message as is when forwarding (DraftAttachment.FromMessage) is not supported (ErrUnsupported).
    gemail's compose window extracts the original attachments to temporary files in the state directory and attaches them normally.
  - In-Reply-To / References are put into the draft by Composer (`mailcore/compose`) from the original message's headers.
  - The body is text/plain only (no HTML body, no format=flowed). Sending as ISO-2022-JP can be chosen with the account's `send_charset`.
  - The EHLO name is go-smtp's default "localhost".
  - Job records (saved) are never deleted. A way to remove old ones is needed.
