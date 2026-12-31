# Configuration reference

日本語: [configuration.ja.md](configuration.ja.md)

gemailclient has two configuration files (plus the optional sorting rules, `rules.toml`, and spam filter, `spam.toml`). Both are TOML, and **unknown keys are an error** (so that typos are noticed).

| File | Used by | Default location |
|---|---|---|
| `accounts.toml` | gemail (ge with the mail windows) | `~/.config/<name>/accounts.toml` (`<name>` is the "mail name" below, `gemail` by default) |
| `imapprovider.toml` | IMAP Provider (mode A only) | `~/.config/gemail/imapprovider.toml` (change with `-config`) |
| `rules.toml` (optional) | Automatic sorting rules (shared by gemail and the IMAP Provider; see [rules.md](rules.md)) | The directory of `accounts.toml` (the Provider can change it with `rules_file`) |
| `spam.toml` (optional) | Local spam filter (shared by gemail and the IMAP Provider; see [spam.md](spam.md)) | The directory of `accounts.toml` (the Provider can change it with `spam_file`) |

`~/` is replaced with your home directory. Keep configuration and password files readable only by you (0600).
`ESC x mail-fix-permissions` and `imapprovider check-permissions [--fix]` check the permissions.

Templates with every key are in [contrib/config/](../contrib/config/) (`*.toml.en` with English comments, `*.toml.ja` with
Japanese comments). Copy them:

```bash
mkdir -p ~/.config/gemail
install -m 600 contrib/config/accounts.toml.en ~/.config/gemail/accounts.toml
install -m 600 contrib/config/imapprovider.toml.en ~/.config/gemail/imapprovider.toml   # mode A only
```

The tests compare the keys of the templates and of this document with the configuration definitions (a mismatch fails the tests).

---

## 1. accounts.toml

### 1.1 `[[account]]` (accounts; may be repeated)

| Key | Value | Default | Meaning |
|---|---|---|---|
| `id` | string (starts with a letter or digit; letters, digits and `. _ -`) | required | Short name of the account, also used for names in the state directory. Must be unique |
| `name` | string | — | Name shown on screen |
| `address` | mail address | — | Default sender. Required when `[account.smtp]` exists |
| `from_name` | string | — | Sender's name |
| `mode` | `provider` / `external` | `external` | `provider`: the IMAP Provider on this machine (mode A; the server must be loopback). `external`: an external IMAP server (mode B) |
| `delete` | `trash` / `mark` / `expunge` | `trash` | How to delete: move to Trash / only set `\Deleted` / set it and expunge at once |
| `watch` | array of strings | `["INBOX"]` | Mailboxes watched for new mail. The first by IDLE, the rest by polling |
| `trash` | string | `"Trash"` | Name to create when there is no Trash mailbox (SPECIAL-USE `\Trash`) |
| `sent` | string | `"Sent"` | Name to create when there is no Sent mailbox (`\Sent`) |
| `send_charset` | `utf-8` / `iso-2022-jp` | `utf-8` | Charset of sent mail. A message with characters ISO-2022-JP cannot represent (𠮷, emoji …) is sent as UTF-8, and you are told after sending |
| `hide_mailboxes` | `true` / `false` | `false` | `true` leaves this account out of the mailbox window. Display only: sending, From completion, the sender chosen for replies, watching for new mail and so on do not change. When several accounts share one Maildir, write it on all but one |

### 1.2 `[account.imap]` (required) and `[account.smtp]` (optional; without it the account does not send)

| Key | Value | Default | Meaning |
|---|---|---|---|
| `server` | `host:port` | required | Server |
| `security` | `tls` / `starttls` / `none` | `none` for IMAP with `mode = "provider"`, otherwise `tls` | `none` is allowed only for a loopback server |
| `username` | string | — | Login name |
| `auth` | IMAP: `login` / `plain` / `xoauth2` / `oauthbearer`, SMTP: `plain` / `login` | automatic | Authentication method. **`xoauth2` and `oauthbearer` are accepted, but gemail does not obtain or refresh tokens yet, so the connection fails** (Gmail, Outlook.com and Microsoft 365 are not supported) |
| `password_file` | path | — | File whose first line is the password (trailing newline removed). Make it 0600 |
| `password_env` | environment variable name | — | Use the value of that environment variable as the password |
| `keyring` | `true` / `false` | `false` | Take it from the OS keyring. Linux `secret-tool` (libsecret) only. Attributes `service=gemailclient account=<id> protocol=imap\|smtp` |
| `password` | string | — | Plain-text password. Accepted but discouraged |
| `ca_file` | path | — | Extra trusted CA (for self-signed servers, PEM) |
| `disable_caps` | array of strings | — | IMAP only: extensions not to use (e.g. `["IDLE"]`, for debugging) |

When `username` is set, **exactly one** of `password_file`, `password_env`, `keyring` and `password` is required.
The password is read each time it is needed and is not kept in memory.

### 1.3 `[addressbook]` (optional)

| Key | Value | Default | Meaning |
|---|---|---|---|
| `path` | absolute path or `~/…` | `$XDG_DATA_HOME/<name>/contacts` (default `~/.local/share/<name>/contacts`) | A directory (one vCard file per contact) or a `.vcf` file |
| `ask_on_send` | `true` / `false` | `true` | After sending, ask whether to add recipients that are not in the address book |

### 1.4 `[ui]` (optional)

| Key | Value | Default | Meaning |
|---|---|---|---|
| `language` | `ja` / `en` (forms like `ja_JP.UTF-8` are accepted) | decided from `LC_ALL`, `LC_MESSAGES`, `LANG` | UI language |
| `key_hints` | `true` / `false` | `true` | Show the key hint row at the bottom of each window (also toggled by `ESC x mail-key-hints`) |
| `special_names` | `true` / `false` | `true` | Show INBOX, Drafts etc. with names in the UI language. `false` keeps the server's names |
| `body_limit` | size (`1MiB`, `512KiB`, bytes) | `1MiB` | Most of a message body shown at once in the message window. The rest is left out; `C-c C-l` loads all |
| `html_limit` | size | `2MiB` | Limit for an HTML body |
| `raw_limit` | size | `1MiB` | Limit for the raw view |

### 1.5 `[compose]` and `[account.compose]` (optional; added to mail you write)

`[compose]` is the default for all accounts. Keys written in `[account.compose]` (inside that `[[account]]`) win over it for that
account only (`cc = []`, `bcc = []`, `priority = "none"`, `read_receipt = false`, `signature = ""` turn them off). With nothing written, nothing is added.

| Key | Value | Default | Meaning |
|---|---|---|---|
| `cc` | array of strings (`address` or `Name <address>`) | — | Addresses always put in Cc |
| `bcc` | array of strings | — | Addresses always put in Bcc |
| `priority` | `high` / `normal` / `low` / `none` | `none` | Importance. Unless `none`, the `Importance`, `Priority` and `X-Priority` headers are written |
| `read_receipt` | `true` / `false` | `false` | Request a read receipt (MDN) to the sender's address (`Disposition-Notification-To` header). Whether one is returned is up to the recipient and their mail program |
| `signature` | the `id` of a signature | — | Signature inserted from the start |

They are put into the compose window for new messages, replies, replies to all and forwards, and you can change or delete them for each message. Details are in "Automatic values and signatures" of [leaf.md](leaf.md).

### 1.6 `[[signature]]` (optional; may be repeated)

Chosen with `C-c C-w` in the compose window; it goes in at the cursor.

| Key | Value | Default | Meaning |
|---|---|---|---|
| `id` | string (one line) | `name` | What `signature` in `[compose]` etc. refers to. Must be unique |
| `name` | string (one line) | `id` | Name shown when choosing (one of `id` and `name` is required) |
| `text` | string (`"""` for several lines) | — | The signature. Exactly one of this and `file` |
| `file` | absolute path or `~/…` | — | Signature file (UTF-8, up to 64 KiB). Read each time it is used |

```toml
[compose]
bcc = ["me@example.jp"]
signature = "work"

[[signature]]
id = "work"
name = "Work"
text = """
Taro Yamada
Example Inc.
"""
```

### 1.7 `[[template]]` (optional; may be repeated)

Chosen with `C-c C-t` in the compose window; it goes into the body at the cursor. Unlike a signature, no separator line `-- ` is added.

| Key | Value | Default | Meaning |
|---|---|---|---|
| `name` | string (one line) | required | Name shown when choosing |
| `subject` | string (one line) | — | Subject inserted with it. If there is a subject already, it becomes `template subject; original subject` |
| `text` | string (`"""` for several lines) | — | The text of the template. Exactly one of this and `file` |
| `file` | absolute path or `~/…` | — | Template file (UTF-8, up to 64 KiB). Read each time it is used |

```toml
[[template]]
name = "Shipped"
subject = "Your order has been shipped"
text = """
Dear 

Your order has been shipped.
"""
```

After changing the file, `ESC x mail-reload-config` reloads it (only changed accounts are rebuilt; on error the current settings stay).

---

## 2. imapprovider.toml

### 2.1 Top level

| Key | Value | Default | Meaning |
|---|---|---|---|
| `listen` | `host:port` | `127.0.0.1:1143` | Address to listen on. Without TLS, loopback only |
| `sync_interval` | duration (`10s`, `1m`) | `10s` | How often to look for mail delivered to the Maildir's `new/` by other programs |
| `debug` | `true` / `false` | `false` | Log the IMAP conversation. **Passwords are logged too**; do not use it normally |
| `cache_dir` | path or `"off"` | `$XDG_STATE_HOME/imapprovider/cache` (default `~/.local/state/imapprovider/cache`) | Cache of the message list data (envelope, BODYSTRUCTURE, size): `<cache_dir>/<user>/<mailbox>.cache`. `"off"` keeps nothing on disk |
| `cache_entries` | integer | `20000` | Number of entries cached in memory. Negative = no memory cache |
| `rules_file` | path or `"off"` | `rules.toml` in the directory of this configuration file | Sorting rules applied to mail fetched with POP3 (the same file as gemail; see [rules.md](rules.md)). None if missing. Checked for changes at every fetch; if broken, the previous rules stay in use |
| `spam_file` | path or `"off"` | `spam.toml` in the directory of this configuration file | Spam filter settings for mail fetched with POP3 (the same file as gemail; see [spam.md](spam.md)). Not used if missing |

### 2.2 `[tls]` (optional; without it there is no TLS)

| Key | Value | Meaning |
|---|---|---|
| `cert` | path | Certificate (PEM) |
| `key` | path | Private key (PEM). Make it 0600 |
| `implicit` | `true` / `false` | `true`: TLS from the start (IMAPS), `false`: STARTTLS |

### 2.3 `[[users]]` (users; may be repeated)

| Key | Value | Meaning |
|---|---|---|
| `id` | string | IMAP login name (`username` in `[account.imap]` of accounts.toml). `user` of `[[pop3]]` refers to it, and it names the cache directory. Must be unique. If missing, `name` is used |
| `name` | string (one line) | For display and logs (default `id`) |
| `password_hash` | bcrypt hash | Made with `imapprovider hash-password` (hashes the first line of standard input) |
| `maildir` | absolute path or `~/…` | The user's Maildir (Maildir++, same layout as Dovecot) |

### 2.4 `[[pop3]]` (optional; fetch with POP3 into the Maildir's INBOX, or where the sorting rules say)

| Key | Value | Default | Meaning |
|---|---|---|---|
| `user` | string | required | `id` of the `[[users]]` entry to deliver to |
| `id` | string (letters, digits, `- _ .`) | `name` | File name of the UIDL map (`<Maildir>/gemail-pop3/<id>.json`). Must be unique. Changing it starts a new map, so all mail on the server is fetched again |
| `name` | string (one line) | `id` | For display and logs (one of `id` and `name` is required) |
| `interval` | duration | `5m` | Fetch interval (not 0). `kill -USR1 <pid>` fetches now |
| `server` | `host:port` | required | POP3 server |
| `security` | `tls` / `starttls` / `none` | `tls` | `none` for loopback only |
| `username` | string | required | Login name |
| `password_file` / `password_env` / `password` | | | Password (exactly one; `password` is discouraged) |
| `apop` | `true` / `false` | `false` | Authenticate with APOP |
| `ca_file` | path | — | Extra trusted CA |
| `delete` | `never` / `immediately` / `after_days` | `never` | Whether to delete mail on the server |
| `delete_after_days` | integer | — | Days, when `delete = "after_days"` |
| `rules_account` | string | `id` | Name compared with `account` in the sorting rules. Use the gemail account `id` to share the rules |

Files written before `id` existed (only `name` in `[[users]]`, `[[pop3]]` and `[[signature]]`) keep working as they are.
To change a `name`, first add an `id` **with the same value as the current `name`**. If a different `id` is added to a `[[pop3]]` entry
while the map of the old `name` is still there, nothing is fetched and the log says so, to avoid duplicates. Older versions that do not
know `id` cannot read a file that has it.

---

## 3. Environment variables

| Variable | Used by | Meaning |
|---|---|---|
| `GEMAIL_NAME` | gemail | Mail name (default: the last one used, else `gemail`). Decides where settings, state, address book and screen are |
| `GEMAIL_CONFIG` | gemail | Location of accounts.toml |
| `GEMAIL_STATE_DIR` | gemail | State directory |
| `GEMAIL_NO_RESTORE` | gemail | `1`: do not restore the previous mail screen when started without arguments |
| `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME` | gemail, imapprovider | Base of the default locations |
| `LC_ALL`, `LC_MESSAGES`, `LANG` | gemail | UI language (when `[ui] language` is not set) |
| the variable named by `password_env` | gemail, imapprovider | Password |

## 4. Mail name and locations

The mail name N (default `gemail`, lower case only; `ge` and `default` are not allowed) decides these locations.
Switch with `ESC x mail N` or `ESC x mail-switch`; the last name used is opened at the next start.

| What | Location |
|---|---|
| Settings | `~/.config/N/accounts.toml` |
| State (drafts, send jobs, log, learned spam data …) | `~/.local/state/N/` |
| Address book | `~/.local/share/N/contacts/` |
| Screen layout | `~/.local/state/N/N.ge-workspace` |

## 5. Command line

| Command | Meaning |
|---|---|
| `imapprovider [-config path]` | Start the Provider |
| `imapprovider hash-password` | Print the bcrypt hash of the first line of standard input |
| `imapprovider check-permissions [-config path] [--fix]` | Check permissions of the configuration, key, password files, Maildir root and POP3 maps (`--fix` removes group / other access) |
| `gemail [ge arguments]` | Same as ge. Open the mail screen with `ESC x mail` |
