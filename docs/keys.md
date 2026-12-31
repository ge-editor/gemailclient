# Keys

Keys of each mail window (`?` shows the same list in every window). Moving between, splitting and closing windows
(`C-x o`, `C-x 2`, `C-x 0` …), ge's own ESC x commands and the editing keys in the message and compose windows are those of ge.
`M-x` means `Alt+x` or `ESC x`.

This list is checked against the window definitions by the tests. After changing keys, regenerate it with
`(cd leaf && GEMAIL_UPDATE_DOCS=1 go test -p 1 ./...)`. 日本語: [keys.ja.md](keys.ja.md)

## ESC x commands

Commands available everywhere. Commands of each window are listed with that window below.

<!-- keys:global -->
| Command | What it does |
|---|---|
| `mail` | Switch to the mail screen (RootTree "mail"); create it with three windows if missing. With a name (mail work), switch to that mail name |
| `mail-switch` | Switch the mail name (settings, state, address book and screen; Tab completes) |
| `mail-new` | Write a new message (on the mail screen) |
| `mail-send` | Send this message |
| `mail-save-draft` | Save the draft (file and Drafts) |
| `mail-attach` | Attach a file |
| `mail-discard` | Discard the message |
| `mail-insert-group` | Add everyone of an address-book group (tag) as recipients |
| `mail-insert-signature` | Choose a signature and insert it |
| `mail-insert-template` | Choose a template and insert it into the body |
| `mail-save-eml` | Save the source of the whole mail as an .eml file (in a source buffer, that mail) |
| `mail-contacts` | Show the address book (an argument filters; #tag) |
| `mail-contact-edit` | Open an address-book contact (vCard) in the editor; create it if missing |
| `mail-key-hints` | Show / hide the key hint row at the bottom of the mail windows |
| `mail-reload-config` | Reload accounts.toml and rebuild only changed accounts (keep the current ones on error) |
| `mail-fix-permissions` | Check the permissions of settings, password, state and address-book files and directories, and remove group / other access |
<!-- /keys:global -->

## Keys per window

<!-- keys:dir -->
```text
Keys of the mailbox window

[Mailboxes]
  Enter                       open
  f                           filter
  + / Right                   expand
  - / Left                    collapse
  M-n                         new
  Tab                         subscribed only
  u                           with unread only
  M-c                         reconnect
  Insert                      create
  Delete                      delete
  F2                          rename
  m                           move
  S                           subscribe / unsubscribe
  C-l                         reload

[Cursor]
  Down / C-n / j              down
  Up / C-p / k                up
  PgDn / C-v                  next page
  PgUp / M-v                  previous page
  Home / ESC <                top
  End / ESC >                 bottom

[While typing a filter (f starts)]
  Enter / C-g                 leave the input (keep the filter)
  Backspace / C-h             delete a character
  C-u                         clear all (remove the filter)

[Other]
  ?                           all keys
  ESC x mail-reload-config    reload the settings (accounts.toml)
  ESC x mail-fix-permissions  fix the permissions of settings and state files
```

ESC x commands (in this window)

| Command | What it does |
|---|---|
| `mail-dir-refresh` | Reload the list of mailboxes |
| `mail-create-mailbox` | Create a mailbox under the selected one |
| `mail-delete-mailbox` | Delete the selected mailbox |
| `mail-rename-mailbox` | Rename the selected mailbox |
| `mail-move-mailbox` | Move the selected mailbox, with those under it, to another place |
| `mail-toggle-subscribe` | Subscribe to / unsubscribe from the selected mailbox |
| `mail-toggle-subscribed-only` | Show only subscribed mailboxes / show all |
| `mail-compose` | Write a new message from the selected account |
| `mail-connect` | Reconnect the selected account now |
<!-- /keys:dir -->

<!-- keys:list -->
```text
Keys of the list window

[Messages]
  Enter                 open
  Space / C-@           mark
  m                     move
  d                     delete
  f                     filter
  s / C-s               search

  M-r / ESC r           reply
  M-a / ESC a           reply all
  M-f / ESC f           forward
  M-n / ESC n           new

  u                     read/unread
  !                     flag
  c                     copy
  o                     sort key
  O                     ascending / descending
  U                     unread only
  R                     apply the sorting rules (marked, or all in this mailbox)
  J                     junk / not junk (from Junk: back to the Inbox; marked J: clears the mark)
  z / C-_               undo moving messages (move, delete, junk, sorting; C-/)
  S                     search the whole account
  b                     leave the search
  M-e                   expunge deleted messages
  C-c C-b               add to address book
  C-l                   reload

[Cursor]
  Down / C-n / j        down
  Up / C-p / k          up
  PgDn / C-v            next page
  PgUp / M-v            previous page
  Home / ESC <          top
  End / ESC >           bottom

[While typing a filter (f starts)]
  Enter / C-g           leave the input and return to the list (keep the filter)
  Backspace / C-h       delete a character
  C-u                   clear all (remove the filter)

[Other]
  ?                     all keys
```

ESC x commands (in this window)

| Command | What it does |
|---|---|
| `mail-list-refresh` | Reload the list |
| `mail-delete` | Delete the selected (marked) messages (to Trash by default) |
| `mail-toggle-seen` | Toggle read / unread |
| `mail-toggle-flagged` | Toggle the flag |
| `mail-toggle-mark` | Mark / unmark the selected message |
| `mail-move` | Move messages to another mailbox |
| `mail-undo` | Undo the last operation that moved messages (move, delete, junk / not junk, sorting); again for the one before |
| `mail-copy` | Copy messages to another mailbox |
| `mail-sort` | Change the sort key |
| `mail-sort-reverse` | Reverse the order |
| `mail-search` | Search this mailbox |
| `mail-search-account` | Search all mailboxes of the account |
| `mail-list-back` | Return from the search results to the mailbox |
| `mail-compose` | Write a new message |
| `mail-reply` | Reply |
| `mail-reply-all` | Reply to all |
| `mail-forward` | Forward |
| `mail-contact-add` | Add the sender / recipients to the address book (tags group them) |
| `mail-expunge` | Expunge messages marked \Deleted |
| `mail-apply-rules` | Apply the sorting rules (rules.toml) to existing messages (the marked ones, or all in this mailbox; shows counts and destinations to confirm) |
| `mail-dedupe` | Delete duplicate messages, keeping the one that arrived first (among the marked ones, or all in this mailbox; shows the count to confirm) |
| `mail-dedupe-account` | Check each mailbox of the account and delete the duplicates within it (not Trash and Drafts; shows the counts to confirm) |
| `mail-mark-copies` | Mark the unread messages whose same message arrived earlier in Trash or another mailbox (finds mail that came back by being fetched again; moves nothing) |
| `mail-toggle-junk` | Mark the selected (marked) messages as junk; in the junk mailbox, or when marked J, as not junk |
| `mail-junk` | Mark the selected (marked) messages as junk and move them to the junk mailbox |
| `mail-not-junk` | Mark the messages as not junk and move them back to the Inbox |
| `mail-spam-train` | Train the local spam filter with the marked messages (or all in this mailbox), as junk or as good mail |
| `mail-spam-why` | Judge the selected message with the local spam filter and show its score and the words that counted |
<!-- /keys:list -->

<!-- keys:preview -->
```text
Keys of the message window

[Messages]
  M-r                   reply
  M-a                   reply all
  M-f / C-c C-f         forward
  M-n                   new
  Space                 half page down
  C-c C-o               open attachment / URL
  C-c C-s               save attachment / .eml
  M-t                   HTML / text
  M-h                   all headers
  C-c C-u               mark unread
  ! / C-c C-t           flag
  Delete / C-c C-d      delete
  C-_                   undo moving messages (move, delete, junk, sorting; C-/)
  C-c C-v               show the source
  C-c C-l               load the rest of the body
  C-c C-b               add to address book

[ge editor keys (common ones)]
  C-s                   search in the message
  C-Space               start a selection
  M-w                   copy
  C-x o                 other window
  M-u                   list of marks (ge)
  M-p                   open a file (ge quick open)

[Other]
  C-c ?                 all keys
```

ESC x commands (in this window)

| Command | What it does |
|---|---|
| `mail-preview-refresh` | Reload the message |
| `mail-toggle-headers` | Show all headers / only the main ones |
| `mail-toggle-html` | Switch between the HTML body (as text) and the text/plain body |
| `mail-save-attachment` | Save an attachment |
| `mail-mark-unread` | Mark as unread |
| `mail-toggle-flagged` | Toggle the flag |
| `mail-delete` | Delete this message |
| `mail-undo` | Undo the last operation that moved messages (move, delete, junk / not junk, sorting); again for the one before |
| `mail-reply` | Reply |
| `mail-reply-all` | Reply to all |
| `mail-forward` | Forward |
| `mail-contact-add` | Add the sender / recipients to the address book (tags group them) |
| `mail-raw` | Show the source of the mail (base64 blocks folded) |
| `mail-raw-full` | Show the whole source of the mail (no limit, nothing folded) |
| `mail-load-all` | Load the part of the body left out by the limit |
<!-- /keys:preview -->

<!-- keys:compose -->
```text
Keys of the compose window

[Messages]
  C-c C-c               send
  C-x C-s               save draft
  C-c C-k               discard
  C-c C-a               attach
  C-c C-o               open attachment (Attach: line; elsewhere a URL)
  C-c C-s               save the attachment elsewhere (Attach: line)
  C-c Tab / F3          complete the address
  C-c C-r               group
  C-c C-w               signature
  C-c C-t               template

[ge editor keys (common ones)]
  C-s                   search
  C-Space               start a selection
  M-w / C-w             copy / cut
  C-y                   paste
  C-x i                 paste from the clipboard
  C-_                   undo (C-/)

[Other]
  C-c ?                 all keys
```

ESC x commands (in this window)

| Command | What it does |
|---|---|
| `mail-send-retry` | Retry a failed send |
| `mail-send-force` | Resend a message whose delivery is unknown, accepting it may arrive twice |
<!-- /keys:compose -->

<!-- keys:contacts -->
```text
Keys of the address book window

[Contacts]
  Enter                 edit
  f                     filter
  Space / C-@           mark
  m                     write mail
  M-n                   new
  d / Delete            delete
  t                     tags
  c                     copy the address
  E                     open the vCard
  C-l                   reload

[Cursor]
  Down / C-n / j        down
  Up / C-p / k          up
  PgDn / C-v            next page
  PgUp / M-v            previous page
  Home / ESC <          top
  End / ESC >           bottom

[While typing a filter (f starts)]
  Enter / C-g           leave the input (keep the filter)
  Backspace / C-h       delete a character
  C-u                   clear all (remove the filter)

[Other]
  ?                     all keys
```

ESC x commands (in this window)

| Command | What it does |
|---|---|
| `mail-contacts-refresh` | Reread the address book |
| `mail-contact-new` | Create a contact |
| `mail-contact-delete` | Delete contacts |
<!-- /keys:contacts -->

