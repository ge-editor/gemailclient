# Converting Thunderbird mail to Maildir

`tb2maildir` converts the mail of one Thunderbird account (mbox format) to a new Maildir, keeping the folder hierarchy.
It only reads the original data and never writes to an existing Maildir.

```bash
go build -o bin/tb2maildir ./cmd/tb2maildir
bin/tb2maildir -n ~/.thunderbird/<profile>/Mail/<server>                  # only list the message counts
bin/tb2maildir    ~/.thunderbird/<profile>/Mail/<server> ~/Maildirs/<new name>
```

- Quit Thunderbird first. The tool refuses to convert while the profile is open (`-n` still works).
- It writes to `<new name>.partial`, checks the result against the original, then renames it. After a failure `.partial` is left behind; remove it before trying again.
- It writes nothing if the destination exists, there is not enough free space, or two folders would get the same name.

## What is converted

| Original | Result |
|---|---|
| `Inbox` | INBOX (the Maildir root) |
| `A.sbd/B` | `A.B` (directory names in modified UTF-7) |
| `.` and `/` in a name | `_` (`.` is the Maildir++ hierarchy separator) |
| a name Thunderbird shortened with an 8-digit hash | the original name if one in `folderCache.json` matches the hash, otherwise unchanged |
| read, replied, forwarded, starred | `S`, `R`, `P`, `F` |
| tags | IMAP keywords (`$label1` and so on) |
| unread | placed in `cur/`, so it is not treated as newly arrived |
| date | the topmost `Received`, else `Date`, else the mbox separator |

- Messages marked as deleted (they stay in the mbox until the folder is compacted) are not converted.
- Only the lines Thunderbird added at the top (`X-Mozilla-Status`, `X-Mozilla-Status2`, `X-Mozilla-Keys`, `X-Account-Key`, `X-UIDL`) are removed. Character encodings are not converted.
- `>From ` in a body cannot be told apart from a quotation, so it is kept, and the number of such lines is shown.
- Messages without a recorded status become unread.
- Search folders, filters and address books are not converted. Thunderbird's own Maildir storage is not supported.
