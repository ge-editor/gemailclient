# Dovecot verification environment (gemailclient plan, step 1)

日本語: [README.ja.md](README.ja.md)

Uses the system Dovecot 2.3.19.1 of the development machine (`/usr/sbin/dovecot`) to run **a separate instance with ordinary
user privileges**, entirely within this directory. `/etc/dovecot` and the system's dovecot service are never touched.

- Listens on: `127.0.0.1:10143` (IMAP only, plain text, no SSL)
- Test user: `testuser` / password `testpass` (`users.passwd`, PLAIN)
- Mail location: `verify/dovecot/Maildir` (Maildir++, default LAYOUT, separator `.`)
- base_dir=`run/` state_dir=`state/` logs=`log/`
- Both the internal user and the login user are the user who ran setup.sh (`$USER`)

> `dovecot.conf` and `users.passwd` contain the absolute path of this directory and the name of the user running it, so
> they are not committed. `./setup.sh` generates them from the templates `dovecot.conf.in` and `users.passwd.in`
> (replacing `@DIR@` `@USER@` `@GROUP@` `@UID@` `@GID@`). To change the configuration, edit the templates.

## Files

| File | Contents |
|---|---|
| `dovecot.conf.in` | Template of the dedicated configuration (a single file that does not read `/etc/dovecot`) |
| `users.passwd.in` | Template of the passwd-file (used as both passdb and userdb). One test user |
| `setup.sh` | Generates `dovecot.conf` and `users.passwd` from the templates and creates `run/ state/ log/ Maildir/` |
| `mail/*.eml` | Four test messages to load (`04-iso2022jp.eml` has its subject, sender and body all in ISO-2022-JP) |
| `imap-session.py` | Script that sends IMAP line by line over a raw socket and records the responses (instead of typing by hand) |
| `imap-session.log` | Result of running the above (the raw IMAP conversation). Created by each person's own run and not in the repository (`.gitignore`) |
| `.gitignore` | Excludes `run/ state/ log/ Maildir/`, the generated `dovecot.conf` and `users.passwd`, and `imap-session.log` |

## Starting and stopping

`/usr/sbin` is not in PATH, so call it by its full path. `doveadm` is in `/usr/bin`.

```bash
cd verify/dovecot                                 # from the repository root
./setup.sh                                       # generate the configuration (first time, and after changing the templates)
/usr/sbin/dovecot -c "$PWD/dovecot.conf" -n      # check the configuration
/usr/sbin/dovecot -c "$PWD/dovecot.conf"         # start (as a daemon)
/usr/sbin/dovecot -c "$PWD/dovecot.conf" stop    # stop
```

Give `doveadm` the same configuration (it connects to the sockets in `run/`):

```bash
C="-c $PWD/dovecot.conf"
doveadm $C user testuser
doveadm $C auth test testuser testpass
doveadm $C mailbox list -u testuser -s
doveadm $C fetch -u testuser 'uid flags hdr.subject' mailbox INBOX
```

Its base_dir and port differ from those of the system's dovecot (`/usr/sbin/dovecot -F`, another PID), so both can run at the same time.
This instance (`instance_name = gemail-verify`) is registered in `state/instances`.

## Recreating the test data

```bash
/usr/sbin/dovecot -c "$PWD/dovecot.conf" stop
rm -rf Maildir && mkdir Maildir
/usr/sbin/dovecot -c "$PWD/dovecot.conf"
C="-c $PWD/dovecot.conf"
for f in mail/*.eml; do doveadm $C save -u testuser -m INBOX < "$f"; done
doveadm $C mailbox create -u testuser -s Archive
python3 imap-session.py | tr -d '\r' > imap-session.log
```

Note: in the observations below, the INBOX UIDs start at 5–8 because the first load was removed with `doveadm expunge` and loaded
again (which also confirmed that UIDs are not reused). Recreating the data with the steps above gives UIDs 1–4.

Note: `imap-session.py` originally had UIDs 5–8 hard-coded; it was changed to UIDs 1–4 for step 2.
The current `Maildir/` and `imap-session.log` have been overwritten by the verification of step 2 (`../gomaildir`).
The observations below are from the first run (UIDs 5–8).

## Results (2026-12-17)

Everything succeeded. No errors or warnings in the log (`log/dovecot.log`).

1. Started with `dovecot -c` → LISTEN on `127.0.0.1:10143`; user / auth test / mailbox / fetch / save / expunge work with `doveadm -c`.
2. Loaded four messages with `doveadm save`; created and subscribed a mailbox with `doveadm mailbox create -s Archive`.
3. IMAP (see `imap-session.log`):
   - LOGIN (PLAIN, clear text) succeeded. CAPABILITY includes `UIDPLUS MOVE CONDSTORE QRESYNC IDLE` and others, but not `SPECIAL-USE`.
   - LIST → `Archive`, `INBOX` (separator `.`). LSUB → `Archive` (already subscribed because it was created with `-s`; INBOX is not in the subscription list).
   - Mark read `UID STORE 5 +FLAGS (\Seen)`, flag `UID STORE 6 +FLAGS (\Flagged)`,
     keywords `UID STORE 8 +FLAGS (\Seen $Important gemail_todo)` → unknown keywords were added to FLAGS/PERMANENTFLAGS automatically.
   - Move `UID MOVE 7 Archive` → `COPYUID 1797505649 7 1` (UID 1 in Archive).
   - Delete `UID STORE 6 +FLAGS (\Deleted)` → `EXPUNGE`.
   - Final state: INBOX = UID 5 (\Seen), UID 8 (\Seen $Important gemail_todo); Archive = UID 1 (unread).
4. Also checked with curl: `curl imap://127.0.0.1:10143/ --user testuser:testpass` (LIST),
   `-X 'UID SEARCH ALL'`, `imap://.../INBOX;UID=8` (fetches the body; the ISO-2022-JP ESC sequences come back unchanged as 7bit).

### The ISO-2022-JP message

```
From: =?iso-2022-jp?b?GyRCOzNFREJATzobKEI=?= <yamada@example.jp>      (山田太郎)
Subject: =?iso-2022-jp?b?GyRCRnxLXDhsN29MPiROJUYlOSVIGyhC?=         (日本語件名のテスト, "test of a Japanese subject")
Content-Type: text/plain; charset="iso-2022-jp"
Content-Transfer-Encoding: 7bit
```

Dovecot returns headers as they are, without decoding them (decoding is the client's job).

## Observations of the Maildir (after stopping)

```
Maildir/
├── cur/
│   ├── 1797505656.M148636P20589.host1,S=255,W=265:2,S      UID 5  \Seen
│   └── 1797505656.M219592P20592.host1,S=369,W=379:2,Sab    UID 8  \Seen + keywords 0,1
├── new/                     (empty; right after doveadm save all four were here, and the IMAP SELECT moved them to cur/)
├── tmp/
├── .Archive/                subfolder (Maildir++, so a leading dot + separator ".")
│   ├── cur/1797505656.M193276P20591.host1,S=255,W=265:2,    UID 1  no flags (the base of the file name is the same after the move)
│   ├── new/  tmp/
│   ├── maildirfolder                 0 bytes (marks a subfolder; not present directly under INBOX)
│   ├── dovecot-uidlist               97 B
│   ├── dovecot.index.log             676 B (binary)
│   └── dovecot.index.cache           876 B (binary)
├── dovecot-uidlist                   143 B
├── dovecot-keywords                  27 B
├── subscriptions                     13 B
├── dovecot-uidvalidity               8 B
├── dovecot-uidvalidity.6b23c271      0 B
├── dovecot.index.log                 3340 B (binary)
├── dovecot.index.cache               2356 B (binary)
├── dovecot.list.index.log            1232 B (binary, index of the mailbox list)
└── dovecot.mailbox.log               24 B (binary, record of deletions and renames)
```

`dovecot.index` itself has not been created yet. At this size every change only accumulates in `dovecot.index.log` (the transaction
log), and `dovecot.index` is first written when the log grows large.

### File names

`<time>.M<microseconds>P<PID>.<host name>,S=<bytes>,W=<size with CRLF>:2,<flags>`

- `S=` is the actual file size (LF line endings); `W=` is the size converted to CRLF (= IMAP's RFC822.SIZE).
- The flags follow `:2,`. Standard flags are capitals in alphabetical order: `D`(Draft) `F`(Flagged) `P`(Passed) `R`(Answered) `S`(Seen) `T`(Deleted).
- Keywords are lower case `a`–`z`. The numbers in `dovecot-keywords` map 0→`a`, 1→`b`, and so on.
- Files in `new/` have no `:2,`. `\Recent` does not appear in the file name (it is state kept in the index).
- A file that is `\Deleted` and EXPUNGEd is removed immediately (it does not go to a trash folder).
- Moving between folders keeps the base of the file name (`1797505656.M193276P20591.host1`); a new UID is assigned at the destination.

### dovecot-uidlist (INBOX)

```
3 V1797505648 N9 Gfcacd52370c2236b4a50000064f7c8a2
5 :1797505656.M148636P20589.host1,S=255,W=265
8 :1797505656.M219592P20592.host1,S=369,W=379
```

- Line 1: version 3, `V` = UIDVALIDITY, `N` = next UID, `G` = mailbox GUID.
- After that: `UID :base of the file name` (without the flags part `:2,…`).

`.Archive/dovecot-uidlist`:

```
3 V1797505649 N1 G9e97142a70c2236b4e50000064f7c8a2
1 :1797505656.M193276P20591.host1,S=255,W=265
```

Note: this still says `N1`, but IMAP's UIDNEXT is 2. The uidlist header is not always up to date; the index is authoritative.
(A client that reads the Maildir directly must not trust `N`, and must assume at least the largest UID + 1.)

### dovecot-keywords

```
0 $Important
1 gemail_todo
```

### subscriptions

```
V<TAB>2
<empty line>
Archive
```

The first line is the version; after an empty line come the subscribed folder names, one per line.

### dovecot-uidvalidity

The content is `6b23c271` (hexadecimal, = 1797505649, the last UIDVALIDITY assigned). An empty file of the same name with that
value as its extension, `dovecot-uidvalidity.6b23c271`, is also created.

## What went wrong, and notes

- The first configuration put `{` and settings on one line, as in `service stats { unix_listener ... { user = $USER`, and was
  rejected with `Garbage after '{'`. Dovecot's configuration needs a line break after `{`.
- The first ISO-2022-JP message was recreated because a mistake in the Python code made From a UTF-8 encoded-word
  (this is why the INBOX UIDs start at 5).
- Running `doveadm -c` shows the capability of Pigeonhole (managesieve), but it is harmless because protocols is imap only.
