#!/bin/sh
# contrib/systemd/imapprovider.service を systemd のユーザーのサービスとして置く。ユーザーが自分で実行する。
#
#   scripts/install-imapprovider-service.sh [--config FILE] [--force] [--enable]
#
# - ExecStart は、このリポジトリの bin/imapprovider（先に go build -o bin/imapprovider ./cmd/imapprovider）と
#   設定ファイル（既定 ~/.config/gemail/imapprovider.toml）の絶対パスに書き換えて置く。
# - 置き場所は ${XDG_CONFIG_HOME:-~/.config}/systemd/user/imapprovider.service。あれば --force が無い限り上書きしない。
# - --enable を付けたときだけ systemctl --user daemon-reload と enable --now を実行する。
#   付けなければ、次に打つコマンドを表示するだけ。
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
config=${XDG_CONFIG_HOME:-$HOME/.config}/gemail/imapprovider.toml
force=0
enable=0
while [ $# -gt 0 ]; do
	case $1 in
	--config) config=$2; shift 2 ;;
	--config=*) config=${1#--config=}; shift ;;
	--force) force=1; shift ;;
	--enable) enable=1; shift ;;
	-h|--help) sed -n '2,10p' "$0"; exit 0 ;;
	*) echo "install-imapprovider-service.sh: 知らない引数: $1" >&2; exit 2 ;;
	esac
done
bin=$root/bin/imapprovider
case $config in /*) ;; *) config=$(pwd)/$config ;; esac
[ -x "$bin" ] || { echo "$bin がありません。先に: (cd $root && go build -o bin/imapprovider ./cmd/imapprovider)" >&2; exit 1; }
[ -f "$config" ] || { echo "設定ファイル $config がありません（docs/getting-started.ja.md の 3 章）" >&2; exit 1; }
case "$bin$config" in *" "*) echo "パスに空白があると使えません: $bin / $config" >&2; exit 1 ;; esac
dir=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user
unit=$dir/imapprovider.service
if [ -e "$unit" ] && [ $force -eq 0 ]; then
	echo "$unit はもうあります（置き換えるなら --force）" >&2
	exit 1
fi
mkdir -p "$dir"
tmp=$(mktemp "$dir/.imapprovider.service.XXXXXX")
sed -e "s|^ExecStart=.*|ExecStart=$bin -config $config|" \
	-e "s|^Documentation=.*|Documentation=file://$root/docs/getting-started.md|" \
	"$root/contrib/systemd/imapprovider.service" >"$tmp"
chmod 644 "$tmp"
mv "$tmp" "$unit"
echo "置きました: $unit"
if [ $enable -eq 1 ]; then
	systemctl --user daemon-reload
	systemctl --user enable --now imapprovider.service
	systemctl --user --no-pager status imapprovider.service || true
else
	cat <<MSG
次のコマンドで有効にして起動します:
  systemctl --user daemon-reload
  systemctl --user enable --now imapprovider.service
MSG
fi
