# Local spam filter (spam.toml)

日本語: [spam.ja.md](spam.ja.md)

Learns which words appear in the mail you mark as junk and in your good mail, and scores new mail (0 to 1; closer to 1 is
more like junk). The learned data is one local SQLite file; no mail is sent anywhere. All accounts share the same data.

If you only want to use the verdict of your mail server (`X-Spam-Flag` and so on), you do not need this filter: a
[sorting rule](rules.md) on that header is enough. With both, this filter sees only the mail that no rule gave a destination.

## Getting started

1. Install the settings. Without this file nothing is judged or learned.

   ```bash
   install -m 600 contrib/config/spam.toml.en ~/.config/gemail/spam.toml
   ```

2. Train it. Open the junk mailbox, `ESC x mail-spam-train`, and choose "as junk"; open a mailbox that has only good mail
   (an archive, for example) and choose "as good mail". Until there are **50 of each** (`min_messages`) no message is
   marked or moved; scores only go to the log.
3. The list then shows `J` (judged as junk) and `?` (unsure). When it is wrong, correct it with the `J` key; it learns:
   on mail marked `J` it clears the mark and learns it as good (nothing is moved), on mail without a mark or with `?` it
   marks it as junk. To agree with a `J` mark and move the message to the junk mailbox, use `ESC x mail-junk`.
4. After a while without mistakes, set `mode = "move"` to move junk to the junk mailbox automatically.

## Verdicts and marks

| Verdict | Score (default) | `mode = "score"` | `mode = "move"` |
|---|---|---|---|
| Junk | 0.99 or more | stays in the Inbox with the keyword `$AutoJunk` (`J` in the list) | moved to the junk mailbox (with `$AutoJunk`) |
| Unsure | in between | stays in the Inbox with the keyword `$MaybeJunk` (`?` in the list) | same |
| Good | 0.45 or less | nothing | nothing |

The marks use the same column as `D` (deleted) and `d` (draft), which are shown first.

These are not judged:

- Mail given a destination by a sorting rule. A rule with `move = "INBOX"` always keeps its mail in the Inbox.
- Mail from senders in the address book (`trust_contacts`). A sender can be forged, so when `auth_server` is set and that
  server reported an authentication failure (SPF, DKIM or DMARC), the message is judged anyway.
- On external IMAP, mail that already has `$Junk` or `$NotJunk`.

Mail is judged in these two places. Existing mail is never judged in bulk (`R`, applying the rules, does not judge either).

| When | Judged by |
|---|---|
| The IMAP Provider fetches with POP3 | the Provider (marks and destination are decided before delivery to the Maildir) |
| Mail arrives in the Inbox of an external IMAP account | gemail (while the mail screen is open; mail that arrived while closed is judged at the next start) |

If judging fails, the message goes to the Inbox and the reason to the log. Fetching never stops for it.

## Learning

| Operation (list window) | What is learned |
|---|---|
| `J`, `mail-junk`, `mail-not-junk` | Junk when marking, good when unmarking (learned before the move; the filter's marks are removed) |
| `z`, `mail-undo` | Undoing `J` also undoes what was learned then (back to not learned, or learned the other way) |
| `mail-spam-train` | The marked messages (or all in this mailbox), as junk or as good mail, as you choose. Nothing is moved |
| `mail-spam-why` | Nothing. Shows the score of the selected message and the words that counted, in a read-only window |

- The same message counts once however often it is learned. Learning it the other way undoes the first.
- The filter never learns from its own verdicts, so mistakes do not pile up.
- `mail-spam-train` skips drafts, messages marked deleted, messages marked the other way (`$Junk` or `$NotJunk`), and,
  when learning good mail, `$AutoJunk`.
- `$Junk` and `$NotJunk` set by other mail programs are not learned automatically (use `mail-spam-train`).

## Settings (spam.toml)

Put it in the directory of `accounts.toml`. The IMAP Provider reads `spam_file` of `imapprovider.toml` (default `spam.toml` in the
same directory, `"off"` to disable). Changes apply to the next message judged or learned. If the file is broken, the
previous settings stay in use and the reason goes to the log.

| Key | Default | Meaning |
|---|---|---|
| `mode` | `"score"` | `score` only marks, `move` moves junk, `off` neither judges nor learns |
| `spam_cutoff` | `0.99` | Junk when the score is this or more |
| `ham_cutoff` | `0.45` | Good when the score is this or less |
| `min_messages` | `50` | How many junk and how many good messages must be learned before marking starts |
| `trust_contacts` | `true` | Do not judge mail from senders in the address book |
| `contacts` | the default address book | Location of the address book. If you change `[addressbook] path` in `accounts.toml`, write it here too for the Provider |
| `auth_server` | none | Server whose `Authentication-Results` are trusted (the first word of that header from your receiving server). Not used when empty |
| `db` | `spam.db` in the state directory | Location of the learned data |

The learned data is in `~/.local/state/<name>/spam.db` by default (`<name>` is the name of the directory of the configuration file;
below `GEMAIL_STATE_DIR` or `XDG_STATE_HOME` if set). If gemail and the Provider run with different environments, set `db`.

## Learned data

- gemail and the IMAP Provider can use the file at the same time (SQLite WAL). Do not put it on a network disk.
- It holds words, their counts, and a SHA-256 of each learned message. No message text, but the words are readable, so
  the file is created with mode 0600.
- To start over, stop gemail and the Provider, delete `spam.db`, `spam.db-wal` and `spam.db-shm`, and train again. The same
  applies after an upgrade that changes how words are taken: data that does not match is refused with an error.

## How it works

The `spam` package.

- Words: subject (`s:`), sender (`f:`, `fn:`), body (`b:`), hosts in URLs (`u:`), sender authentication (`a:`), presence of
  headers (`h:`), and shape such as HTML only or attachment types (`x:`). Text is normalized with NFKC; Japanese is cut into pairs of
  characters, and runs of hiragana only are dropped. Attachments are not read. Only the first 256 KiB of the source is used.
- Score: up to 150 words whose probability (with Robinson's correction) is far from 0.5, combined with Fisher's method
  (the family of bogofilter and SpamBayes).
- A learned message is identified by the SHA-256 of the first 256 KiB of its source with LF line ends. Message-ID can be
  forged and is not used.
- Words seen only once or twice and not for a long time are removed now and then to keep the file small.
