# Mail Leafs for ge

日本語: [leaf.ja.md](leaf.ja.md)

A document for developers (structure and behavior of the windows). For usage see [getting-started.md](getting-started.md); for the key list, [keys.md](keys.md).

The leaf/ module (`github.com/ge-editor/gemailclient/leaf`) adds the mail screen to ge.
It is the only module allowed to depend on ge. Nothing is added to ge (ge, gecore …).

## Structure

| Package | Role |
|---|---|
| `leaf/maildirleaf` | hierarchy of accounts and mailboxes, unread counts; create, delete, rename, move, subscribe |
| `leaf/maillistleaf` | message list (read, flag, sender, subject, date, attachment, size), sorting, paging, search |
| `leaf/mailpreviewleaf` | shows headers, body and attachment list in a read-only editorleaf buffer; saves attachments. text/html is shown as text |
| `leaf/mailcomposeleaf` | edits a draft as RFC 822-like text (headers + body) in editorleaf; saving drafts, sending and job state |
| `leaf/contactsleaf` | the address book window (list, filter, edit, tags) |
| `leaf/gemail` | registers the 5 LeafTypes, ESC-x `mail` / `mail-new` / `mail-send` etc., the Loader that builds Core from the configuration, mail names, reloading the configuration, permission checks |
| `leaf/mailenv` | creates Core, Composer, DraftStore and Sender once and hands them to the Leafs |
| `leaf/internal/ui` | UI queue (brings results of other goroutines back before drawing), drawing, prompts, common Leaf parts |
| `leaf/mailmode` | language mode Mail: coloring of .eml headers, addresses, subject, quotes and signature (registered in lang.Modes and syntax) |
| `leaf/internal/mailedit` | common part of the message and compose windows: a window wrapping editorleaf (ge keys + mail keys, files in the state directory) |
| `leaf/internal/addrhist` | history of sent and received addresses (used for address completion) |
| `leaf/internal/contactui` | common parts for adding contacts and entering tags |
| `leaf/internal/fakecore`, `leaftest` | fake Core and mock screen for tests, checking docs/keys.md |

On the mailcore side, `mailcore/compose` (implementation of Composer and DraftStore: reply, reply-all and forward drafts, saving
to and reading from Drafts) and `mailcore/htmltext` (HTML to text) were added.

### Rules

- Leafs use only `mailcore.Core` and know nothing about the connection (IMAP, Provider …).
- Between Leafs, only identifiers (`MailboxID`, `MessageID`) are passed with `tree.DispatchLeafRequest`
  (`maillistleaf.ShowMailboxRequest`, `mailpreviewleaf.ShowMessageRequest`, `mailcomposeleaf.ComposeRequest` …).
  The callback is never called, so the receiver shows errors.
- Network waits happen in separate goroutines. Results go into the UI queue and are applied at the start of the drawing woken by
  `screen.Post` (ge handles keys and drawing under the same lock, so Leaf state can be changed there).
- Change notifications (`Core.Subscribe`) arrive through the same UI queue. On `KindStale` or `EventResync` data is fetched again.
- Leaf state is saved as `tree.WorkspaceLeafData` (JSON) containing only identifiers
  (e.g. `{"mailbox":"demo:x…","selected":"demo:x…#1797555095.3","sort":…}`).
  When ge restores a workspace it does not call Resume on unselected Leafs, so loading starts at the first draw.
- If the account of a restored identifier is not in the current configuration (its `id` was changed or removed in accounts.toml;
  Core returns `mailcore.ErrNoAccount`), the window goes back to having nothing selected instead of showing an error. The list shows
  "Select a mailbox", the message window shows "Select a message", and the next workspace save drops the old
  identifiers of these two windows (the mailbox window's is replaced at the next selection).

## Building into ge

ge's LeafTypes are registered with `tree.LeafTypes.Register` (ge's `init.go` registers editorleaf and explorerleaf).
To build them in without changing the ge source, **`go build -overlay`** adds one file to ge's main package.

```bash
scripts/gen-gowork.sh ../ge  # go.work (including the ge source)
cmd/gemail/build.sh          # makes bin/gemail (GE_TAGS="cts hunspell" adds ge's build tags)
```

The only file added is [cmd/gemail/zz_gemail.go.in](../cmd/gemail/zz_gemail.go.in) (shown to ge as zz_gemail.go. It does not
have the .go extension so that `go mod tidy` of gemailclient's root module does not go looking for leaf):

```go
package main

import (
	"github.com/ge-editor/editorleaf"

	"github.com/ge-editor/gemailclient/leaf/gemail"
	"github.com/ge-editor/gemailclient/leaf/mailcomposeleaf"
)

func init() {
	gemail.InitWithEditorKeys(KeysetEditorleaf)
	gemail.RestoreMailWhenNoArgs()
	editorleaf.SetLanguageService(mailcomposeleaf.WrapLanguageService(lspService{}))
}
```

`RestoreMailWhenNoArgs` brings back the previous mail screen when started without arguments ("Operation"), and
`WrapLanguageService` wraps ge's LSP for address completion ("Address book").

`KeysetEditorleaf` is the editorleaf key binding in ge's main package. The message and compose windows wrap editorleaf, so the
overlay file (main package) passes it to make them use the same keys as ge.

The name starts with `zz_` because Go runs the init functions of one package in file name order (it registers after ge's
`init.go` has created `tree.LeafTypes`). The overlay is only in effect during the build; nothing is written to the ge source on disk.

To put it into ge itself, placing the file above in ge (or as `register_gemail.go` with `//go:build gemail`) is enough. Nothing
else in ge or gecore is needed (this change has not been made).

### Settings and state

- Locations depend on the mail name N (`GEMAIL_NAME`, default gemail, `leaf/gemail/name.go`), not on the executable name.
- Account settings: `$GEMAIL_CONFIG`, otherwise `<UserConfigDir>/N/accounts.toml` (how to write it:
  [configuration.md](configuration.md)).
- State: `$GEMAIL_STATE_DIR`, otherwise `<state location>/N` (`~/.local/state/N` on Linux: mailbox maps, send jobs, drafts and
  attachments being written, `gemail.log`, the mail screen's `<name>.ge-workspace`). Logs go only to the file so as not to break the screen.
- Core is created when the mail screen is opened for the first time (ge's startup is not slowed down). Configuration errors are shown on that screen.

#### Reloading the configuration (ESC x mail-reload-config)

accounts.toml is read when the mail screen is opened for the first time. Later edits are noticed by checking the modification
time and size every 3 seconds (comparing a hash of the content if they changed), and "Settings changed (ESC x mail-reload-config
reloads)" is shown above the list in the mailbox window (2 lines in a narrow window) and on the echo line. The key hint row also
starts with `ESC x mail-reload-config`. Restoring the original content removes the notice.

It is not reloaded automatically (so as not to read a half-saved file or rebuild in the middle of sending). `ESC x
mail-reload-config` reloads and rebuilds only what changed:

| What changed | What is rebuilt |
|---|---|
| nothing | nothing ("No changes in the settings") |
| only `[account.smtp]` of an account | only that account's sending (Sender). The IMAP connection stays |
| accounts added / removed / reordered, `[account.imap]`, address, from_name, name, delete, watch, trash, sent | everything including Core (Core holds all accounts together, so every account reconnects) |
| `[ui]`, `[addressbook]`, `[compose]`, `[account.compose]`, `[[signature]]`, `[[template]]`, an account's hide_mailboxes | applied without rebuilding (drafts being written are not changed) |

- Before rebuilding it waits for messages being sent to finish (queued, unsent messages stay in the state directory and the
  rebuilt Sender sends them). Mail operations during the rebuild wait until it is done.
- If the configuration has an error (unknown key, `security = "none"` with a non-loopback server …), the current configuration
  stays in use and the error is shown on the echo line.
- Drafts being written and windows showing messages stay. When Core is rebuilt, the list and message windows subscribe to
  notifications again and the list is reloaded (if search results were shown, it goes back to the mailbox). A compose window
  watching a queued send watches it again with the rebuilt Sender.
- The contents of password files, environment variables and the keyring are read for every send, so changing them needs no reload.
- xoauth2 / oauthbearer accounts cannot be reloaded (restart gemail).

#### Warning about settings left as samples

If address, the imap / smtp server or username uses an example domain (example.com, .net, .org, example.jp, example.co.jp …,
`.example`, `.test`, `.invalid`, `.localhost`), a warning is given when loading (not an error): "N warnings" to the right of the
account's row in the mailbox window, on selecting the account a mode-line message such as "warning for Home: address is still a
sample (me@example.jp)", and `home: warning: …` in `gemail.log`. Loopback servers (the Provider, mock servers) are excluded from
the server warning. The send confirmation also lists a sender with an example domain under the warnings.

#### Warning about loose file permissions (ESC x mail-fix-permissions)

On loading (startup and reload) it checks that the following files and directories have no group / other permissions (mode &
077). If some do, it shows "N files with loose permissions (ESC x mail-fix-permissions)" at the top of the mailbox window and on
the echo line, and writes one line per file to `gemail.log` (`warning: loose permissions 0644 …`).

- The settings directory (`~/.config/gemail/`) and everything under it: accounts.toml, imapprovider.toml, password files, TLS
  keys, editor backups (ge creates `accounts.toml.~date~` as 0644; ge's behavior is unchanged, gemail finds and fixes them)
- `password_file`s (imap, smtp) outside the settings directory
- The state directory (`~/.local/state/gemail/`) and everything under it, and the address book. Excluded under the state
  directory: read-only files that even the owner cannot write (preview/ of the message window, 0444 on purpose), and
  `excommand_history.json`, `search_history.json` and `state.json`, which ge itself rewrites as 0644. Making the state directory
  itself 0700 (ge may create it first as 0755) keeps other users out of both

`ESC x mail-fix-permissions` shows a list (current permissions → after fixing, path, kind) in a read-only window (an in-memory
buffer `*permissions*`) and fixes them after a y/n confirmation. It only removes group / other permissions (normally files 0600,
directories 0700). Symbolic links (their targets are not changed) and files owned by other users are listed as "not fixed".
The IMAP Provider's Maildir etc. are fixed with `imapprovider check-permissions --fix` ([imapprovider.md](imapprovider.md)).

#### Showing lists (without creating files)

The list of `mail-fix-permissions` is shown read-only in an in-memory buffer of ge's editor (like ge's unnamed and `*stdin*`,
not tied to a file), without creating a file. The address book has its own window ("Address book" below). The full key list is
shown in the minibuffer, not in a buffer ("Key hint row" below).

- It is ge's editor itself, so search (C-s), selection and copy (C-Space, M-w) and scrolling work.
- Showing the same list again replaces the content of the window showing it (no extra windows or buffers).
- After C-x 0 closes it (or C-x b switches to another buffer), it is removed from ge's buffer list the next time a mail window draws.
- It is treated as unmodified, so quitting does not ask to save it.
- It is not recorded as a file in the workspace (ge saves windows of file-less buffers with an empty name). After restoring the
  workspace, that window becomes an ordinary ge editor window showing the first buffer in the list (normally the "loading…" file
  of the message window). Such windows are closed when the message or compose window draws for the first time
  (`mailedit.Pane.dropStrayEditors`: ge editor windows showing a file in that window's directory; only on the first draw, so a
  window where you later chose the message file with C-x b is not closed). A window restored showing another buffer (unnamed
  etc.) can be closed with C-x 0 if unneeded.
- ge records the names of shown buffers in its recent files (state.json), but ESC x recent-open does not show files that do not
  exist, so they do not appear (same as ge's unnamed).
- `keys/`, `reports/` and `contacts-list/` in the state directory, written by earlier versions, are deleted once when the
  configuration is first read after startup (no other directories are touched).
- The display of the message and compose windows (`preview/`, `compose/`), attachments opened with C-c C-o (`open/`), images
  (`images/`) and drafts still need files, so they stay as they are.

#### Languages (i18n)

The UI language is `[ui] language` of accounts.toml (`ja`, `en`; forms like `ja_JP.UTF-8` are accepted; unknown values are an
error), otherwise the first set one of `LC_ALL` > `LC_MESSAGES` > `LANG` (`ja…` gives Japanese, anything else English).
It is decided before the mail windows are created (when gemail registers), reading the configuration early, and again on
reload (when a reload changes the language, headings of messages and lists already shown stay in the old language until
reopened). The `check-permissions` list of imapprovider uses the environment variables only.

Strings come from the catalog of the `i18n` package (root module) through `i18n.T`, `i18n.F` and `i18n.Tn`.
The catalogs are maps in `i18n/ja.go` and `i18n/en.go` (message ID → text; sections per window are separated by comments).
gettext .po files and source-text keys are not used. Arguments are `{name}`; `id#one` is the form for a count of 1 (English
singular). Tests check that all IDs and argument names match between languages, and that no ID appears twice (known at compile
time, since it is a map literal). Key descriptions (Label and Group of `ui.KeyDef`) and Ex command descriptions (D of
`ui.Command`) are held as message IDs and looked up when shown.

- Window texts, confirmations, the echo line, short error reasons, the permission list and the sample-settings warnings come from the catalog.
- List dates `i18n.ShortDate`: time for today, month, day and time for this year, year, month and day before that (ja `09:05`,
  `12/12 09:00`, `2025/01/02`; en `09:05`, `Dec 12 09:00`, `2025-01-02`). Column width is `i18n.ShortDateWidth`.
- The Date in the message `i18n.LongDate`: ja `2026/12/21（月）15:04 (+0900)`, en `Mon, 2026-12-21 15:04 (+0900)`. Shown in local
  time, always with the original offset (the writer's time zone). Relative forms (3 minutes ago) are not used.
- Dates in quote and forward headings `i18n.MediumDate`: ja `2026/12/21 15:04`, en `2026-12-21 15:04`. The quote heading is
  ja 「… さんは書きました:」, en "On …, … wrote:". The language is the writer's (gemail's UI language).
- Sizes `i18n.Size` (`1.5K`, `5.0M`, language independent), counts `i18n.Count` (ja `3 件`, en `3 messages`).
- Mailboxes with a role (INBOX and SPECIAL-USE \\Drafts, \\Sent, \\Trash, \\Junk, \\Archive) are shown with names in the UI
  language (ja 受信箱, 下書き, 送信済み, ゴミ箱, 迷惑メール, アーカイブ; en Inbox …) in the mailbox window, list headings and the
  destination picker (`[ui] special_names = false` keeps the server's names). Filters match either name. On servers without
  SPECIAL-USE, when the role is guessed from names (Trash, Sent …), names are searched in the UI language, then English, then
  other languages (de, es, fr, ja, zh).
- Subjects of replies and forwards (`mailcore/subject`): leading prefixes are read in many languages (Re, AW, SV, Antw, Odp,
  回复, 返信, Отв, Re[2]: …; for forwards Fwd, FW, WG, TR, RV, 転送, 转发 …; full-width colons too) and collapsed into one `Re: ` or
  `Fwd: ` (only these two are written). One-letter prefixes (Italian R:, I:) are not accepted because they are confused with
  ordinary subjects. Sorting by subject removes prefixes and leading [tags] with the same table.
- Charset of sent mail (the account's `send_charset`): `utf-8` (default) or `iso-2022-jp`. With iso-2022-jp, subjects and names
  are `=?ISO-2022-JP?B?…?=` and the body is `text/plain; charset=ISO-2022-JP`, 7bit (attachment file names stay RFC 2231 UTF-8).
  If the subject, names or body contain characters JIS X 0208 cannot represent, that message is sent as UTF-8, and after sending
  the echo line says so (also logged). Drafts are always saved as UTF-8. go-message does not write parts with charsets other than
  UTF-8, so the message is built with a marker Content-Type and replaced afterwards (smtp/charset.go).
- Internationalized domain names (IDN, `mailcore/idn`): recipients can be written like `info@例え.jp`. When sending, the domain is
  converted to punycode (`info@xn--r8jz45g.jp`) for the SMTP envelope and headers; when showing (headers in the message window,
  reply / forward recipients, adding to the address book … through `compose.FormatAddress`), it is converted back to Unicode.
  Non-ASCII in the local part (before @) needs SMTPUTF8 and is not handled (an error before sending).
- Not translated: logs (gemail.log, Provider), error texts of mailcore, the Provider and servers (the detailed reasons in
  parentheses), header names (From, To …), and the image line marker `[画像: …](…)` in bodies (it doubles as the display format).

## Operation

`ESC x mail [name]` switches to the RootTree (layout of windows on the whole screen) `mail` of the mail workspace
(`<name>.ge-workspace` in the state directory, `gemail.OpenMail` → `mailWorkspace`) and lays out three columns from the left,
mailboxes, list and message (`OpenLayout`; ratios 0.1865 of the whole and 0.4781 of the rest; the list window is selected).
If the workspace is not open it is loaded with `workspace.LoadFile`, or created if missing (`workspace.New` + `SetFile`). If
`mail` does not exist it is created; otherwise it just switches (if the list window was closed, they are laid out again in the
current window). Nothing is added to ge's default editor workspace (a `mail` added by earlier versions remains). Go back with
ge's C-x p. The file is written by ge's autosave like other workspaces.
When two gemail processes use the same state directory at once, only the one that takes the flock of
`<name>.ge-workspace.lock` uses that file; the other writes to `workspace-tmp/<pid>-<random>/<name>.ge-workspace` (deleted after
12 hours). When the executable name (ge's `--exe-name`) is gemail and it starts without arguments, `<name>.ge-workspace` is
loaded as with `--work` (`gemail.RestoreMailWhenNoArgs`; nothing happens when the file is missing, the lock cannot be taken, or
`GEMAIL_NO_RESTORE=1`). With other names nothing is restored, as in plain ge. `ESC x mail <name>` (a name different from the
current one) and `ESC x mail-switch` (Tab completes) write the current name's screen with `workspace.SaveFile`, close it,
disconnect with `mailenv.Shutdown`, change the name and reopen (`switch.go`; one process opens one name, because mailenv holds
one Env globally). `ESC x mail-new` also switches to the mail screen before opening a new message. Move between windows with
ge's `C-x o`. Each Leaf's ESC-x commands (`mail-…`) are also in the Leaf's Commands.

### Key hint row

At the **bottom (below the mode line)** of the mail windows (mailboxes, list, message, compose, address book), one line always
shows the main keys usable there now (like nano's help line: keys in bold blue, descriptions in gray, a slightly lighter
background). From the bottom of the window: "… list rows → filter row → mode line → key hint row". The message and compose
windows (wrapping editorleaf) must show editorleaf's mode line above it, so every window puts it "below the mode line".
Example (list window):

```
 Enter Show  Space Mark  m Move  d Delete  f Filter  s Search  M-r Reply  …  ? All keys
```

- The content changes with the situation. With marks in the list, `m Move (2)  d Delete (2)`; in search results, `b Leave
  search` first; while typing a filter, `Enter/C-g back (filter stays)  BS delete a char  ↑↓ choose  C-u clear`.
- Items that do not fit the width are dropped from the end (lower priority); the final "All keys" always stays.
- Not shown in short windows (fewer than 4 rows for mailboxes, 5 for the list, 4 for message and compose). It is dropped before
  the list rows and the filter row.
- The full key list: `?` in the mailbox, list and address book windows; `C-c ?` in the message and compose windows (`?` is a
  character in an editor). Like ge's `lsp-document-symbols` list (ge's lsp_picker: filter in the minibuffer, choose in a
  popupmenu), it shows `【heading】` and key / description lines below the minibuffer (`ui.ShowKeys`, built from `ui.Pick` =
  gecore's popupmenu and editorleaf's minibuffer). No file or buffer is created.
  - Typing filters (lines where every space-separated word appears in the key, description or heading; case-insensitive;
    `reply`, `c-n`, `m-` …). Headings without matching lines are hidden.
  - ↑↓, C-n, C-p, PgUp, PgDn move (popupmenu). Enter runs the key's action. Description-only lines such as ge's editor keys
    are not run; the echo line says "Press 〈key〉 (a ge key)". Heading lines cannot be selected.
  - C-g closes (ge's cancel).
- Hiding: `ESC x mail-key-hints` toggles it. To hide it by default, set `[ui]` `key_hints = false` in accounts.toml.

The hint row, the full key list and the key bindings are all made from one key table per window (a list of `ui.KeyDef`: keys,
description, whether to hint, action), so they cannot disagree (the test `leaftest.CheckKeyDefs` checks that pressing any key in
the table calls that entry's action and that no other entry steals the same key). docs/keys.md is generated from the same table
and checked by tests. The message and compose windows wrap editorleaf, so `mailedit.Pane` gives editorleaf an area one row
shorter (packed to the top) and draws the hint row below it.

The mailbox, message list and address book windows scroll like ge's popupmenu, keeping 2 rows above and below the selected
row (fewer in a low window; at the top and the bottom the selection reaches the edge row. `ui.Cursor`).

### Mailboxes (maildirleaf)

| Key | Action |
|---|---|
| ↑↓ C-p C-n j k / PgUp PgDn M-v C-v / Home End ESC < ESC > | move |
| cursor on a row | starts showing it in the list window (the active window stays; "Following the cursor" below) |
| Enter | move to the list window (select-mailbox). Folds intermediate levels. On the row of an account that cannot connect, reconnects now |
| ← → / - + | fold / unfold |
| f | start typing a name filter ("Filtering" below) |
| Tab | show only subscribed mailboxes |
| u | show only mailboxes with unread messages (parents with unread children and a Drafts that has messages stay; "with unread only" on the mode line; saved in the workspace) |
| Insert / Delete / F2 / S | create (under the selected one) / delete (confirmation; not INBOX) / rename (under the same parent) / toggle subscription |
| m | move, with the mailboxes under it, below another mailbox of the same account or to the top level ("Moving a mailbox" below; not INBOX) |
| C-l / M-n | fetch again / new message |
| M-c | reconnect the selected account now (ESC-x `mail-connect`) |
| ESC x mail-reload-config | reload accounts.toml ("Reloading the configuration" above). Also listed under 【Other】 of `?` |

Unread counts are shown at the right of each mailbox row (UNSEEN of STATUS; nothing when 0). Collapsed levels (mailboxes,
intermediate levels, accounts) also show the total unread of all mailboxes below them in parentheses (`3 (12)` for 3 of its
own and 12 below, `(12)` when it has none itself). The total counts every mailbox regardless of subscribed-only and
unread-only. On an account row, the connection state or warnings take precedence.
The Drafts row (\\Drafts) shows the total number of messages instead of the unread count (nothing when 0), because drafts
are saved as read. This total is dim and is not added to the unread totals of collapsed levels.
Saving, sending or deleting with a `hide_mailboxes` account on the same Maildir also updates the counts of the account shown
(accounts with the same IMAP server and username).

Subscribed mailboxes have a `✓` at the left edge of the row (in the indentation). S changes it at once, without waiting for
the list to be fetched again.
INBOX, Drafts and Sent (SPECIAL-USE \\Drafts and \\Sent) are always shown in the subscribed-only view (Tab), even when not
subscribed.

#### Moving a mailbox

`m` (`mail-move-mailbox`) opens a popup of destinations. Type to filter, Enter to move. The account row at the top is the top
level (it cannot be chosen while filtering). The mailbox itself and those under it, its current place, and places that already
have a mailbox of the same name cannot be chosen.

- The name, the `MailboxID`, the messages and the subscriptions do not change. To undo, move it back with `m` (`z` is only for messages).
- Mailboxes with a role (Trash, Sent, ...) may stop being used for it once moved, so you are asked first.
- Every `move` in `rules.toml` that points to the moved mailbox is rewritten ("When a folder is moved" in [rules.md](rules.md)).
  Rules that also apply to other accounts are left alone; the echo line says how many.
- A mailbox cannot be moved to another account.

#### Following the cursor (shared by the mailbox and list windows)

A row under the cursor starts showing in the next window, and Enter moves to that window (2026-12-24). To keep it light:

- A request is sent once, after the cursor of the active window has rested for `ui.FollowDelay` (120 ms). Rows passed while a
  key is held are not loaded (`ui.Follower`).
- The list and message windows each load one thing at a time. Of the requests made meanwhile only the last is loaded, and a
  load no longer needed skips its remaining parts (body, images). Old results are dropped (`ui.Latest`). Cancelling costs an
  IMAP reconnection, so a load is cancelled only when it has not finished 2 seconds (`ui.SupersedeGrace`) after being superseded.
- Enter on what is already shown does not load it again (C-l fetches again; `mail-preview-refresh` for the message).
- Without the next window, or while compose replaces the message window, the cursor does nothing (only Enter opens windows).
- Only opening with Enter marks a message read; moving to the message window with C-x o or restoring the workspace does not.

`Follow` in the request (`mailcore.ShowMailboxRequest`, `ShowMessageRequest`) is true when only the cursor is on the row.

#### Filtering (shared by the mailbox and list windows)

Character keys operate the window as they are (m moves in the list, etc.) and do not start filtering.

| Key | Action |
|---|---|
| f | start typing the filter (the head of the filter row is highlighted and the cursor appears at the end of the input) |
| characters while typing (Space, + - m d … too) | go into the filter. The list is filtered on the spot |
| Backspace C-h / C-u while typing | delete one character / delete all |
| Enter / C-g while typing | leave the input and return to operating the window (the filter stays). Moving to another window also leaves |
| ↑↓ PgUp PgDn, M-… while typing | operate the window (choose while filtered) |
| clearing | enter the input again with f, and delete with C-u (or Backspace) |

The filter text is shown in the **filter row** right above the mode line (after " Filter: "). When not typing and empty, it
shows "(f to type)" dimmed. Only while typing is the prompt highlighted, the input field given the editor background, and the
text cursor placed at its end (characters being composed by an IME appear there). When not typing there is no cursor. If the
input does not fit the window width, the beginning is cut to show the end and the cursor (the last column is for the cursor).
If even the prompt does not fit, the whole row is the input. The mode line shows only the count (`(2/4)`: matched / total). In
short windows (fewer than 3 rows for mailboxes, 4 for the list) there is no filter row; the filter is shown on the mode line
(with the cursor at its end while typing).

ge's C-g is handled at a stage before the window and never reaches it, so while typing the window registers with ge's
CancelManager to leave the input on C-g (`ui.FilterInput`). Drawing shares `ui.Painter.FilterRow`.

Accounts with `hide_mailboxes = true` in accounts.toml are left out of this window only (including their connection state and
settings warnings, which still go to `gemail.log`). Other windows and features do not change. If every account is hidden, a line
says so. Mail sent and drafts saved from accounts sharing one Maildir appear in Sent and Drafts of the account that is shown.

The connection state is shown to the right of the account's row, and selecting the account shows the reason on the mode line.

- During the first connection: "connecting…"
- When it cannot connect: "offline, reconnecting in 12s" on the row (the seconds update every second; "reconnecting…" while
  trying), and a reason such as "Home: connection refused" on the mode line. While waiting to reconnect, the display does not
  go back to "connecting".
- When authentication fails: "authentication error" on the row, and the reason plus "(Alt+c reconnects)" on the mode line. It
  is not retried automatically.

The state is updated with the latest value when Core's notifications arrive. Mailboxes are loaded per account, so one account
with an unresponsive server does not keep the others from showing. Connection failures, authentication failures and
successful connections are written to `gemail.log` (the same failure once).

### List (maillistleaf)

The keys follow the table below, decided by the user (2026-12-20). Keys not in the table are not bound. The full key list of `?`
uses the same sections, order and notation, and the test (`TestKeyList`) compares it literally. ESC r etc. are the forms that
arrive on terminals sending Alt as ESC (tmux …). The operations below apply to the marked messages, or to the cursor row if
none are marked.

| Section | Key | Action |
|---|---|---|
| Message operations | cursor on a row | starts showing it in the message window (the active window stays, the message is not marked read, a draft is only shown) |
| | Enter | move to the message window and mark the message read (a message in Drafts opens with the message window replaced by compose) |
| | Space / C-@ | mark (set / clear and go to the next row) |
| | m | move (choose the destination in a popup; "Move / copy destination" below) |
| | d | delete (confirmation for 2 or more; the delete policy is Core's setting) |
| | f | filter (subject, correspondent; loaded messages only; "Filtering" above) |
| | s / C-s | search (this mailbox, server-side) |
| | M-r / ESC r | reply |
| | M-a / ESC a | reply all |
| | M-f / ESC f | forward |
| | M-n / ESC n | new |
| | u | read / unread |
| | ! | flag |
| | c | copy (same popup as move) |
| | o | sort key (arrival, date, sender, subject, size; recipient instead of sender in Drafts and Sent) |
| | O | ascending / descending |
| | U | unread only (filtered by the server; [unread only] on the mode line; saved in the workspace; messages you read stay until reloaded; not available for search results; Drafts always shows everything, because drafts are saved as read; added 2026-12-22) |
| | R | apply the sorting rules (same as ESC x `mail-apply-rules`: the marked messages, or all in this mailbox; shows counts and destinations to confirm. [rules.md](rules.md); added 2026-12-23) |
| | J | junk / not junk (see "Junk and not junk" below; added 2026-12-23) |
| | z / C-_ | undo moving messages (see "Undoing a move" below; C-_ is what terminals send for C-/; added 2026-12-23) |
| | S | search the whole account |
| | b | leave the search |
| | M-e | erase deleted messages (expunge) |
| | C-c C-b | add to the address book (sender and recipients of the selected message; same as the message window, added 2026-12-21) |
| | C-l | fetch again |
| Cursor | Down / C-n / j, Up / C-p / k | down, up |
| | PgDn / C-v, PgUp / M-v | next, previous page |
| | Home / ESC <, End / ESC > | first, last |
| While typing a filter (entered with f) | Enter / C-g | leave the input and return to the list (the filter stays) |
| | Backspace / C-h | delete one character |
| | C-u | delete all (clear the filter) |
| Other | ? | all keys |

#### Junk and not junk

J (ESC x `mail-toggle-junk`) works on the marked messages, or the cursor row. Two or more ask first.

- Junk: adds the keyword `$Junk`, removes `$NotJunk`, and moves the messages to the junk mailbox: the one with the role
  `\Junk`, or a common name (Junk, Spam, …), or else a new subscribed `Junk`.
- Not junk: this is what J does when the first message is in the junk mailbox. Adds `$NotJunk`, removes `$Junk`, and moves
  the messages to the Inbox (the original mailbox is not remembered). The sorting rules do not send such a message back
  to the junk mailbox.
- Clearing a `J` mark: when the first message is in another mailbox and has the filter's `J` mark (`$AutoJunk`), J also means
  not junk. It only removes the mark and adds `$NotJunk`; nothing is moved. Messages marked `?` or without a mark become junk.
  To agree with a `J` mark and move the message to the junk mailbox, use `mail-junk`.
- `mail-junk` and `mail-not-junk` always do the one or the other. `mail-not-junk` on a message outside the junk mailbox
  changes the keywords only.

When the local spam filter is in use ([spam.md](spam.md)), it learns from these operations and its own marks (`$AutoJunk`,
`$MaybeJunk`) are removed. `mail-spam-train` trains with many messages at once; `mail-spam-why` shows why a message was judged so.

#### Deleting duplicates

When the same message ended up in a mailbox several times, these keep one and delete the rest. They have no key (ESC x
commands only). Both show the count and ask y/n; nothing runs by itself. The `dedupe` package decides what is a duplicate.

| Command | Works on |
|---|---|
| `mail-dedupe` | the marked messages, or all in this mailbox (including those not loaded yet) |
| `mail-dedupe-account` | each mailbox of this account in turn (not Trash and Drafts); the question shows the count per mailbox |

- Duplicates are messages in one mailbox with the same Message-ID and the same source. The source is always fetched and
  compared. Only headers added on delivery (`Received`, `Return-Path`, `Delivered-To`, `Authentication-Results`,
  `X-Spam-Status` and the like) may differ, as in copies that came to two addresses; the question shows how many do.
  A different body or any other header (`List-Id`, …) makes it another message.
- Messages without a Message-ID must be the same in full, delivery headers included.
- Copies in different mailboxes (Inbox and Trash, Sent and Inbox, …) are not duplicates.
- The one that arrived first is kept. It takes over the read and answered state, flag and keywords of the others. `$Junk` and
  `$NotJunk` are taken over only when the kept message has neither and the copies agree. The filter's marks (`J`, `?`) are not.
- Drafts and messages marked `\Deleted` are left alone.
- Deleting works like d (to Trash by default; z puts them back and undoes the flags taken over).
- `mail-dedupe` inside Trash deletes for good, and z cannot bring the messages back. The question says so, and only messages
  that are the same in full are deleted. With `delete = "expunge"` in the account settings, deletion is permanent outside
  Trash too, as with d.
- If the message to keep disappeared or moved while the question was open, its copies are left alone and counted in the result.
- Not available for search results.

#### Marking mail that came back

Mail you deleted or filed can arrive again, for example when the POP3 record is lost. ESC x `mail-mark-copies` marks the
**unread** messages in this mailbox whose same message arrived earlier in Trash or another mailbox. It moves nothing: look
at the marks, clear wrong ones with Space, and delete with d (z puts them back).

- "The same message" is decided as in `mail-dedupe` (the source is compared; only delivery headers may differ).
- Which one arrived earlier is decided by the arrival time. A copy that arrived later elsewhere does not count.
- Read messages are never marked, because a message you filed and kept may also have an older copy in Trash.
- Copies in Sent and Drafts are ignored (mail sent to yourself). Not available in Trash, Drafts, Sent and search results.
- The whole list is loaded, and the current marks and the filter (f) are replaced. "Unread only" (U) stays.

#### Undoing a move

z or C-/ (ESC x `mail-undo`; C-/ in the message window) undoes the whole last operation that moved messages. Press it again
for the operation before that (up to 100). It does not ask, and the echo line tells what went back where.

| Operation | What is restored |
|---|---|
| m (move) | the original mailbox (each message its own, when moved together from search results) |
| d, Delete in the message window | from the trash back to the original mailbox; when the delete policy only sets `\Deleted`, that flag is removed |
| J, `mail-junk`, `mail-not-junk` | the original mailbox, `$Junk` / `$NotJunk` / the filter's marks, and what the filter learned (back to the state before) |
| R (sorting existing mail) | the original mailbox and the read state, flags and keywords the rules changed |
| `mail-dedupe`, `mail-dedupe-account` | the original mailbox, and the read state, flags and keywords the kept message took over |

- Cannot be undone: messages deleted for good (deleting inside the trash, M-e). Messages moved or deleted by another client
  are counted in the result, and the rest go back.
- Not covered: copying, changes of only the read state or flag, `mail-spam-train`, and the automatic sorting of new mail (not
  something the user did).
- What could not be moved back because the connection was lost is kept; undo again to retry.
- Mailboxes created along the way (`Junk`, destinations of rules) are not removed.
- The automatic sorting of new mail is not applied to messages that were put back (they would move away again).
- The record is kept in memory only (the `undo` package, `mailenv.Moves`). It is gone when gemail exits or the mail name is
  switched.

#### Move / copy destination

m and c show the mailboxes of the same account in ge's popupmenu (gecore/popupmenu, the same one as C-x C-b), filtered by the
minibuffer input. It looks like the mailbox window (account row, indentation of 2 columns, ▾ on mailboxes with children, unread
counts aligned to the right, ordered INBOX, Drafts, Sent, Archive, Junk, Trash, then by name):

```
 ▾ Test
     INBOX (current mailbox)
     Drafts
     Sent
   ▾ Archive
       2026                       1
   ▾ Work
       Customers
Move destination for 2 messages (type to filter): ~
7 items  ↑↓ choose, Enter decide, C-g cancel
```

- The filter matches like the mailbox window (contained in the path "parent/child", case-insensitive, Japanese too). When
  filtered, matches are listed by path (`Work/Customers`). The cursor is at the end of the minibuffer input (characters being
  composed by an IME appear there).
- ↑↓ C-n C-p PgUp PgDn are ge's popupmenu keys; Enter decides; C-g cancels (in ge, ESC combines with the next key as Alt, so it
  is not used for cancel).
- Account rows, intermediate levels, mailboxes that cannot hold mail and the current mailbox cannot be chosen (Enter shows the
  reason on the echo line and keeps the popup open). The current mailbox stays with "(current mailbox)". At first the first
  selectable row is selected.
- With several marks, the minibuffer starts with "Move destination for N messages". Other accounts are not shown (Core does not
  move between accounts).
- Each popupmenu row has a single color (ge's popupmenu cannot color within a row), so bold and dim cannot be distinguished;
  symbols and words (▾, "(current mailbox)") are used instead. Tests replace `ui.Pick` (`leaftest.Picker`).

While search results are shown, the mode line starts with `[Search results, b leaves]`. Besides b, the search is left by
pressing Enter with nothing typed in the search (the prompt says empty leaves the results), or by choosing a mailbox again in
the mailbox window.

List columns: `N` unread / `r` answered, `!` flagged, `@` attachment (not set for images embedded in
the HTML body only), `H` HTML only / `h` both HTML and text (blank for text only), `D` deleted / `d` draft, or else
`J` / `?` the verdict of the spam filter (junk / unsure; [spam.md](spam.md)).
Messages are loaded PageSize (100) at a time, and more are loaded when nearing the end.

The filter is typed into the same **filter row** as the mailbox window (entered with f). List rows and paging shrink by the
filter row. The mode line shows `(3/7)` (matched / loaded) besides sorting, position, marks etc. Server search text (s, S) is
typed in the minibuffer, separate from the filter row. Showing search results clears the filter and the marks.

### Message and compose windows and editorleaf

The message and compose windows wrap ge's editorleaf (`internal/mailedit.Pane` embeds `*editorleaf.Editorleaf`). Display,
movement, search (C-s), selection and copy (C-SPC, M-w), opening URLs, wrapping and other editorleaf keys of ge work as they are,
and the mail keys are bound on top (the mail key wins on a conflict). Nothing is added to ge.

- Files shown are placed only in the state directory. The message is `preview/<pid>-<window>/<number>/<subject>.txt` (0444,
  recreated for every message; the previous one is deleted, and so is everything when the window closes; leftovers of other
  processes older than 12 hours are deleted). Drafts being written are `compose/<kind>-<date>-<random>.eml` (0600) with a `.json`
  of the same name (0600).
- When saving in the compose window, ge makes a backup (`<path>.~date-number~`) first. The draft buffer has a save listener
  (`EditBuffer.AddSaveListener`) that deletes that backup after every save.
- How the compose window opens: choosing a draft in the list, replying (M-r …) and new (M-n, mail-new) all **replace the message
  window with the compose window** if there is no compose window (`(*Tree).SelectLeaf`; no new split). After sending and saving
  to Sent, or after discarding (C-c C-k), it goes back to the message window and shows the message shown before. With a
  replacing compose window present, choosing a message in the list goes back to the message window if the draft is unchanged
  (also when it is unchanged since being saved to Drafts). If it is unfinished, it stays in compose and the echo line says a
  message is being written. Only when there is a compose window and no message window does it split and open a new compose
  window, as before.
- The file extension is `.eml` (for the message window too). gemail registers the language mode **Mail** (`leaf/mailmode`) in
  `lang.Modes` and editorleaf's `syntax` (ge is not changed), coloring header names, addresses, subject, quotes (3 colors by `>`
  depth), signature (from the `-- ` line to the next quote) and the separator lines of the message window. Colors come from `mail.header`,
  `mail.address`, `mail.subject`, `mail.quote1`–`3`, `mail.signature` and `mail.separator` of `theme.CodeColors` if present.
- Closing the compose window leaves the draft buffer in ge's buffer list (C-x b returns to it; ge's quit confirmation asks about
  it). ESC x `mail-send` etc. also work on a draft opened in an ordinary editorleaf window (it is reopened in a compose window first).

#### The name column (correspondent)

The name column shows the person you are corresponding with (`maillistleaf/party.go`).

| Mailbox | Shows |
|---|---|
| INBOX | Reply-To, or From when there is none |
| Drafts, Sent | To (Cc, then Bcc when empty; "(no recipient)" when all are) |
| others | as for Drafts when From is the address of one of the accounts, otherwise as for INBOX |

- In search results, each message follows the mailbox it is in.
- With two or more recipients it is "Yamada +2". When the column is too narrow, the name is cut.
- From is shown in spite of a Reply-To when the Reply-To is also in To or Cc (mailing lists), and when the Reply-To has no name,
  From has one and the domains are the same, subdomains included (newsletters and the like).
- Sorting by sender is done by the server on From, so it may not match rows that show a Reply-To or a recipient.

### Message (mailpreviewleaf)

A read-only buffer: headers (From, Reply-To when it differs from From, To, Cc, Bcc, Date, Subject, flag and answered marks), an empty line or a separator such as
`-- HTML shown as text --`, the body, and the attachment list at the end. The mode line's file name is the subject.

| Key | Action |
|---|---|
| ge's editorleaf keys | movement, scrolling (C-v, PgDn …), search, selection and copy (M-w), opening URLs |
| Space | half page down |
| M-h / M-t | show all headers / toggle between HTML-as-text and text/plain |
| C-c C-s | save an attachment (the one on the cursor line; elsewhere it asks for a number, and Enter with nothing saves the whole message as .eml; without attachments, the whole message as .eml. The destination is chosen as with ge's C-x C-f; a directory keeps the original name; overwriting is confirmed) |
| ESC x `mail-save-eml` | save the whole raw message as .eml (asks for the destination at once, with or without attachments; default name from the subject, 0600, reads all without a limit). In the raw buffer `*原文: subject*`, ESC x `mail-save-eml` saves that message |
| C-c C-o | open the attachment on the cursor line; an HTML part of the body opens in the external browser (see "HTML parts" below). Attachments are extracted to `open/<random>/` in the state directory as 0600 and passed to xdg-open (confirmation if it may be executable). Off an attachment line, opens a URL as in ge |
| C-c C-u / ! C-c C-t / Delete C-c C-d | mark unread / toggle flag / delete |
| C-_ (C-/) | undo moving messages (same as z in the list window; also brings back a message deleted here) |
| M-r / M-a / M-f C-c C-f / M-n | reply, reply all, forward, new (same keys as the list window) |
| C-c C-b | add the sender and recipients to the address book ("Address book" below; C-c C-b in the list window too) |
| C-c C-v | show the raw message (RFC 5322 as received) in a read-only in-memory buffer `*原文: subject*` (no file). From the start up to `[ui] raw_limit` (default 1 MiB). Non-UTF-8 bytes appear as `\xNN`; base64 runs of 8 lines or more are collapsed into one line "[base64 N lines, size left out]". ESC x `mail-raw-full` has no limit and no collapsing |
| C-c C-l | load the whole body even beyond the limit (ESC x `mail-load-all`) |
| M-u / M-p | ge's mark list / ge's quick open (not bound in the message window) |

HTML parts: the text/html of the body is listed after the attachments, as in `[3] message.html (12K) text/html` (with the name
given in the mail, otherwise `message.html`, `message-2.html`; `Message.BodyParts`). A text/plain part that is not the one shown
as the body (such as a footer after the HTML) is listed too, as `message.txt`. Neither is attached when forwarding.
- C-c C-s saves it like an attachment: the original data with only the transfer encoding removed (the charset is not changed).
- C-c C-o writes an HTML rebuilt for viewing (`mailcore/htmlsafe`) and its `cid:` images to `open/<random>/` as `message.html`,
  `image-1.png` and so on, and passes it to xdg-open (the default browser of the system). `cid:` is looked up in the
  `multipart/related` nearest to the HTML first (`Message.PartByCID`). Files older than 12 hours are deleted at the next opening.
- The rebuilt HTML has scripts, iframes, form targets, meta refresh and remote and local references removed, and a
  Content-Security-Policy forbids all network access. Remote images are not shown. Links open when clicked (http, https and
  mailto only).
- HTML larger than 16 MiB is not opened in the browser (it can be saved).
- HTML with `Content-Disposition: attachment` is an ordinary attachment and is passed to xdg-open unchanged.

Huge messages: the body is shown from the start up to `[ui] body_limit` (default 1 MiB), ending with "--- 4.2M more left out
(C-c C-l loads it all) ---". HTML beyond `[ui] html_limit` (default 2 MiB) has only its beginning converted to text.
Limits are written as "1MiB", "512KiB" or bytes; unreadable values are configuration errors. Only the limit + 64 KiB (adjusted to
the size with transfer encoding) is read from the server too (`Core.TextPrefix`, `Core.OpenRawPrefix` → `BODY.PEEK[section]<0.N>`
when the Backend is a `mailcore.PartialFetcher`). C-c C-l, `mail-raw-full` and saving .eml read everything. The IMAP Provider
reads only the beginning of the file for a range of the whole message (`BODY[]<o.n>`) (a range of a part needs the structure,
so the whole file is read).

Key unification (2026-12-21): unread moved from M-u to C-c C-u, returning M-u to ge's mark list. M-f forward, M-n new and !
flag, as in the list window, were added, and C-c C-d also deletes (ge does not use M-f; the message is read-only, so ! is not
inserted as a character). M-w (copy) stays ge's. ESC x `mail-preview-refresh` fetches again. Opening with Enter in the list
marks the message read (`\Seen` through Core); the cursor alone does not. text/html is converted to text without script, style and images; links appear as `text <URL>` and
images as `[画像: alt]`. External images and scripts are never loaded. C-x k does not close the message buffer (C-x 0 closes
the window).

Key change (2026-12-27): ge now takes M-o (next window of the same type), M-s (Explorer search) and M-b (Explorer toggle)
before any window, so opening an attachment moved from M-o to C-c C-o (the same key as ge's "open URL") and saving from M-s to
C-c C-s (shared with saving as .eml, which it did alone before); the compose window likewise. Word movement in one-line prompts
moved from M-b and M-f to S-Left and S-Right, as in ge. `cmd/gemail/check-keys.sh` checks for key conflicts with ge.

**Embedded images** (only on terminals with Kitty graphics; ge's `gecore/graphics` checks at startup):
- Attached images (png, jpeg, gif, webp) and images referenced by HTML `<img src="cid:…">` are extracted to `images/<random>/`
  (0700) in the state directory as `number-name` (0600), and an image line `[画像: name](/…/images/…/1-name.png)` is written into
  the body. An `embed` detector of editorleaf is registered for the language mode Mail (`mailmode.DetectImage`), and editorleaf
  shows that line as an image (resizing etc. use ge's editorleaf image operations). The detector treats only lines pointing under
  `images/` as images (writing the same form in a compose window does not make an image).
- cid images appear at their position in the HTML; other images below their line in the attachment list (images shown through
  cid appear only by name in the list). C-c C-s and C-c C-o on an image line act on that attachment.
- Extracted images are deleted when another message is shown or the window closes. Leftovers older than 12 hours (after a
  crash etc.) are deleted at the next extraction.
- Images over 20 MiB, with too many pixels (editorleaf's limit `embed.MaxPixels`) or not readable as images are not extracted
  (partially extracted files are deleted), and the attachment line says "(cannot show the image: reason)". At most 30 per message.
- Images from external URLs (`http:` …) and images inside quotes (blockquote) stay `[画像: alt]` as before.
- On terminals without it (including `GE_GRAPHICS=off`), nothing is extracted and nothing is sent to the terminal. The display
  is `[画像: alt]` and the attachment list as before.

### Compose (mailcomposeleaf)

A draft is text like the following. Header names are case-insensitive, and lines starting with whitespace continue the
previous header. Headers you can write: From, To, Cc, Bcc, Reply-To, Subject, Importance (`high`, `normal`, `low`),
Disposition-Notification-To (where read receipts go; one address) and Attach (one per line; deleting the line removes the attachment).

```
From: Taro Yamada <me@example.jp>
To: Sato <sato@example.jp>, kato@example.jp
Cc:
Bcc:
Subject: About the quotation
Attach: ~/doc/quotation.pdf

Body
```

The source of a reply, `In-Reply-To`, `References`, the ID of the saved draft and the original names of forwarded attachments
are kept in the `.json` so as not to clutter the text. If From is set to the address of another account, it is sent from that
account: its SMTP server and login, and its Sent and Drafts mailboxes (if it matches none, it is sent from the original account
with that From). The account is decided from the current settings and the From address (case-insensitive) at each send and save.

| Key | Action |
|---|---|
| ge's editorleaf keys | editing (as in ge) |
| C-c C-c | send (confirmation; saves to the file first if unsaved; the job state is shown on the echo line; `\Answered` / `$Forwarded` on the source) |
| C-x C-s | save to the file and to Drafts (APPEND to Drafts, the previous draft is deleted) |
| C-c C-a | attach a file (chosen as with ge's C-x C-f; adds an `Attach:` line at the end of the headers; you can keep choosing; C-g ends) |
| C-c C-o | on an `Attach:` line, open that file (xdg-open; confirmation if it may be executable). Elsewhere opens a URL as in ge |
| C-c C-s | on an `Attach:` line, copy that file to another place (destination chosen as with C-x C-f; overwriting is confirmed) |
| C-c C-k | discard (confirmation; deletes the draft file and the saved draft; closes the window if there are others) |
| C-c Tab / F3 | address completion (address book candidates on To, Cc, Bcc and Reply-To lines, account addresses on the From line; "Address completion" below; ge's LSP completion elsewhere) |
| C-c C-r | add every member of an address book group (tag) to the recipients ("Address book" below) |
| C-c C-w | choose a signature to insert, replace or remove ("Automatic values and signatures" below) |
| C-c C-t | choose a template and insert it into the body, with its subject if it has one ("Templates" below) |

The minibuffer for choosing files (attachments, attachment destinations; also C-c C-s of the message window) works like ge's C-x
C-f: the contents of the typed path's directory appear in a popupmenu, filtered by the typed name (names starting with it, then
containing it; case-insensitive; directories end with `/`; names starting with `.` only when you type `.`). ↑↓, C-n, C-p choose,
Tab completes (entering a directory), Enter goes to the chosen candidate or decides the typed file. Alt+Enter decides the typed
path even when there are candidates. `~` is home. Attaching starts in the directory of the previous attachment (at first the
directory gemail was started in); saving starts in the previous save directory (at first `~/Downloads`, otherwise home).
Choosing a directory ending with `/` as the destination keeps the original name. ge's C-x C-f is in ge's main package and cannot
be used from gemail, so it is built from the same parts (editorleaf's minibuffer and gecore's popupmenu). `Attach:` accepts a
path or a `file://` URL.

The send confirmation (y/n in the minibuffer) is "Send to N recipients? (To: … / Cc: … / Bcc: …)", followed by warnings (more than
3 per field become "N more"): a sender with a sample address (example domain), a sender that is not the address of any account (with the account it is sent
through), no subject, the body (without quotes and
signature) mentions an attachment (添付, attach, 同封) but there is none, recipients with a domain different from From
(subdomains count as the same), duplicate addresses (case-insensitive; the first is kept, the others removed and shown).

A y/n question that does not fit the window (send, resend, adding / creating / deleting contacts, deleting a mailbox,
overwriting a file, opening a possibly executable file, sorting) shows only a short question in the minibuffer (e.g.
`Send to 4? (2 warnings)`), with Yes, No and the details (every recipient, every warning, the path …; long lines wrapped)
in a popup below it. Type `y` / `n` or choose Yes / No and press Enter; C-g is No. A question that fits stays a one-line y/n.

Header errors (unknown headers, lines not shaped like headers, malformed recipient or sender addresses, missing attachment
files, no recipients) move the cursor to that line when sending or saving, and the reason is shown on the echo line (saving a
draft does not check the shape of recipients). After sending, the file is deleted and the buffer becomes read-only (the display stays).

The sender of a reply or forward is the account whose address is in To, Cc or Bcc of the original message; if there is none, the
account the message is in. If there are several, the account the message is in wins, then the first one in the order To, Cc,
Bcc. Replies to and forwards of a message you sent from the account it is in (Sent, for example) stay with that account.

Mail sent with Cc and Bcc keeps both in the copy in Sent, and the message window shows them. Bcc is written only to that copy,
never to the message sent to the recipients. Replying (to all) to or forwarding a message in Sent does not put the Bcc
recipients in the draft. The raw view and saving as .eml do include Bcc, so anyone given that .eml can see them.

A reply gets `Re:`, goes to Reply-To or From (reply all adds everyone but yourself to Cc), gets `In-Reply-To` and `References`,
and quotes with a heading such as "On 2006-01-02 15:04, Name wrote:" and `> `. A forward gets `Fwd:`, a list of the headers, and
the attachments. Unsaved changes are saved to Drafts when the window is closed. Retrying a send is ESC-x `mail-send-retry` /
`mail-send-force`. Before a retry it asks "Resend? (sent via SMTP host:port from the current settings; the sender stays … as
written)" (the server is the one of the current settings after reload; the sender and the envelope sender stay as when the job
was made; if the sender is a sample address, a warning says to write the message again). Retrying only the save to Sent is not confirmed.

Messages for a failed send (failed), unknown delivery (unknown) and a failed save to Sent (save_failed) include the account (ID
and display name), the SMTP server (host:port) and the stage (connect, TLS, STARTTLS, greeting (EHLO), authentication, MAIL FROM,
RCPT TO, DATA, saving to Sent (IMAP)). The same text appears on the echo line, in the job state of the compose window and in
`gemail.log` (`send <job>: failed: …`). Passwords never appear. The text follows the UI language (catalog `smtp.stage.*`, `smtp.err.*`; the detailed reason from the server is not translated). The job record keeps the text in the language used at the time of the failure. Examples in English:

```
Send: account home (Home), SMTP smtp.example.jp:587: failed at connecting: dial tcp: lookup smtp.example.jp on 192.0.2.53:53: no such host
Send: account home (Home), SMTP 127.0.0.1:21026: failed at authentication: SMTP error 535: Authentication failed
```

The workspace stores the location of the draft file, and starting again without arguments reopens it.

#### Automatic values and signatures

The Cc, Bcc, importance, read receipt and signature of the configuration (1.5 and 1.6 of [configuration.md](configuration.md))
are written into the draft text of new messages, replies, replies to all and forwards. Nothing is added silently on sending, so
you can change them, or delete the line, for each message.

- An address already in To, Cc or Bcc is not added again.
- The signature inserted from the start (`signature`) goes just below where you write when the window opens (before the quote or
  the forwarded message), after an empty line and the separator line `-- `. If the signature itself starts with a `--` line, the separator is not doubled.
- **When you change From to another account**, values still as inserted are switched to those of the new account, and the echo
  line says so (C-_ undoes it). Values you changed, deleted or added yourself stay. The signature stays if you edited it, wrote
  on the line right below it, or chose it with C-c C-w. While From is an address of no account, the previous account's values stay.
- Nothing is added to a draft opened from Drafts, and changing From does not switch anything in it (the record of what was
  inserted is only in the `.json` of the local draft).
- If a signature file cannot be read, the draft is made without a signature and the reason is shown on the echo line.

C-c C-w (ESC x `mail-insert-signature`) lists the signatures in a popup (type to filter, Enter to choose). The chosen signature
goes in at the cursor with an empty line before and after it, and the cursor stays on the line you were writing. A line is never
split: the signature goes below it (above it if the cursor is at its start). A configured signature already in the body is
removed, so there is only one. With the cursor in the headers or inside that signature, it is replaced in place (in the headers
with no signature yet, the new one goes where the initial one would). "(no signature)" removes it. A signature you wrote by hand
is not touched.

#### Templates

C-c C-t (ESC x `mail-insert-template`) lists the templates (1.7 of [configuration.md](configuration.md)) in a popup (type to
filter, Enter to choose). The chosen template goes into the body at the cursor (at the start of the body if the cursor is in the headers).

- No separator line `-- ` is added. Signatures are not touched, and you can insert any number of templates.
- A template of several lines is put on lines of its own, with the cursor at its start (to fill in a name, for example). A one-line
  template goes in even in the middle of a line, with the cursor after it.
- The `subject` of the template goes before the current subject: `template subject; original subject` (for example
  `Your order has been shipped; Re: My order`). With an empty subject, only the template's is put in. If a template's subject
  is already at the front, it is replaced, not repeated.
- One C-_ undoes both the body and the subject.

#### Headers sent


| Compose window | Headers sent |
|---|---|
| `Importance: high` | `Importance: high`, `Priority: urgent`, `X-Priority: 1` |
| `Importance: normal` | `Importance: normal`, `Priority: normal`, `X-Priority: 3` |
| `Importance: low` | `Importance: low`, `Priority: non-urgent`, `X-Priority: 5` |
| `Disposition-Notification-To: address` | the same |

`Importance` and `Priority` are from RFC 2156; `X-Priority` is not a standard but is widely read (values as in [MS-OXCMAIL]
2.2.3.2.5). `Disposition-Notification-To` is RFC 8098. Whether a receipt is returned is up to the recipient, and gemail does not
answer receipt requests in mail you receive.

### Address book (addressbook)

Local vCard (written as 4.0; 3.0 can be read). The location is `[addressbook] path` of accounts.toml (a directory holds one
`<UID>.vcf` per contact; a file ending in `.vcf` holds everyone). The default is `$XDG_DATA_HOME/gemail/contacts/`
(`~/.local/share/gemail/contacts/`). Files are 0600, directories 0700, written to a temporary file and replaced. Unknown
properties (ADR, PHOTO …) are written back as read. There is no synchronization with servers (CardDAV etc.).

- **Groups are tags** (vCard `CATEGORIES`). Hierarchies such as departments are separated by `/` (`Sales/Team1`). Choosing
  `Sales` includes the people of `Sales/Team1` and `Sales/Team2`.
- **Adding**: C-c C-b in the message window (ESC x `mail-contact-add`). Choose from the addresses of the sender, Reply-To, To and Cc
  (Tab completes when there are two or more; the default is the sender); for a new contact it asks for the name (default: the
  display name in the message), then tags (separated by `, `; Tab completes existing tags). For an address already in the book
  (case-insensitive), it only adds the tags.
- **Address completion** (plan A, `mailcomposeleaf/complete.go`): uses ge's completion (editorleaf's LanguageService and ge's
  completion list). The overlay of cmd/gemail wraps ge's `lspService` with `mailcomposeleaf.WrapLanguageService`, which returns
  address book candidates only on the To, Cc, Bcc and Reply-To lines (including continuation lines) of drafts
  (`compose/*.eml` in the state directory). Everywhere else, and in buffers that are not drafts, ge's LSP is used as is.
  Candidates are the addresses (each one, if a person has several) of contacts whose name, address, organization, tags or note
  contain the text being typed (from the previous "," or the header's ":" to the cursor), and tags (`#Sales  group  3 people`;
  choosing one inserts all members not yet present). Addresses already in the same header are not offered. Typing ",", ", " or
  "@" opens the list automatically (typing on filters it; it closes when nothing matches), and C-c Tab and F3 open it (a single
  candidate is inserted directly). Look and operation are the same as ge's LSP completion (↑↓ choose, Enter, C-g cancels).
  If ge renames `lspService`, the overlay must be fixed.
- **Sender completion**: on the From line the candidates are the addresses of your accounts, not the address book, and the chosen
  one replaces the sender (the cursor may be anywhere on the line). The current sender is not offered, so with two accounts C-c
  Tab / F3 switches to the other one. While typing, those matching the name, address, account name or ID are offered (all of
  them if none match). Typing "@" opens the list only when something matches.
- **Send / receive history** (`leaf/internal/addrhist`): recipients you send to (when the send is accepted) and senders of mail you
  read for the first time are recorded in `address-history.json` (0600) in the state directory, per address with name, send
  count, receive count and time of last use. Beyond 1000 entries, the least recently used are dropped. Address completion offers,
  after the address book candidates, history entries not in the address book in order of use count (newest first on ties) as
  `history  sent 3, received 2`, and tags (groups) after those.
- **Adding when sending**: when a send is accepted, recipients in To, Cc and Bcc that are not in the address book are counted and
  it asks "2 recipients are not in the address book (Arai <arai@example.jp> and others). Add them?". On y it asks for tags (Tab
  completes; may be empty) and adds them all. To stop asking, set `[addressbook] ask_on_send = false`.
- **A group as recipients**: C-c C-r in the compose window (ESC x `mail-insert-group`). Choosing a tag (Tab completes) appends the
  preferred address (the one with the smallest `PREF`) of everyone with that tag to the end of the To, Cc or Bcc line the cursor
  is on (otherwise To). Addresses already in To, Cc or Bcc are not added. To hide recipients from each other in a mass mailing,
  use it on the Bcc line.
- **The address book window** (`contactsleaf`): ESC x `mail-contacts [filter]`. A window that looks and works like the mailbox and
  list windows opens in a split (C-x 0 closes it). Columns: mark, name, address (the primary one and `+count` if several),
  organization, tags. The mode line shows the number of people, filter count, number of marks and the address book location.

  | Key | Action |
  | --- | --- |
  | Enter | edit (opens in the simple form) |
  | f | type a filter (name, address, organization, tags, note; `#word` matches tags containing the word; filters as you type; Enter / C-g leave) |
  | Space / C-@ | mark / unmark and go to the next |
  | m | new message to the marked people (or the selected one) |
  | M-n | new contact (opens in the simple form) |
  | d / Delete | delete (confirmation; the marked people if any. The vCard is kept in `contacts-removed/` in the state directory as 0600; to restore, move that file back into the address book directory) |
  | t | add / remove tags ("Customers, -Sales": entries starting with - are removed, together with the tags under them; Tab completes) |
  | c | copy "name <address>" (ge's kill buffer and the clipboard; joined with , when there are marks) |
  | E | open the vCard file as is in ge's editor |
  | C-l / ? | reload / all keys |

- **The simple form** (`contactsleaf/form.go`): lines `名前: / メール: / 組織: / 電話: / タグ: / メモ:` (in the English UI
  `Name: / Email: / Org: / Tel: / Tags: / Note:`; either is accepted when reading). Email, phone and tags are separated by ",",
  and the first email becomes preferred (`PREF=1`). Lines after the first of a note start with whitespace. Lines starting with
  `#` are explanations. It is written to `contact-edit/` in the state directory as 0600 and opened in a ge editor window; every
  save (C-x C-s) reads it and writes it back to the vCard (items not in this form, such as addresses and photos, are kept; the
  work / home types of emails are kept too). If it is malformed, nothing is written back and the echo line shows the line and
  the reason. A contact without an email address, unknown items or a duplicated item are errors. Addresses also used by other
  contacts are only reported. Files in `contact-edit/` older than a day are deleted the next time one is opened.
- **Editing / adding**: ESC x `mail-contact-edit`. Choosing a contact (Tab completes) opens it in the simple form. Entering a
  "name <address>" not in the address book asks for confirmation and tags, creates it, then opens it. To open the vCard as is,
  use E in the address book window.
- Address completion works on the To, Cc and Bcc lines of the compose window ("Address completion" above).

### Known limitations (windows wrapping editorleaf)

- The window is not an `*editorleaf.Editorleaf` itself. So ge features that check by type whether the current window is
  editorleaf (ESC x `multiple-cursors`, showing git diffs, recording recent files …) do not work in the message and compose windows.
- Conversely, "open file" requests from ge's explorer etc. (editorleaf's DispatchLeafRequest) do not reach the message and compose
  windows and open in an ordinary editorleaf window (a compose window is never replaced by another file). Without an ordinary
  editorleaf window, nothing opens.
- After switching the message or compose window to another buffer with C-x b etc., the window's mail keys do not work (the
  compose window says it is not showing the message being written). C-x b returns to the draft.
- Extracted attachments cannot wait until xdg-open has read them, so they are deleted after 12 hours (the next time one is opened).
- When switching messages, the message window keeps showing the previous message until the new one is loaded ("loading" appears
  only on the first display and when restoring the workspace).

## Tests

```bash
cd leaf && go test -race ./... && GOWORK=off go test -race ./...    # with go.work (local ge source) and without (published)
go test -race ./mailcore/... ./smtp ./account                        # root
```

- Leafs run with a fake Core (`internal/fakecore`) and tcell's mock screen. editorleaf opens the terminal at the first
  `screen.Get()`, so `leaftest` first injects tcell's mock screen (`tcell.ShimScreen`) and registers a language mode for tests.
  For the message and compose windows the tests check buffer contents, read-only state, file locations and permissions, mail
  keys, sending, saving drafts, the cursor moving to the line of a header error, and restoring the workspace. Core calls are
  recorded to check that only identifiers pass between Leafs, that drawing and key input are not blocked when Core stalls (the
  fake Core's Gate makes it wait), and saving and restoring the workspace (loading only by drawing, without calling Resume).
- All default key bindings of every Leaf can be parsed by keychord.
- The key and command lists of docs/keys.md and keys.ja.md match the window definitions (`TestKeysDoc`, `TestCommandsDoc`;
  on a mismatch regenerate with `GEMAIL_UPDATE_DOCS=1 go test -p 1 ./...`).
- `mailcore/compose` is tested with our own Provider and the real Core: replies, forwards, saving and reading drafts.

### Record of checks on the real screen

Records of checks made on the real screen during development (behavior at that time; where it differs now, the relevant
section says so). All of them ran against our own Provider on 127.0.0.1 with a test Maildir and test user, and a mock SMTP on
127.0.0.1 that only writes received mail to files, with `bin/gemail` in tmux.

- **2026-12-18**: three windows with `ESC x mail`; unread counts, Japanese folder hierarchy (modified UTF-7), ISO-2022-JP subject
  and body; from the list to the message, showing and saving attachments, HTML as text (no script or style, images as alt, links
  as URLs); reply (quote, recipients, subject), saving a draft (creating Drafts if missing), sending (saved to Sent, draft
  deleted, the original marked answered), In-Reply-To and References of the mail received by the mock SMTP; searching and going
  back, creating, renaming and deleting folders; quitting and starting again without arguments restores the same mailbox and
  selection. Fixed then: unread counts reset to 0 when watching started (imapclient's first Status), unselected windows left
  empty after restoring the workspace, terminal columns shifted by ambiguous-width characters (box drawing, ●).
- **2026-12-19, editorleaf windows**: the message is read-only (mode line `%%`, subject as the file name) with long lines wrapped;
  M-r opens compose with the cursor at the start of the body; Japanese input and C-x C-s (saved to the file and Drafts, no backup
  left); C-c C-c without recipients or with a malformed one moves the cursor to that line; the `Attach:` line of C-c C-a; sending
  (arrives at the mock SMTP, In-Reply-To, References, attachment, saved to Sent, removed from Drafts, file deleted and buffer
  read-only, answered mark on the original); quitting and starting without arguments restores the draft being written; C-c C-k
  discards, closing the window and deleting the file.
- **2026-12-20, mail screen, replacement, Mail mode**: `ESC x mail` creates the RootTree `mail`, F6 returns to `main`, and `ESC x
  mail` again returns without recreating it; the message window is colored by Mail mode (addresses, quote depth, signature); C-c C-o
  extracts the attachment to `open/` as 0600 and passes it to xdg-open (a stand-in that records its arguments); M-a replaces that
  window with compose (no split); the send confirmation shows recipients, external domains, a forgotten attachment and
  duplicates; quitting and starting without arguments restores the `mail` RootTree and the replacing compose window, and sending
  from it returns to the message window with the answered mark on the original; choosing a draft in Drafts turns the message
  window into compose, and choosing a message in INBOX returns to the message without leaving files. Fixed then: a long send
  confirmation hid the question (now the question comes first), an unchanged draft file was left when returning to the message.
- **2026-12-20, restoring at startup, address book**: starting again without arguments restores the mail screen (selected mailbox
  and message); C-c C-b in the message window adds the sender and recipients (Tab completion of addresses and tags, 0600 `.vcf`
  in `~/.local/share/gemail/contacts/`); C-c C-r in the compose window with a group puts both members of its subgroups into To,
  and on the Bcc line people already in To are not added; `mail-contacts #tag` opens the address book window; `mail-contact-edit`
  opens the simple form and saving writes it back. Embedded images were tested by unit tests only, for lack of a Kitty graphics terminal.
- **2026-12-20, destination popup and key hint row**: the hint row appears below the mode line of the four windows; Space twice →
  m shows the account's mailboxes with hierarchy and unread counts in a popup, INBOX marked "(current mailbox)" and the first
  selectable row (Drafts) selected; typing "20" leaves only `Archive/2026` and Enter moves the 2 messages; in the popup of c,
  typing a folder name narrows it, and C-g closes without doing anything.
- **2026-12-20, key hint row** (it was at the top then; later moved to the bottom, below the mode line): hint rows in the four
  windows, dropping items to fit the width; the body starts below the hint row; `?` opened the full key list in a read-only window
  then (now the minibuffer); the compose window has a hint row too; `ESC x mail-key-hints` hides all hint rows and brings them back.
- **2026-12-20, keys of the list and mailbox windows**: typing characters (`xyz`) in the list does not filter; f enters the input
  with the head of the filter row highlighted and the cursor at the end of the input (no cursor when not typing); after C-g the
  filter remains, and f, C-u, Enter clear it; Space twice marks 2 messages and m moves them to Archive; d deletes the cursor row;
  Enter shows the message; s searching a word changes the mode line to the search-results form and b returns to the original 5
  messages. In the mailbox window too, `-` goes into the filter while typing, and after C-g it folds.

## Open issues

- The list filter applies only to loaded messages (server search s / S covers everything).
- HTML inside the message window is only converted to text (tables are just laid out row by row). Images are embedded only on Kitty graphics terminals
  (others show `[画像: alt]`).
- Address completion adds candidates from the address book and the send / receive history to ge's completion on To, Cc and Bcc
  lines. There is no address book synchronization (CardDAV etc.).
- Known limitations of the message and compose windows: see "Known limitations (windows wrapping editorleaf)".
- Forwarded attachments are extracted to temporary files in the state directory. They are deleted on send or discard, but
  remain after an abnormal exit.
- Prompts have only the basic editing keys of ge's minibuffer (no completion except when choosing files).
- Deleting a mailbox with children leaves the children, as IMAP specifies, and the parent is shown as an intermediate level.
  The confirmation does not mention the children.
- Choosing "no" in the confirmation for deleting a draft does nothing, because the confirmation mechanism does not report "no".
