# Getting started: build, configure, run

日本語: [getting-started.ja.md](getting-started.ja.md)

Every configuration key is in [configuration.md](configuration.md), and every key binding in [keys.md](keys.md).

gemailclient runs as two processes.

- **gemail** (`bin/gemail`): the ge editor with mail windows (Leafs) added. It connects to an IMAP server and sends with SMTP.
- **IMAP Provider** (`bin/imapprovider`): serves a Maildir over IMAP on 127.0.0.1. It also fetches POP3 mail.

There are two ways to use it.

| Mode | Receiving | What you need |
|---|---|---|
| Mode B (external IMAP) | gemail connects directly to an external IMAP server | gemail only |
| Mode A (POP3 + Provider) | the Provider fetches with POP3 into a Maildir, and gemail connects to the Provider over IMAP | gemail and the Provider |

## 1. Requirements

| What | Notes |
|---|---|
| Go | `go 1.26.4` of go.mod or later |
| ge source | a clone of <https://github.com/ge-editor/ge>, or a development directory with all ge modules (one with a `go.work`). Building gemail only reads it; it is not modified |
| secret-tool | optional, only for `keyring = true` (libsecret) |
| Dovecot | optional, only for the developer integration tests |

## 2. Build

Run at the top of the repository.

```bash
git clone https://github.com/ge-editor/ge.git ../ge     # the ge source (if you do not have it yet)
scripts/gen-gowork.sh ../ge                        # create go.work (do not commit it)
cmd/gemail/build.sh                                # bin/gemail (ge with the mail Leafs)
go build -o bin/imapprovider ./cmd/imapprovider    # IMAP Provider (mode A only)
```

- `scripts/gen-gowork.sh [location]`: the location of the ge source is given as the argument (or the environment variable `GE_DEV`).
  Without it, `~/go/ge-dev` and then `../ge` are tried. For a ge clone only ge goes into go.work; for a development directory with a
  `go.work`, every module listed there does.
- `cmd/gemail/build.sh [output]`: the default output is `bin/gemail`. To add the build tags of ge's Makefile:
  `GE_TAGS="cts hunspell" cmd/gemail/build.sh`.
- `build.sh` builds with `go build -overlay`, as if `cmd/gemail/zz_gemail.go.in` were placed in ge's main package as `zz_gemail.go`
  (it only calls `gemail.Init()` and a few hooks). Nothing is written to the ge source on disk.
- `bin/` is not committed (.gitignore).

## 3. gemail configuration (accounts.toml)

Copy the template and edit it. Every key is in [configuration.md](configuration.md).

```bash
mkdir -p ~/.config/gemail
install -m 600 contrib/config/accounts.toml.en ~/.config/gemail/accounts.toml
```

The location is `$GEMAIL_CONFIG`, otherwise `~/.config/gemail/accounts.toml` (when the mail name is gemail; chapter 5).
Unknown keys are an error (shown on the mail screen). Accounts are a list of `[[account]]`.
The smallest example (mode B):

```toml
[[account]]
id = "home"                      # required. Starts with a letter or digit; letters, digits and . _ -
name = "Home"
address = "me@example.jp"        # default sender. Required to send
mode = "external"                # external (default) / provider (mode A)

[account.imap]
server = "imap.example.jp:993"
username = "me@example.jp"
password_file = "~/.config/gemail/home.pass"

[account.smtp]                   # without it, the account does not send
server = "smtp.example.jp:465"
username = "me@example.jp"
password_file = "~/.config/gemail/home.pass"
```

For a mode A account, set `mode = "provider"`, `server` of `[account.imap]` to the Provider's `listen` (default `127.0.0.1:1143`),
and `username` to the `name` of the Provider's `[[users]]` (`security` defaults to `none`).

### Giving passwords

A server with a `username` needs **exactly one** of the following. The password is read each time it is needed and not kept in memory.

| Key | Meaning |
|---|---|
| `password_file` | first line of the file (trailing newline ignored). `~/` is expanded. Make it mode 600 |
| `password_env` | name of an environment variable, set in the shell that starts gemail |
| `keyring = true` | `secret-tool lookup service gemailclient account <id> protocol imap\|smtp`. Store it with `secret-tool store --label=gemail service gemailclient account <id> protocol imap` |
| `password` | plain text. Accepted but discouraged |

To create a password file without leaving the password in the shell history:

```bash
(umask 077; read -rs PW && printf '%s\n' "$PW" > ~/.config/gemail/home.pass; unset PW)
```

Gmail, Outlook.com and Microsoft 365 need OAuth2, so they cannot be used yet (`auth = "xoauth2"` is accepted, but the connection fails).

### After changing the settings

accounts.toml is read when the mail screen is opened for the first time. If you edit it while gemail runs, the mailbox window
and the echo line show "Settings changed (ESC x mail-reload-config reloads)". `ESC x mail-reload-config` reloads it
(restarting does the same). If only SMTP changed, only that account's sending is rebuilt; otherwise all connections are
rebuilt. If the settings have an error, the current settings stay in use and the error is shown. The content of password
files is read for every send, so changing it needs no reload.

If an address or server is still a sample (example.jp etc.), the account's row in the mailbox window shows "N warnings".

### File permissions

If settings, password or state files are readable by other users (0644 etc.), the mailbox window shows
"N files with loose permissions (ESC x mail-fix-permissions)" (the backup files ge makes, `accounts.toml.~date~`, are
also 0644). `ESC x mail-fix-permissions` lists them and fixes them on y (files 0600, directories 0700).

## 4. IMAP Provider (mode A only)

### 4.1 Configuration

```bash
install -m 600 contrib/config/imapprovider.toml.en ~/.config/gemail/imapprovider.toml
read -rs PW && printf '%s\n' "$PW" | bin/imapprovider hash-password; unset PW
```

`hash-password` prints the bcrypt hash of the first line of standard input. Put the printed `$2a$10$...` into `password_hash` of
`[[users]]` (gemail's accounts.toml gets the original password through `password_file` etc.). `maildir` is the root of the
Maildir++ (same layout as Dovecot). To fetch with POP3, remove the "# " of `[[pop3]]` and edit it. Every key is in chapter 2 of
[configuration.md](configuration.md); how the Provider works is in [imapprovider.md](imapprovider.md).

The default location is `~/.config/gemail/imapprovider.toml` (change with `-config`). Unknown keys stop it from starting.

### 4.2 Starting

```bash
bin/imapprovider                                   # reads the default configuration file
bin/imapprovider -config path/to/imapprovider.toml
```

`imapprovider: listening on 127.0.0.1:1143` means it is listening. The log goes to standard error. Stop it with Ctrl+C (SIGINT)
or SIGTERM. `kill -USR1 <PID>` fetches POP3 now. Check permissions with (`--fix` removes group / other access):

```bash
bin/imapprovider check-permissions
```

gemail does not start the Provider. **Running it as a systemd user service is recommended** (it runs while you are logged in,
POP3 fetching continues after gemail is closed, and several ge terminals can use the same Provider). The unit is
`contrib/systemd/imapprovider.service`; `scripts/install-imapprovider-service.sh` installs it (run it yourself):

```bash
scripts/install-imapprovider-service.sh                     # installs ~/.config/systemd/user/imapprovider.service
systemctl --user daemon-reload
systemctl --user enable --now imapprovider.service          # start now and at every login
```

- The script only rewrites ExecStart to the absolute paths of this repository's `bin/imapprovider` and the configuration file
  (default `~/.config/gemail/imapprovider.toml`, change with `--config FILE`) and installs the unit. An existing unit is not
  overwritten without `--force`. `--enable` also runs the systemctl commands above.
- To install it by hand, copy `contrib/systemd/imapprovider.service` to `~/.config/systemd/user/` and fix the ExecStart path
  (`%h` is your home directory).
- `Restart=on-failure` (restarted 5 seconds after a crash), `UMask=0077`, `NoNewPrivileges=yes`.

```bash
systemctl --user status imapprovider               # status
journalctl --user -u imapprovider -f               # log (standard error)
systemctl --user reload imapprovider               # fetch POP3 now (SIGUSR1; the configuration is not reloaded)
systemctl --user restart imapprovider              # after changing the configuration or bin/imapprovider
systemctl --user disable --now imapprovider        # stop using it
```

To keep it running after logging out, use `loginctl enable-linger` (may need an administrator).

When the Provider is not running, the account's row in the mailbox window shows "offline", the mode line shows
"connection refused", and gemail keeps reconnecting automatically (it connects once the Provider starts).

**Note**: writing to the same Maildir concurrently with Dovecot or another program is untested. Let the Provider be the only writer.

## 5. Mail name

The locations of settings, state, address book and mail screen are decided by the "mail name" (default `gemail`). They do not
depend on the executable name (ge's `--exe-name`): even if a gemail-enabled ge is run under the name `ge`, ESC x mail uses
the same settings and state.

| What | Location |
|---|---|
| Account settings | `~/.config/<name>/accounts.toml` (overridden by `GEMAIL_CONFIG`) |
| State (drafts, queued sends, mailbox maps, history, log) | `~/.local/state/<name>/` (`$XDG_STATE_HOME/<name>`; overridden by `GEMAIL_STATE_DIR`) |
| Address book | `~/.local/share/<name>/contacts` (overridden by `[addressbook] path`) |
| Mail screen (workspace) | `~/.local/state/<name>/<name>.ge-workspace` (the workspace is also named `<name>`) |

- The name at startup is the environment variable `GEMAIL_NAME` if set, otherwise the last name used (recorded in
  `~/.local/state/gemail/last-name` when switching, mode 0600), otherwise gemail. If the record cannot be read or names an
  invalid name, gemail is opened and you are told. While running, switch with `ESC x mail <name>` (e.g. `ESC x mail work`) or
  `ESC x mail-switch` (asks in the minibuffer; Tab completes names used before). Switching saves and closes the current mail
  screen, disconnects, and reopens with the new name's settings.
- A name consists of lower-case letters, digits, `-` and `_`. Upper case is treated as lower case (`Work` is `work`). Empty,
  `ge` (would overlap ge's own `~/.config/ge` and `~/.local/state/ge`) and `default` (would overlap ge's default workspace
  `default.ge-workspace`) are not allowed. The name cannot be written in the settings file, because the file's location depends on it.
- One process opens one mail name (to use two names at once, start another gemail).
- With the name gemail, the state goes to the same `~/.local/state/gemail` as the state of bin/gemail's ge itself
  (`default.ge-workspace`, `marks.json` …), but the file names do not overlap.

## 6. Starting and quitting

1. (Mode A) Keep `bin/imapprovider` running (4.2).
2. Start `bin/gemail` (same as ge; `bin/gemail <file>` and directories also work).
3. Switch to the mail screen with `ESC x mail`. The mail screen lives in a workspace of its own (`<name>.ge-workspace` in the
   state directory) and is not added to ge's default editor workspace. Accounts are loaded and connected at this point (ge's
   startup is not slowed down). Go back to the previous screen with C-x p (switching workspaces and RootTrees).
4. Quit as in ge (`C-x C-c`). The layout of the mail screen and the selected mailbox, message and draft being written are saved
   to `<name>.ge-workspace` (like ge's autosave, every 5 seconds and on exit). Starting `bin/gemail` (or `ge --exe-name gemail`)
   **without arguments** next time brings back the previous mail screen (same as passing `<name>.ge-workspace` with `--work`).
   - When the executable name is not gemail (e.g. `ge`), or when files, directories, `--work`, `--default-work` or standard input
     are given, it behaves as plain ge (open the mail screen with ESC x mail).
   - The first start without `<name>.ge-workspace`, and `GEMAIL_NO_RESTORE=1 bin/gemail`, start with a new screen.
   - When two gemail processes use the same state directory at once (bin/gemail and ESC x mail from a ge, for example), only
     the first one uses `<name>.ge-workspace` (lock `<name>.ge-workspace.lock`). The other one says the mail screen is not saved
     and writes it to a temporary file (`workspace-tmp/` in the state directory, deleted after 12 hours).
   - This is a behavior of the gemail-enabled ge only (ge itself is unchanged).

## 7. The screen and main keys

`ESC x mail` switches to the mail screen (RootTree `mail`): three columns from the left, mailboxes, message list and message
(at first about 19%, 39% and 42% of the width; a split you adjust is saved in the workspace and restored next time).
Move between windows with `C-x o` as in ge. `ESC x mail-new` writes a new message.

The row at the bottom of each window (below the mode line, the key hint row) shows the main keys usable there now. The full
list opens with `?` in the mailbox, list and address book windows, and with `C-c ?` in the message and compose windows. It
appears in the minibuffer: type to filter, Enter runs the key's action, C-g closes. `ESC x mail-key-hints` shows / hides the
hint row. Every key and command: [keys.md](keys.md).

| Window | Frequent keys |
|---|---|
| Mailboxes | the cursor shows the mailbox in the list, Enter go to the list window, f filter, u only with unread, Insert create, Delete delete, F2 rename, m move, M-c reconnect, M-n new |
| List | the cursor shows the message, Enter go to the message window (marks it read), Space mark, m move, d delete, f filter, s search, M-r reply, M-a reply all, M-f forward, M-n new, u read / unread, U unread only, ! flag, o / O sort |
| Message | Space half page down, M-h all headers, M-t HTML / text, C-c C-s save attachment, C-c C-o open attachment / URL, M-r M-a M-f reply / reply all / forward |
| Compose | C-c C-c send, C-x C-s save (file and Drafts), C-c C-a attach, C-c C-w signature, C-c C-t template, C-c C-k discard, C-c Tab (F3) or "," on To / Cc / Bcc lines completes addresses, C-c Tab (F3) on the From line switches the sender to another account |

`M-` can also be typed with `ESC` first (M-r is ESC r).

Selecting a draft, replying or writing a new message replaces the message window with the compose window (no split). Sending
or discarding goes back to the message. Selecting another message in the list while a draft is unfinished keeps the compose
window (you are told on the echo line). The files of the message and compose windows are `.eml`, colored by ge's language mode
Mail (headers, addresses, quotes, signature).

A draft in the compose window is text like this (headers you can write: From, To, Cc, Bcc, Reply-To, Subject, Importance,
Disposition-Notification-To, Attach). The Cc, Bcc, importance, read-receipt request and signature to always insert are set with
`[compose]` and `[[signature]]` of accounts.toml, and templates with `[[template]]` (1.5 to 1.7 of [configuration.md](configuration.md)).
On a header error when sending or saving, the cursor moves to that line and the reason is shown on the echo line. Before
sending, the recipients and warnings (no subject, attachment mentioned but missing, external domains, duplicates) are shown
and you confirm with y/n.

```
From: Taro Yamada <me@example.jp>
To: Sato <sato@example.jp>
Subject: About the quotation
Attach: ~/doc/quotation.pdf

Body
```

The address book (vCard) opens in its own window with `ESC x mail-contacts` (f filter, Enter edit, M-n new, d delete,
m mail the marked people, ? all keys). Editing uses a simple form "Name: / Email: / Org: / Tel: / Tags: / Note:", and saving
(C-x C-s) writes it back to the vCard. Groups are tags (hierarchical like `Sales/Team1`).

Details of each window: [leaf.md](leaf.md).

## 8. Logs and the state directory

| What | Location |
|---|---|
| gemail state | `$GEMAIL_STATE_DIR`, otherwise `$XDG_STATE_HOME/<name>` regardless of the executable name, otherwise `~/.local/state/<name>` (default name gemail) |
| gemail log | `gemail.log` in the state directory (connection failures, authentication failures, successful connections; not written to standard error so as not to break the screen) |
| Mailbox maps and send jobs | `accounts/<id>/` in the state directory |
| Drafts being written and temporary attachment files | `compose/` in the state directory (drafts are `.eml` and `.json`, mode 600; deleted when sent or discarded) |
| Files shown by the message window | `preview/` in the state directory (mode 444; deleted when the window closes) |
| Attachments opened with C-c C-o | `open/` in the state directory (mode 600; deleted after 12 hours, the next time one is opened) |
| Workspace of the mail screen | `<name>.ge-workspace` in the state directory (lock `<name>.ge-workspace.lock`) |
| ge's workspace | `<ge state directory>/default.ge-workspace` (ge's state directory is `~/.local/state/<executable name>`; the mail screen is not in it) |
| Provider log | standard error of the Provider (`journalctl --user -u imapprovider` under systemd) |
| Provider cache | `~/.local/state/imapprovider/cache/` (`cache_dir`) |
| POP3 UIDL maps | `<Maildir>/gemail-pop3/<name>.json` |

## 9. Troubleshooting

| Symptom | Cause and remedy |
|---|---|
| The account row stays "connecting…" / "offline, reconnecting in 12s" | Cannot connect to the server. Selecting the account shows the reason on the mode line (`connection refused`: nothing is listening; in mode A check that `bin/imapprovider` runs and that the ports of `listen` and `imap.server` match. `i/o timeout`: address or firewall). It is also in `gemail.log`. M-c reconnects now |
| "authentication error" | Wrong user name or password. In mode A check that `imap.username` equals the Provider's `[[users]] name`, and that the password is the one given to `hash-password`. It is not retried automatically; after fixing it, press M-c |
| Sending says "secret-tool is not installed" | `keyring = true` but secret-tool is missing. Use `password_file` or `password_env` instead |
| "unknown keys" on the mail screen | The settings file has an unknown key (check the spelling) |
| accounts.toml was fixed but sending still uses the old server | The settings read first stay in use. Reload with `ESC x mail-reload-config`. Retrying a failed send with `ESC x mail-send-retry` uses the server of the current settings, but the sender stays as when the message was written; if you fixed `address`, write the message again |
| A send failure message | It names the account, the SMTP server and the stage (connect, TLS, STARTTLS, EHLO, authentication, MAIL FROM, RCPT TO, DATA, saving to Sent). It follows the UI language: "account home (Home), SMTP host:port: failed at <stage>: …". At the connect stage check the server name and port; at TLS, the certificate; at authentication, username and password |
| "password_file is empty", "needs exactly one of password, password_env, password_file, keyring" | No password is given, or two or more are |
| "mode provider needs a loopback imap server" | `mode = "provider"` but imap.server is not 127.0.0.1 or similar. For an external server use `mode = "external"` |
| The Provider does not start: "plaintext IMAP is allowed only on a loopback address" | `listen` is not loopback but there is no `[tls]` |
| Always "authentication error" in mode A | The template's `password_hash` (`REPLACE.WITH…`) has not been replaced with the output of `hash-password` |
| Slow because of unused sample accounts (example.jp etc.) | Accounts that cannot connect keep reconnecting. Other accounts are not blocked, but remove unused ones from accounts.toml |

How to run the tests: [development.md](development.md).
