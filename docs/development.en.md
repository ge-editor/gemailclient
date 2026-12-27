# Development guide

日本語: [development.md](development.md)

For people changing gemailclient. For using it, see [getting-started.en.md](getting-started.en.md).

## Modules and build

| Module | Location | Depends on ge |
|---|---|---|
| `github.com/ge-editor/gemailclient` | top of the repository | no (if mailcore or others import gecore by mistake, the build fails) |
| `github.com/ge-editor/gemailclient/leaf` | `leaf/` | yes (gecore, editorleaf …; the root module comes from the same repository through `replace ../`) |
| `gemailclient/verify/gomaildir` | `verify/gomaildir/` | no (verification program for go-maildir / Dovecot compatibility) |

```bash
scripts/gen-gowork.sh ../ge     # go.work (not committed). A ge clone, or a ge development directory with a go.work
cmd/gemail/build.sh             # bin/gemail
go build -o bin/imapprovider ./cmd/imapprovider
```

- go.work uses your local ge source. Without go.work (`GOWORK=off`), the published ge modules listed in leaf/go.mod are used.
  Make sure both pass.
- When ge-dev gains a module (the build says `cannot find module providing package github.com/ge-editor/…`), run
  `scripts/gen-gowork.sh` again to recreate go.work.
- `cmd/gemail/build.sh` needs ge's main package, so go.work must contain the ge source.
- go-imap v2 is used through a fork (github.com/ge-editor/go-imap) with `replace`. How to switch versions: "go-imap fork" in
  [imapprovider.en.md](imapprovider.en.md).

## Tests

```bash
gofmt -l . leaf                                            # should print nothing
go vet ./... && go test -race ./...                        # root
(cd leaf && go vet ./... && go test -race ./...)           # windows (with go.work)
(cd leaf && GOWORK=off go test -race ./...)                # windows (published ge)
LANG=C go test ./...                                       # independent of the locale
GEMAIL_DOVECOT_IT=1 go test -race ./maildir ./imapprovider ./backend/imapclient ./mailcore/core
cmd/gemail/build.sh /tmp/gemail-check                      # it builds
cmd/gemail/check-keys.sh                                   # ge does not take any key of the mail windows
```

- All tests connect only to mock servers on 127.0.0.1 (`internal/mockpop3`, the go-smtp server, our own IMAP Provider) or to
  a private Dovecot. They never connect to real mail servers.
- With `GEMAIL_DOVECOT_IT=1`, `internal/dovecottest` creates an unprivileged Dovecot (127.0.0.1:10143) in a temporary directory,
  uses it and stops it. The system Dovecot's configuration and service are not touched. The tests fail if port 10143 is in use.
- Tests point the settings and state directories to temporary directories (`GEMAIL_STATE_DIR`, `XDG_STATE_HOME`,
  `XDG_CONFIG_HOME`). They do not write to your `~/.config` or `~/.local`.

## Documents checked by tests

Parts of the documentation are generated from definitions, and tests detect mismatches.

| Document | Source | Test | How to fix |
|---|---|---|---|
| between `<!-- keys:… -->` markers in [keys.md](keys.md) and [keys.en.md](keys.en.md) | key tables of each window (`ui.KeyDef`), the windows' Ex commands, gemail's global Ex commands, the i18n catalog | `TestKeysDoc`, `TestCommandsDoc` (leaf/) | `(cd leaf && GEMAIL_UPDATE_DOCS=1 go test -p 1 ./...)` |
| templates in [contrib/config/](../contrib/config/), tables of chapters 1 and 2 of [configuration.md](configuration.md) and [configuration.en.md](configuration.en.md) | TOML tags of `account.Config` and `imapprovider.Config` | `TestTemplates` (account, imapprovider; spam.toml and [spam.en.md](spam.en.md): spam) | by hand (the templates must load, and no key may be missing or unknown) |

When adding a configuration key, update the struct, both templates (ja, en) and both configuration documents (ja, en).
When changing keys or commands, regenerate keys.md.

## Documentation rules

- Each document exists in Japanese (`<name>.md`) and English (`<name>.en.md`), linked to each other at the top. When you change
  one, change the other.
- UI strings are in the catalogs `i18n/ja.go` and `i18n/en.go` ("Languages (i18n)" in [leaf.en.md](leaf.en.md)).
- Sample addresses and servers use example domains (`example.jp`, `example.com` …). gemail warns about example domains as
  "left as a sample", so tests that do not check that warning use `home.arpa` or similar.
- Do not write user names, host names, real domains or passwords.

## Verification environments

- [verify/dovecot/README.md](../verify/dovecot/README.md): an unprivileged Dovecot 2.3 (127.0.0.1:10143). `./setup.sh` generates its configuration (Japanese only).
- [verify/gomaildir/README.md](../verify/gomaildir/README.md): Maildir compatibility table of go-maildir v0.6.0 and Dovecot (Japanese only).

## Map of developer documents

| Document | Contents |
|---|---|
| [mailcore-design.en.md](mailcore-design.en.md) | Design record of mailcore (identifiers, layers, events) |
| [imapclient-core.en.md](imapclient-core.en.md) | Implementation of the IMAP client, Core and account |
| [leaf.en.md](leaf.en.md) | Structure and behavior of the mail windows for ge |
| [imapprovider.en.md](imapprovider.en.md) | Implementation of the IMAP Provider and library choice |
| [pop3-smtp.en.md](pop3-smtp.en.md) | Receiving with POP3 and sending with SMTP (ordering without duplicates or loss) |
