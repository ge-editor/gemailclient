# go-maildir × Dovecot compatibility check (gemailclient plan, step 2)

日本語: [README.ja.md](README.ja.md)

Operated on `../dovecot/Maildir` with `github.com/emersion/go-maildir` **v0.6.0** (the latest as of 2026-12-17) and checked that
Dovecot 2.3.19.1 sees the result correctly. Also checked the reverse: that go-maildir can read the result of operations Dovecot
made over IMAP. Go 1.27.5 was used.

## Files

| File | Contents |
|---|---|
| `main.go` | The verification program, with three subcommands: `dump`, `ops` and `deliver-only` |
| `dovecot.go` | Reads and writes `dovecot-uidlist` and `dovecot-keywords`, which go-maildir does not handle, only as far as the check needs |
| `imap.py` | Sends the IMAP commands given as arguments in order and shows the raw responses (LOGIN and LOGOUT are added automatically) |
| `logs/1–7-*.log` | Output of each step (not included in the public version; created when you run the steps) |

```bash
cd verify/gomaildir                         # from the repository root
go run . dump ../dovecot/Maildir          # show the uidlist, files, flags and keywords checked against each other
go run . ops  ../dovecot/Maildir          # the go-maildir operations of step 1 (run with Dovecot stopped; assumes the initial state)
go run . deliver-only ../dovecot/Maildir  # add one message each without touching the uidlist
python3 imap.py 'SELECT INBOX' 'UID FETCH 1:* (UID FLAGS)'
```

## Steps and results

0. Recreated the Maildir with the steps in [../dovecot/README.md](../dovecot/README.md). INBOX has UIDs 1–4 (UIDVALIDITY 1797505828) and
   Archive is empty (UIDVALIDITY 1797505829). Dovecot was stopped here.
1. Did the following with go-maildir (`logs/1-goops.log`).
   - Delivered three messages to new/ and assigned UIDs 5, 6 and 7.
   - Marked UID 1 read, and UID 2 flagged and answered. Marked UID 3 read and gave it the keywords gemail_todo and $Important.
   - Moved UID 5 from new/ to cur/ and marked it read. Deleted UID 7.
   - Moved UID 4 (read + $Important) to .Archive.
2. Started Dovecot and looked over IMAP (`logs/3-imap-after-goops.log`). **Everything appeared exactly as done with go-maildir.**
   - INBOX: `MESSAGES 5 RECENT 1 UIDNEXT 8 UIDVALIDITY 1797505828 UNSEEN 2`
     - UID 1 `\Seen`
     - UID 2 `\Answered \Flagged`
     - UID 3 `\Seen gemail_todo $Important`
     - UID 5 `\Seen`
     - UID 6 `\Recent`
   - Archive: `UIDNEXT 2 UIDVALIDITY 1797505829`. UID 1 `\Seen $Important` (the ISO-2022-JP message; RFC822.SIZE 379, the same as the original)
   - UIDVALIDITY did not change and no UIDs were renumbered. There were no errors in the log.
   - Adding one message afterwards with `doveadm save` gave it **UID 8**. UID 7, deleted on the Go side, was not reused.
3. In the other direction, did the following over Dovecot's IMAP (`logs/4-imap-reverse-ops.log`).
   - Set and cleared flags, added the new keyword gemail_later, and removed keywords.
   - MOVEd UID 3 to Archive. Set \Deleted on UID 1 but left it in place, and EXPUNGEd UID 8.
   - Created the folders "仕事" ("work") and Archive.2026, and COPYed to Archive.2026.

   After stopping Dovecot, go-maildir interpreted all the flags and keywords correctly (`logs/5-dump-after-dovecot-ops.log`).
4. Added one message each to new/ and cur/ with go-maildir alone, without touching the uidlist.
   When Dovecot was then started, it assigned **UIDs 9 and 10** by itself (`logs/6-imap-deliver-only.log`).
5. Finally stopped the Dovecot instance. The system's dovecot was not touched.

## Compatibility table

○ = yes, △ = partly, ✕ = no, ― = not applicable or not checked.

| Operation | Is go-maildir enough by itself? | What we implemented | Did Dovecot see it correctly? |
|---|---|---|---|
| Deliver to new/ | ○ `NewDelivery` | Assigning a UID in the uidlist (see the notes below). Delivery does not return the key, so the delivered file was found by listing new/ | ○ Seen as UIDs 5 and 6. Even without registration, Dovecot assigned UIDs itself (9 and 10) |
| Add directly to cur/ | ○ `Dir.Create(flags)` | Same as above | ○ |
| Read, flagged, answered, draft, \Deleted | ○ `SetFlags`. The capitals S F R D T can be used as they are | Nothing | ○ |
| Mark one message in new/ as read | △ `Unseen()` moves **all** messages in new/ to cur/ | `os.Rename(new/KEY, cur/KEY:2,S)` | ○ |
| List new/ (without moving) | ✕ `Messages()` and `Walk()` look only at cur/ | `os.ReadDir(new)` | ― |
| Add and remove keywords | △ Can be handled as lower-case flags (a–z) | Mapping between names and numbers in `dovecot-keywords`, and adding unknown keywords | ○ |
| Move between folders | △ `MoveTo` carries the file name (including the keyword letters) over unchanged | Remove from the source's uidlist and assign a UID at the destination. **Rewrite the keyword letters to the numbers of the destination's dovecot-keywords** (`b` in INBOX became `a` in Archive) | ○ |
| Delete | ○ `Remove` (only for messages in cur/) | Remove from the uidlist. N is not decreased | ○ The UID was not reused |
| Copy | ○ `CopyTo` (creates a new key) | As for a move, assign a UID and rewrite the keywords | Not verified (the reverse, a COPY by Dovecot, is ○) |
| Read Dovecot's files | ○ `Key()` is the base name including `,S=..,W=..` and matches the key in the uidlist | Nothing | ― |
| Read flags and keywords set by Dovecot | ○ Lower-case letters are also returned as Flags | Turning keyword letters back into names | ○ |
| Subfolders (Maildir++) | △ `maildirpp.Split` and `Join` only handle `.A.B` ⇔ `[A B]` | Listing, creating `maildirfolder`, decoding mUTF-7 | ○ `.Archive`, `.Archive.2026` |
| Japanese folder names | ✕ | Conversion to modified UTF-7 ("仕事" is `.&TtVOiw-` on disk. Note: `&TtVOyw-`, created over IMAP in this check, was a typing mistake and is actually "仕介"; found when implementing mutf7 in Phase 1) | ― |
| UIDVALIDITY, UIDNEXT, UID | ✕ | Everything about the uidlist | ○ No conflicts and no changes |
| Subscriptions | ✕ | Not touched this time | ― |
| dovecot.index* | ✕ | Not touched. Dovecot resynchronized by itself | ○ No problems |

## Differences in the file name format

| | Dovecot | go-maildir v0.6.0 |
|---|---|---|
| Form of the key | `1797505828.M934211P21444.host1,S=255,W=265` | `1797505954.2215410001d2af31d467a0cc64354e.host1` |
| Contents | `<seconds>.M<microseconds>P<PID>.<host>` followed by `,S=<actual size>,W=<size with CRLF>` | `<seconds>.<PID><counter><random hex>.<host>`. Neither S= nor W= is added |
| Flags part | After `:2,`, capitals in alphabetical order, then the lower-case keywords | The same (sorted by rune, so capitals come first and lower case after) |
| Files in new/ | No `:2,` | The same (`NewDelivery`) |

- go-maildir's keys have neither S= nor W=, but Dovecot handled them without problems. Dovecot computed RFC822.SIZE by reading the message (219).
  With a large amount of mail, however, it has to read the files for the first size calculation. Whether ge should add `,S=` and `,W=` itself when writing is to be considered.
- go-maildir keeps the `,S=` and `,W=` of existing files as part of the key, so changing flags does not lose them.
- When Dovecot COPYed a go-maildir file, the copy got only W=, as in `...host1,W=219`.
- The two escape `/` and `:` in host names differently (go-maildir uses `\057` and `\072`). It did not matter for the host name in this environment.

## What has to be implemented ourselves (to go into ge's maildir package)

1. **Reading and writing dovecot-uidlist.** Assigning UIDs, removing entries, and dot locking (create `dovecot-uidlist.lock` with O_EXCL, write, and replace by rename).
2. **Managing dovecot-keywords, and rewriting the keyword letters on move and copy.**
3. Listing new/, and moving just one message to cur/.
4. Listing and creating Maildir++ folders, and converting modified UTF-7.
5. Reading and writing subscriptions (not started this time).

## Problems and notes (important)

- **The `N` of the uidlist header cannot be relied on.** Dovecot sometimes only appends new lines at the end and does not rewrite the header.
  In the final state, INBOX had lines up to UID 10 although the header said `N9`. Assigning by `N` alone would **collide with the existing UID 9**.
  The verification code used `max(N, largest UID + 1)`, so there was no problem.
  This relies on the behavior of Dovecot observed here, however, and is not guaranteed by any specification.
  The real value of UIDNEXT is in `dovecot.index*` (IMAP's UIDNEXT was ahead of the uidlist's N).
  **When ge writes, either Dovecot must be stopped or ge must take the same lock as Dovecot. It is also safer to check next_uid in `dovecot.index.log`.** This is left for the next verification.
- **Lines for messages that no longer exist remain in the uidlist.** The lines of the MOVEd UID 3 and the EXPUNGEd UID 8 remained although their files were gone.
  The reader has to treat "a line without a file" as deleted.
- go-maildir's `MoveTo` carries the keyword letters over unchanged. Without rewriting, they become different keywords at the destination.
- go-maildir's Delivery does not return the key. The only way to identify the delivered file is to look at the difference in new/ (this check simply took the newest file).
- Everything here was verified with ge writing while Dovecot was stopped. **Simultaneous writing while Dovecot is running has not been verified** (a separate task, as in 9.5 of the specification, a working note that is not in the repository).
- A message that only has `\Deleted` (T) keeps its file until it is EXPUNGEd. In go-maildir this flag is called `FlagTrashed`.
