#!/bin/sh
# go.work を作る（go.work はコミットしない）。gemail のビルド（cmd/gemail/build.sh）は ge の main
# パッケージのソースが要るので、ge のソースの場所を go.work に入れる。
#
#   scripts/gen-gowork.sh [場所]
#
# 場所（引数、無ければ環境変数 GE_DEV、それも無ければ ~/go/ge-dev、../ge の順に探す）は次のどちらか。
#   - ge のリポジトリ（https://github.com/ge-editor/ge の clone。main.go がある）：
#     ge だけを go.work に入れる。ge の他のモジュール（gecore など）は公開版を使う。
#   - ge の各モジュールを並べた開発用のディレクトリ（go.work がある。ge-dev）：
#     その go.work に並んでいるモジュールを全部入れる。
set -eu
cd "$(dirname "$0")/.."
loc=${1:-${GE_DEV:-}}
if [ -z "$loc" ]; then
	for d in "$HOME/go/ge-dev" ../ge; do
		if [ -f "$d/go.work" ] || [ -f "$d/main.go" ]; then
			loc=$d
			break
		fi
	done
fi
if [ -z "$loc" ] || { [ ! -f "$loc/go.work" ] && [ ! -f "$loc/main.go" ]; }; then
	echo "ge のソースが見つかりません${loc:+: $loc}" >&2
	echo "  git clone https://github.com/ge-editor/ge.git ../ge && scripts/gen-gowork.sh ../ge" >&2
	exit 1
fi
loc=$(cd "$loc" && pwd)
rm -f go.work go.work.sum
go work init . ./leaf ./verify/gomaildir
if [ -f "$loc/go.work" ]; then
	# ge-dev の go.work に並んでいるモジュールをそのまま使う（ge 本体の構成に合わせる）
	sed -n 's/^[[:space:]]*\(\.\/[^[:space:]]*\)[[:space:]]*$/\1/p' "$loc/go.work" | while read -r m; do
		go work use "$loc/${m#./}"
	done
else
	go work use "$loc"
fi
echo "go.work を作りました"
cat go.work
