# Automatic sorting (rules.toml)

日本語: [rules.ja.md](rules.ja.md)

Moves incoming mail to mailboxes chosen by sender, recipients, subject, body and headers, and marks it read, flagged or with
keywords. There is one rules file, used by both the IMAP Provider (when fetching with POP3) and gemail (new mail of
external IMAP accounts).

## Location

`rules.toml` in the directory of `accounts.toml`. Usually `~/.config/gemail/rules.toml` (with another mail name,
`~/.config/<name>/rules.toml`; with `GEMAIL_CONFIG`, next to that accounts.toml). The template is
[contrib/config/rules.toml.en](../contrib/config/rules.toml.en) (Japanese comments: `.ja`).

```bash
install -m 600 contrib/config/rules.toml.en ~/.config/gemail/rules.toml
```

Without the file there are no rules (nothing happens).

## Where rules are applied

| When | Who applies them | Name compared with `account` of a rule |
|---|---|---|
| The IMAP Provider fetched mail with POP3 | the Provider (puts it in the destination instead of INBOX) | `rules_account` of `[[pop3]]` (default `name`) |
| New mail arrived in the INBOX of an external IMAP account (`mode = "external"`) | gemail (while the mail windows are open) | the account `id` |
| `R` / `ESC x mail-apply-rules` (in the list window) | gemail (existing mail) | the `id` of the account of the listed mailbox |

- The Provider reads `rules_file` of `imapprovider.toml` (default `rules.toml` in the directory of the configuration file;
  `"off"` disables it). It checks for changes (modification time and size) at every fetch. If the file is broken, the
  previous rules stay in use and the reason is logged.
- A missing destination mailbox is created and subscribed. If it cannot be created, the mail goes to INBOX (logged).
- If a fetch stops halfway, the next fetch finishes the delivery to the recorded destination with the same flags (no
  duplicates, no loss; [pop3-smtp.md](pop3-smtp.md)).
- The Provider log shows the matching rules and the destination, e.g. `isp: rules [invoices]: Work.Billing`.

### gemail: new mail of external IMAP accounts

- Once the mail windows are open and the configuration is read, gemail watches the INBOX of the external IMAP accounts
  and applies the rules to arriving mail on the server (MOVE, flags, keywords). The echo line shows e.g.
  `work: sorted 2 new messages (Work/Billing 1, ML 1)`, and `gemail.log` shows the matching rules and destination of
  each message. If it does not fit the echo line, the destinations with the fewest messages are folded into "N more places"
  (and if it is still too long, the end is cut with …).
- A mark of how far it got is kept in `<account>/autosort.json` in the state directory. Mail that arrived while gemail was
  closed is sorted the next time it opens (and after reconnecting). **The first time, existing mail is left alone** (use
  `mail-apply-rules` for it). At most the 1000 newest messages are looked at in one go.
- The rules file is checked for changes every time (no need to reopen gemail). If it is broken, the previous rules stay
  in use and the reason is shown on the echo line.
- gemail does not sort new mail of Provider accounts (`mode = "provider"`); the Provider does so when fetching with POP3.

### `R` / `ESC x mail-apply-rules`: existing mail

In the list window, applies the rules to the marked messages (or all messages of the listed mailbox). It first shows the
counts and destinations, e.g. `Sort 15 of 120 messages (Work/Billing 9, ML 6, flags etc. on 3)?`, and moves them on `y`.
Read / flagged state and keywords already present are not counted, and messages already in the destination stay where they are. A message marked as not
junk (`$NotJunk`) is never moved to the junk mailbox by a rule (also when it is new mail). Not available for search results.

When the window is too narrow for the question, the minibuffer shows only `Sort 15 of 120 messages?`, and a popup below it
lists Yes, No and the details (count per destination, number of messages whose read state etc. change), one per line. Type
`y` or `n`, or choose Yes / No and press Enter (C-g is No). The result text is shortened in the same way when it does not fit.

Afterwards, `z` in the list window (`mail-undo`) undoes the moves together with the read state, flag and keyword changes.

## With the spam filter

When the local spam filter ([spam.md](spam.md)) is in use, the rules come first, and the filter judges only the mail that no
rule gave a destination with `move`. To always keep some mail in the Inbox, write a rule with `move = "INBOX"`.

## Format

```toml
[[rule]]
name = "invoices"                    # for display and logs (optional)
account = "home"                     # required: the account it applies to ("account" below)
match = "all"                        # all conditions in if (all, default) or any one (any)
stop = true                          # do not look at later rules after this one matched
[rule.if]
from = ["*@billing.example.com"]
subject = ["invoice", "bill"]
body = ["amount due", "payment"]
[[rule.if.header]]
name = "X-Billing"                   # without value: "if this header exists"
[rule.unless]                        # if any one of these matches, the rule is not applied
subject = ["re:^(re|fwd):"]
[rule.then]
move = "Work/Billing"                # destination (levels separated by /)
seen = true                          # mark read (unchanged when omitted)
flagged = true                       # flag
keywords = ["$billing"]              # keywords
```

### Account (`account`, required)

The name it is compared with is in the table of "When" above. If any rule has no `account`, the whole file is an error (the
previous rules stay in use; right after a start there are none, and mail fetched with POP3 goes to INBOX).

| Form | Applies to |
|---|---|
| `account = "home"` | only `home` |
| `account = ["home", "work"]` | the listed ones. When several accounts share one Maildir, list all of them |
| `account = "*"` | all accounts (`move` is not rewritten when a folder is moved) |

`account` used to be optional, and a rule without it applied to every account. Write `account = "*"` for the same behaviour.
The Provider compares it with `rules_account` (default: `name` of `[[pop3]]`), so set that when it differs from the account `id`.

### When a folder is moved

When a folder is moved with `m` in the mailbox window, every `move` that points to it or below it is rewritten to the new
place. Only the values of `move` change; comments and order stay. The file as it was is kept in `rules.toml.bak` (one copy).

- Only rules whose `account` is limited to the account of the folder are rewritten (accounts using the same user on the same
  server count as one). Rules that also cover other accounts, or `"*"`, are left alone, because the destination in the other
  accounts would change too; the echo line says how many.
- If the file cannot be rewritten (it is broken, for example) it is left as it is and the echo line says why. The folder has been moved.
- Mail matching a rule that still has the old place creates the folder there again.
- F2 (rename), and folders moved or renamed outside gemail, are not followed.

### Conditions (`[rule.if]` and `[rule.unless]`)

| Key | Compared with |
|---|---|
| `from` / `to` / `cc` | addresses and display names of that header (either may match; names decoded from RFC 2047) |
| `to_or_cc` | either To or Cc |
| `subject` | the subject (decoded) |
| `body` | the body: either text/plain, or the text of HTML without tags |
| `name` and `value` of `[[rule.if.header]]` | any header (List-Id …). `value` may be one string or an array. Without it, only the presence of the header is checked |

- Any one value of a field is enough. Fields are combined with `match = "all"` (all of them) or `"any"` (any one).
  `body` is one condition like the others: with `from` and `body`, `all` needs both to match and `any` needs either.
- If any one field of `[rule.unless]` matches, the rule is not applied.
- How to write values (case-insensitive):

  | Form | Meaning | Example |
  |---|---|---|
  | plain text | substring | `"invoice"` |
  | contains `*` or `?` | wildcard (matched against the whole value) | `"*@example.com"` |
  | starts with `re:` | regular expression (Go regexp) | `"re:^\\[dev\\]"` (a TOML string, so double the `\`) |

### The body (`body`)

- Only the first 256 KiB of the source is examined. Attachments (text files too), text in images and encrypted bodies are not.
- Plain text (substring) also matches words split by a line break. Regular expressions and wildcards see the line breaks as
  they are: write `re:(?m)^` for the start of a line and `\\s*` for a possible break. A wildcard is matched against the whole
  body, so write `"*word*"`.
- Words in quoted replies and signatures match too. With short words, combine with `from` and so on, using `match = "all"`.
- The body is read only when the result of a rule with `body` depends on it (not when another condition already failed with
  `all`, or already matched with `any`: reading would not change the result). Without rules using `body` it is never read. On
  external IMAP accounts each read is a request to the server, so `R` on a large mailbox takes time.
- If the body cannot be read, the message is not moved blindly (POP3 fetching leaves it in the Inbox and logs it; gemail stops
  and reports it; new mail is tried again at the next arrival or reconnection).

### Actions (`[rule.then]`)

| Key | Action |
|---|---|
| `move` | destination (levels separated by /, like `Work/Billing`). The first matching rule's destination is used |
| `seen` | `true` marks read (`false` leaves it unread; unchanged when omitted) |
| `flagged` | `true` flags |
| `keywords` | keywords (`$`, letters, digits, `_ . -`). Those of every matching rule are added |

- Rules are applied from the top. After a matching rule with `stop = true`, later rules are not looked at.
- For `seen` and `flagged`, a later matching rule overrides an earlier one.
- Unknown keys, rules without conditions, rules without actions and broken regular expressions are errors (the rule and
  the place are reported).

## Not supported

- Conditions on date, size or attachment contents, forward / auto-reply / delete actions (the parts of Sieve that do these).
- Exporting to the server's Sieve (ManageSieve).
