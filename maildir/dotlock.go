package maildir

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// ドットロック: Dovecot と同じく "<対象>.lock" を O_EXCL で作り、その中に新しい内容を書いて
// rename で対象を置き換える。ロックファイルが一時ファイルを兼ねる。

var (
	// LockTimeout はロックが取れるまで待つ時間。
	LockTimeout = 10 * time.Second
	// LockStale はこれより古いロックファイルを放置されたものとみなして消す時間
	// （Dovecot の dovecot-uidlist のロックの既定 2 分に合わせる）。
	LockStale = 2 * time.Minute
)

// ErrLocked はロックが LockTimeout 内に取れなかった。
var ErrLocked = errors.New("maildir: locked by another process")

// dotlock は取得したドットロック。
type dotlock struct {
	target string
	file   *os.File
}

func lockPath(target string) string { return target + ".lock" }

// acquireLock は target のドットロックを取る。
func acquireLock(target string) (*dotlock, error) {
	deadline := time.Now().Add(LockTimeout)
	wait := 5 * time.Millisecond
	for {
		f, err := os.OpenFile(lockPath(target), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			return &dotlock{target: target, file: f}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if fi, err := os.Stat(lockPath(target)); err == nil && time.Since(fi.ModTime()) > LockStale {
			// 放置されたロック。消して取り直す（消せなくても次の試行で判断する）
			os.Remove(lockPath(target))
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, lockPath(target))
		}
		time.Sleep(wait)
		if wait < 100*time.Millisecond {
			wait *= 2
		}
	}
}

// commit は data をロックファイルに書き、target を置き換えてロックを手放す。
func (l *dotlock) commit(data []byte) error {
	if l.file == nil {
		return errors.New("maildir: lock already released")
	}
	f := l.file
	l.file = nil
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(lockPath(l.target))
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(lockPath(l.target))
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(lockPath(l.target))
		return err
	}
	return os.Rename(lockPath(l.target), l.target)
}

// release は書き込まずにロックを手放す。commit 後に呼んでも何もしない。
func (l *dotlock) release() {
	if l.file == nil {
		return
	}
	l.file.Close()
	l.file = nil
	os.Remove(lockPath(l.target))
}
