# NOTICE / 他のソフトウェアの表記

gemailclient is licensed under the MIT License (see [LICENSE](LICENSE)).
This file lists code derived from other projects and the libraries gemailclient depends on.

gemailclient は MIT ライセンスです（[LICENSE](LICENSE)）。ここには、他のプロジェクトを元にしたコードと、
依存しているライブラリを挙げます。

## Derived code / 元にしたコード

| File | Origin | License |
|---|---|---|
| `imapprovider/message.go` (SEARCH matching: `searchCtx.match`, `matchDate`, `matchHeaderFields`, `matchEntity`) | `imapserver/imapmemserver` of [go-imap](https://github.com/emersion/go-imap) — Copyright (c) 2013 The Go-IMAP Authors | MIT |

## Patched dependency / パッチを当てた依存

go-imap v2 is used through the fork [ge-editor/go-imap](https://github.com/ge-editor/go-imap)
(`replace` in `go.mod` and `leaf/go.mod`). The fork adds OBJECTID (RFC 8474) MAILBOXID, server-side
SORT (RFC 5256) and a fix for IDLE on dropped connections. It keeps the original MIT License
(Copyright (c) 2013 The Go-IMAP Authors). See [docs/imapprovider.md](docs/imapprovider.md#go-imap-のフォーク).

## Direct dependencies / 直接の依存

| Module | License |
|---|---|
| github.com/emersion/go-imap/v2 (via github.com/ge-editor/go-imap/v2) | MIT — Copyright (c) 2013 The Go-IMAP Authors |
| github.com/emersion/go-message | MIT — Copyright (c) 2016 emersion |
| github.com/emersion/go-smtp | MIT — Copyright (c) 2010 The Go Authors, (c) emersion |
| github.com/emersion/go-sasl | MIT — Copyright (c) 2016 emersion |
| github.com/emersion/go-maildir | MIT — Copyright (c) 2014 Lukas Senger |
| github.com/BurntSushi/toml | MIT — Copyright (c) 2013 TOML authors |
| golang.org/x/crypto, golang.org/x/net, golang.org/x/text | BSD-3-Clause — Copyright 2009 The Go Authors |
| modernc.org/sqlite (with modernc.org/libc, mathutil, memory; contains SQLite, public domain) | BSD-3-Clause — Copyright (c) 2017 The Sqlite Authors |
| github.com/gdamore/tcell/v3 (leaf) | Apache-2.0 |
| github.com/ge-editor/gecore, editorleaf, gelog, keychord, locale, theme, utils (leaf) | MIT — Copyright Ai Takeuchi |

The `gemail` executable is built from [ge](https://github.com/ge-editor/ge) with the mail Leafs added,
so it also contains ge and ge's own dependencies (for example tree-sitter grammars); see the licenses in
those repositories. The full license texts of all modules are in the module cache
(`go env GOMODCACHE`) or can be listed with a tool such as `go-licenses`.

`gemail` の実行ファイルは ge にメールの Leaf を加えて作るので、ge と ge の依存（tree-sitter の文法など）も
含みます。それぞれのリポジトリのライセンスを見てください。
