# gemailclient

A terminal mail client that runs inside the [ge editor](https://github.com/ge-editor/ge).
It consists of `gemail`, which is ge with mail windows added through ge's Leaf mechanism (mailboxes, message list,
message, compose, address book), and `imapprovider`, a small server that serves a Maildir over IMAP.

日本語: [README.ja.md](README.ja.md)

> **Status: under development, not yet versioned.** Tested on Linux only.
> All documents in docs/ are available in English (`<name>.md`) and Japanese (`<name>.ja.md`); see [docs/README.md](docs/README.md).
> The user interface is available in English (`[ui] language = "en"`, or an English locale).

![gemailclient screen: mailboxes, message list, and a message with its attached image](docs/images/screenshot.png)

## Features

- **Receiving**
  - Connect directly to an IMAP server (TLS, STARTTLS, extra CA for self-signed servers).
  - Fetch with POP3 into a Maildir and read it through the local IMAP Provider. Keep mail on the server or delete it after N days. APOP is supported.
  - New-mail notice by IDLE (first mailbox) and polling.
- **Reading**
  - Sorting (using SORT on the Provider and on servers), filtering, server-side search.
  - Message view, HTML rendered as text, raw view, paged display of huge messages, saving as `.eml`.
  - Saving and opening attachments, opening HTML in the external browser (scripts and remote images blocked), image display on Kitty-protocol terminals.
- **Writing**
  - New, reply, reply-all, forward, attachments, drafts (saved to the IMAP Drafts mailbox).
  - Address completion from the address book and send history, ISO-2022-JP sending.
  - Choosing a signature or a text template (with its subject) to insert, and Cc, Bcc, importance and read-receipt request to always add (global and per account).
  - Sending asks for confirmation, and a crash never silently sends a message twice.
- **Managing**
  - Create, rename, move, delete and subscribe to mailboxes. Flags and keywords, delete to Trash, copy and move, undo of moves (`z`).
  - Deleting duplicate messages (`mail-dedupe`; compares the source and keeps one).
  - Address book (vCard, one file per contact).
  - Automatic sorting (`rules.toml`: move, mark read, flag, add keywords by sender, recipients, subject, body and headers; for POP3 fetching, new mail of external IMAP accounts and existing mail. [docs/rules.md](docs/rules.md)).
  - Local learning spam filter (`spam.toml`, optional. [docs/spam.md](docs/spam.md)).
- **Other**
  - Japanese and English UI. A key-hint row at the bottom of each window, and `?` for the full key list.
  - Reloading the configuration, checking and fixing file permissions.
  - Separate settings, state, address book and screen per "mail name" (`ESC x mail-switch`).

## Not supported yet

- **Gmail, Outlook.com and Microsoft 365 do not work.** OAuth2 tokens are not obtained or refreshed. `auth = "xoauth2"` is accepted in the configuration, but the connection will fail.
  Servers that allow IMAP/SMTP login with a password or an app password work.
- Multiple sender identities per account, threaded view, desktop notifications.
- Composing HTML mail, format=flowed, PGP and S/MIME.
- Server-side Sieve, scheduled send, undo send.
- Offline body cache, CONDSTORE/QRESYNC, moving between accounts.
- The password keyring is Linux `secret-tool` only. macOS and Windows are untested.
- Writing to the same Maildir concurrently with Dovecot or another program is untested. Let the Provider be the only writer.

## Requirements

| What | Notes |
|---|---|
| Go | 1.26.4 or later |
| ge source | needed to build `gemail` (<https://github.com/ge-editor/ge>) |
| Terminal | any terminal ge runs in. Image display needs a terminal with the Kitty graphics protocol |
| secret-tool | optional, for `keyring = true` (libsecret) |
| Dovecot | optional, only for the developer integration tests |

## Build

```bash
git clone https://github.com/ge-editor/gemailclient.git
git clone https://github.com/ge-editor/ge.git           # next to gemailclient
cd gemailclient
scripts/gen-gowork.sh ../ge                              # creates go.work (do not commit it)
go build -o bin/imapprovider ./cmd/imapprovider          # IMAP Provider (only needed for POP3)
cmd/gemail/build.sh                                      # bin/gemail (ge with the mail windows)
```

- `gemail` is built from ge's main package plus one file (`cmd/gemail/zz_gemail.go.in`) with `go build -overlay`. The ge source is not modified.
- Extra ge build tags: `GE_TAGS="cts hunspell" cmd/gemail/build.sh`.
- A development directory with all ge modules and its own `go.work` can be given instead: `scripts/gen-gowork.sh ~/go/ge-dev`.

## Getting started

1. Write your accounts in `~/.config/gemail/accounts.toml`. Start from the template [contrib/config/accounts.toml.en](contrib/config/accounts.toml.en); the steps are in [docs/getting-started.md](docs/getting-started.md), and every key is listed in [docs/configuration.md](docs/configuration.md). Keep passwords in a separate file (0600), an environment variable or the keyring.
2. Start `bin/gemail` and open the mail screen with `ESC x mail`.
3. Press `?` in any mail window for its key list ([docs/keys.md](docs/keys.md)).

A minimal external IMAP account:

```toml
[[account]]
id = "home"
address = "me@example.com"
mode = "external"

[account.imap]
server = "imap.example.com:993"
username = "me@example.com"
password_file = "~/.config/gemail/home.pass"

[account.smtp]
server = "smtp.example.com:465"
username = "me@example.com"
password_file = "~/.config/gemail/home.pass"
```

To receive with POP3, configure and run the IMAP Provider: see chapter 4 of [docs/getting-started.md](docs/getting-started.md), and [contrib/systemd/](contrib/systemd/) for a systemd user service.

## Documentation

| Document | Contents |
|---|---|
| [docs/getting-started.md](docs/getting-started.md) | building, configuring and running |
| [docs/configuration.md](docs/configuration.md) | every configuration key, environment variables, file locations |
| [contrib/config/](contrib/config/) | configuration templates with every key (`.en` with English comments, `.ja` with Japanese) |
| [docs/keys.md](docs/keys.md) | every key and command |
| [docs/development.md](docs/development.md) | development: tests, Dovecot compatibility tests, generated docs |
| [docs/leaf.md](docs/leaf.md) | the mail windows in ge (how they are built in, behavior, tests) |
| [docs/imapprovider.md](docs/imapprovider.md) | the IMAP Provider (commands, cache, go-imap fork) |
| [docs/imapclient-core.md](docs/imapclient-core.md) | the IMAP client and Core |
| [docs/pop3-smtp.md](docs/pop3-smtp.md) | receiving with POP3 and sending with SMTP |
| [docs/thunderbird.md](docs/thunderbird.md) | converting Thunderbird mail to Maildir (tb2maildir) |
| [docs/mailcore-design.md](docs/mailcore-design.md) | mailcore design notes |
| [SECURITY.md](SECURITY.md) | handling of secrets and reporting vulnerabilities |

## How it works

```
gemail (ge + leaf/*) ──IMAP/SMTP──▶ external servers                (mode B)
        │
        └──IMAP (127.0.0.1)──▶ imapprovider ──▶ Maildir ◀── POP3    (mode A)
```

- gemail always talks IMAP, in both modes. The gemail process never touches the Maildir.
- The Maildir is Dovecot-compatible (Maildir++, `dovecot-uidlist`, `dovecot-keywords`, `subscriptions`). The compatibility checks are in [verify/](verify/).
- The root module does not depend on ge. Only the `leaf/` module does.

## Tests

```bash
go vet ./... && go test ./...
(cd leaf && go vet ./... && go test ./...)
GEMAIL_DOVECOT_IT=1 go test ./maildir ./imapprovider ./backend/imapclient ./mailcore/core   # optional, needs dovecot
```

The integration tests start a private, unprivileged Dovecot on 127.0.0.1:10143 in a temporary directory and stop it
afterwards. The system Dovecot is not touched, and no test connects to an external server.

## Security

See [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE). Derived code and dependency licenses are listed in [NOTICE.md](NOTICE.md).
