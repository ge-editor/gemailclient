module github.com/ge-editor/gemailclient/leaf

go 1.26.4

require (
	github.com/atotto/clipboard v0.1.4
	github.com/gdamore/tcell/v3 v3.6.0
	github.com/ge-editor/editorleaf v0.9.4
	github.com/ge-editor/gecore v0.9.4
	github.com/ge-editor/gelog v0.9.0
	github.com/ge-editor/gemailclient v0.0.0-00010101000000-000000000000
	github.com/ge-editor/keychord v0.9.2
	github.com/ge-editor/locale v0.9.1
	github.com/ge-editor/theme v0.9.3
	github.com/ge-editor/utils v0.9.0
)

require (
	github.com/BurntSushi/toml v1.6.0 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/emersion/go-imap/v2 v2.0.0-beta.10 // indirect
	github.com/emersion/go-message v0.18.2 // indirect
	github.com/emersion/go-sasl v0.0.0-20241020182733-b788ff22d5a6 // indirect
	github.com/emersion/go-smtp v0.26.0 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/image v0.43.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/term v0.49.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
	modernc.org/sqlite v1.64.0 // indirect
)

// ルートモジュールは同じリポジトリのものを使う
replace github.com/ge-editor/gemailclient => ../

replace github.com/emersion/go-imap/v2 => github.com/ge-editor/go-imap/v2 v2.0.0-beta.10.0.20261222023118-c041caf63c60
