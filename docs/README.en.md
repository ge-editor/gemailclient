# Documentation index

日本語: [README.md](README.md)

Every document exists in Japanese (`<name>.md`) and English (`<name>.en.md`).

## For users (read in this order)

| Document | Contents |
|---|---|
| [getting-started.en.md](getting-started.en.md) | Build, configure and start; the screen and main keys; troubleshooting |
| [configuration.en.md](configuration.en.md) | Every key of the configuration files (accounts.toml, imapprovider.toml), environment variables, file locations |
| [rules.en.md](rules.en.md) | Automatic sorting rules (rules.toml): format and where they are applied |
| [spam.en.md](spam.en.md) | Local spam filter (spam.toml): how to use it and how it works |
| [keys.en.md](keys.en.md) | Every key and ESC x command |
| [imapprovider.en.md](imapprovider.en.md) | The IMAP Provider (used to receive with POP3): how it works, supported commands, cache |
| [../SECURITY.md](../SECURITY.md) | Handling of secrets and reporting vulnerabilities |

Configuration templates: [../contrib/config/](../contrib/config/) (`accounts.toml.en`, `accounts.toml.ja`, `imapprovider.toml.en`, `imapprovider.toml.ja`).
Example systemd user service: [../contrib/systemd/](../contrib/systemd/).

## For developers

| Document | Contents |
|---|---|
| [development.en.md](development.en.md) | Modules, build, tests, checking documents against the code, documentation rules |
| [mailcore-design.en.md](mailcore-design.en.md) | Design record of mailcore (identifiers, layers, events) |
| [imapclient-core.en.md](imapclient-core.en.md) | IMAP client (backend/imapclient), Core (mailcore/core), account |
| [leaf.en.md](leaf.en.md) | The mail windows for ge (leaf/): structure and behavior |
| [pop3-smtp.en.md](pop3-smtp.en.md) | Receiving with POP3 and sending with SMTP |
| [../verify/](../verify/) | Compatibility checks with Dovecot (Japanese only) |
