#!/bin/sh
# ge にメール Leaf を加えた実行ファイル gemail を作る。ge-dev のファイルは変えない。
#
#   cmd/gemail/build.sh [出力先]            （既定 bin/gemail）
#   GE_TAGS="cts hunspell" cmd/gemail/build.sh   ge の Makefile と同じビルドタグを足す
#
# go build -overlay で、ge の main パッケージのディレクトリに zz_gemail.go が
# あるものとしてビルドする（ディスク上の ge-dev には何も書かない）。
# ge のモジュールは go.work（scripts/gen-gowork.sh が作る）から探す。
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
ge=${GE_DIR:-$(go list -m -f '{{.Dir}}' github.com/ge-editor/ge)}
if [ ! -f "$ge/main.go" ]; then
	echo "build.sh: ge の main パッケージが見つかりません（$ge）。scripts/gen-gowork.sh で go.work に ge のソースを入れてください" >&2
	exit 1
fi
out=${1:-$root/bin/gemail}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf '{"Replace":{"%s/zz_gemail.go":"%s/cmd/gemail/zz_gemail.go.in"}}\n' "$ge" "$root" >"$tmp/overlay.json"
go build -tags "${GE_TAGS:-}" -overlay "$tmp/overlay.json" -o "$out" github.com/ge-editor/ge
echo "built $out"
