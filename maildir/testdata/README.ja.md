# maildir/testdata

English: [README.md](README.md)

verify/dovecot の Maildir（Dovecot 2.3.19.1 と verify/gomaildir の操作で作ったもの）から 2026-12-17 に写した実物。

| ファイル | 元 |
|---|---|
| `inbox.dovecot-uidlist` | `Maildir/dovecot-uidlist`（ヘッダ N9 なのに UID 10 の行がある、ファイルの無い UID 3・8 の行が残っている） |
| `archive.dovecot-uidlist` | `Maildir/.Archive/dovecot-uidlist` |
| `archive2026.dovecot-uidlist` | `Maildir/.Archive.2026/dovecot-uidlist`（行に拡張フィールド `G…` がある） |
| `inbox.dovecot-keywords` | `Maildir/dovecot-keywords` |
| `archive.dovecot-keywords` | `Maildir/.Archive/dovecot-keywords` |
| `subscriptions` | `Maildir/subscriptions`（バージョン 2。`&TtVOyw-` は「仕介」） |
| `dovecot-uidvalidity` | `Maildir/dovecot-uidvalidity` |
| `filenames.txt` | `Maildir` の `cur/`・`new/` にあったファイル名（中身は空で再現する） |
