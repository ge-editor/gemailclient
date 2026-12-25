#!/bin/sh
# dovecot.conf.in と users.passwd.in から、このディレクトリ・現在のユーザー用の
# dovecot.conf と users.passwd を生成し、実行時のディレクトリを作る。
#   ./setup.sh
# 生成物（dovecot.conf、users.passwd、run/ state/ log/ Maildir/）はコミットしない。
set -eu
cd "$(dirname "$0")"
DIR=$(pwd -P)
USER_NAME=$(id -un)
GROUP_NAME=$(id -gn)
UID_NUM=$(id -u)
GID_NUM=$(id -g)
case "$DIR" in *'|'*) echo "パスに | を含められません: $DIR" >&2; exit 1 ;; esac
subst() {
	sed -e "s|@DIR@|$DIR|g" -e "s|@USER@|$USER_NAME|g" -e "s|@GROUP@|$GROUP_NAME|g" \
	    -e "s|@UID@|$UID_NUM|g" -e "s|@GID@|$GID_NUM|g" "$1" > "$2"
}
subst dovecot.conf.in dovecot.conf
subst users.passwd.in users.passwd
chmod 600 users.passwd
mkdir -p run state log Maildir
echo "生成しました: $DIR/dovecot.conf, $DIR/users.passwd"
/usr/sbin/dovecot -c "$DIR/dovecot.conf" -n > /dev/null && echo "設定の確認: OK"
