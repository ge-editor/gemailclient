package imapprovider

import (
	"os"
	"path/filepath"
	"time"

	"github.com/ge-editor/gemailclient/maildir"
)

// 変化が無ければ Maildir を読み直さない（Sync を飛ばす）ための印。
//
// Maildir への変化は、cur/・new/ のどちらかのディレクトリの中の名前の変化（配送・フラグの変更・
// 削除はどれも rename / unlink）か、dovecot-uidlist・dovecot-keywords の書き換え（Dovecot も
// maildir パッケージも一時ファイルからの rename）になる。どれもそのディレクトリやファイルの
// mtime・大きさ・i-node のどれかを変えるので、前の Sync のときと全部同じなら変化は無い。
//
// ただし mtime の粒度は粗いことがある（カーネルの粗い時計、1 秒や 2 秒単位のファイルシステム）。
// 印を取ったのと同じ刻みのうちに変化があると mtime が同じままになりうるので、印の mtime が印を
// 取った時刻より stampMargin 以上前のときだけ信用し、そうでなければ毎回読み直す（安全側）。

const stampMargin = 2 * time.Second

// fileStamp はファイルかディレクトリ 1 つの印。
type fileStamp struct {
	fi    os.FileInfo // 無ければ nil
	mtime time.Time
	size  int64
}

func stampOf(path string) fileStamp {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{fi: fi, mtime: fi.ModTime(), size: fi.Size()}
}

func (a fileStamp) same(b fileStamp) bool {
	if (a.fi == nil) != (b.fi == nil) {
		return false
	}
	if a.fi == nil {
		return true
	}
	return a.mtime.Equal(b.mtime) && a.size == b.size && os.SameFile(a.fi, b.fi)
}

// syncStamp はメールボックスの印（いつ取ったかと、4 つの印）。
type syncStamp struct {
	at                         time.Time
	cur, new, uidlist, keyword fileStamp
}

func takeStamp(dir string) syncStamp {
	return syncStamp{at: time.Now(),
		cur: stampOf(filepath.Join(dir, "cur")), new: stampOf(filepath.Join(dir, "new")),
		uidlist: stampOf(filepath.Join(dir, maildir.UIDListName)), keyword: stampOf(filepath.Join(dir, maildir.KeywordsName))}
}

// unchanged は、前の印 old から今の印 cur まで変化が無いと言えるなら true。
func (old *syncStamp) unchanged(cur syncStamp) bool {
	if old == nil {
		return false
	}
	for _, p := range [][2]fileStamp{{old.cur, cur.cur}, {old.new, cur.new}, {old.uidlist, cur.uidlist}, {old.keyword, cur.keyword}} {
		if !p[0].same(p[1]) {
			return false
		}
		if p[0].fi != nil && !p[0].mtime.Before(old.at.Add(-stampMargin)) {
			return false // 印を取った刻みと近い：同じ mtime のまま変わったかもしれない
		}
	}
	return true
}
