# Documentation index

日本語: [README.ja.md](README.ja.md)

Every document exists in English (`<name>.md`) and Japanese (`<name>.ja.md`).

## For users (read in this order)

| Document | Contents |
|---|---|
| [getting-started.md](getting-started.md) | Build, configure and start; the screen and main keys; troubleshooting |
| [configuration.md](configuration.md) | Every key of the configuration files (accounts.toml, imapprovider.toml), environment variables, file locations |
| [rules.md](rules.md) | Automatic sorting rules (rules.toml): format and where they are applied |
| [spam.md](spam.md) | Local spam filter (spam.toml): how to use it and how it works |
| [keys.md](keys.md) | Every key and ESC x command |
| [imapprovider.md](imapprovider.md) | The IMAP Provider (used to receive with POP3): how it works, supported commands, cache |
| [../SECURITY.md](../SECURITY.md) | Handling of secrets and reporting vulnerabilities |

Configuration templates: [../contrib/config/](../contrib/config/) (`accounts.toml.en`, `accounts.toml.ja`, `imapprovider.toml.en`, `imapprovider.toml.ja`).
Example systemd user service: [../contrib/systemd/](../contrib/systemd/).

## For developers

| Document | Contents |
|---|---|
| [development.md](development.md) | Modules, build, tests, checking documents against the code, documentation rules |
| [mailcore-design.md](mailcore-design.md) | Design record of mailcore (identifiers, layers, events) |
| [imapclient-core.md](imapclient-core.md) | IMAP client (backend/imapclient), Core (mailcore/core), account |
| [leaf.md](leaf.md) | The mail windows for ge (leaf/): structure and behavior |
| [pop3-smtp.md](pop3-smtp.md) | Receiving with POP3 and sending with SMTP |
| [thunderbird.md](thunderbird.md) | Converting Thunderbird mail to Maildir (tb2maildir) |
| [../verify/](../verify/) | Compatibility checks with Dovecot (Japanese only) |
