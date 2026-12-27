#!/bin/sh
# メールの窓のキーが、ge が窓より先に受け取るキーと重ならないことを確かめる。
# ge を新しくしたら実行する。build.sh と同じく go.work の ge を使い、ge のファイルは変えない。
#
#   cmd/gemail/check-keys.sh
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
ge=${GE_DIR:-$(go list -m -f '{{.Dir}}' github.com/ge-editor/ge)}
if [ ! -f "$ge/main.go" ]; then
	echo "check-keys.sh: ge の main パッケージが見つかりません（$ge）。scripts/gen-gowork.sh で go.work に ge のソースを入れてください" >&2
	exit 1
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '{"Replace":{"%s/zz_gemail.go":"%s/cmd/gemail/zz_gemail.go.in","%s/zz_gemail_test.go":"%s/cmd/gemail/zz_gemail_test.go.in"}}\n' \
	"$ge" "$root" "$ge" "$root" >"$tmp/overlay.json"
# 利用者の設定・状態を読み書きしない
export GEMAIL_CONFIG="$tmp/accounts.toml" GEMAIL_STATE_DIR="$tmp/state" XDG_STATE_HOME="$tmp/state" XDG_CONFIG_HOME="$tmp/config"
go test -count=1 -tags "${GE_TAGS:-}" -overlay "$tmp/overlay.json" -run '^TestMailKeysReachLeaf$' github.com/ge-editor/ge
