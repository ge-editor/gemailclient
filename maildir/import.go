package maildir

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Importer は 1 つのメールボックスに多数の既存のメールを取り込む。Deliver との違いは、日付を
// 元のメールに合わせること、未読のメールも new/ ではなく cur/ に置くこと（新着として扱わせない）、
// dovecot-uidlist を最後に 1 回だけ書くこと。まだ誰も開いていないメールボックスに使う。
type Importer struct {
	m    Mailbox
	lock *UIDListLock
	list *UIDList
	kw   Keywords
	kwCh bool
}

// NewImporter は取り込みを始める。終わったら Commit か Release を呼ぶ。
func (m Mailbox) NewImporter() (*Importer, error) {
	if m.store != nil {
		if _, err := m.store.ensureUIDList(m); err != nil {
			return nil, err
		}
	}
	kw, err := ReadKeywords(m.Dir)
	if err != nil {
		return nil, err
	}
	lk, err := LockUIDList(m.Dir)
	if err != nil {
		return nil, err
	}
	l, err := lk.Load()
	if err != nil {
		lk.Release()
		return nil, err
	}
	return &Importer{m: m, lock: lk, list: l, kw: kw}, nil
}

// Add は r を date の日付で cur/ に置く。flags は Maildir のフラグの文字（"FS" など）。
// UID は呼んだ順に割り当てる。
func (im *Importer) Add(r io.Reader, date time.Time, flags string, keywords []string) error {
	letters := flags
	for _, k := range keywords {
		c, added, err := im.kw.Add(k)
		if err != nil {
			return err
		}
		im.kwCh = im.kwCh || added
		letters += string(c)
	}
	t, err := im.m.WriteTmp(r, "")
	if err != nil {
		return err
	}
	n := Filename{Base: NewBase(date, t.Size, t.VSize)}.WithInfo(letters)
	if err := os.Chtimes(t.Path, date, date); err != nil {
		return err
	}
	dst := filepath.Join(im.m.Dir, "cur", n.String())
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("maildir: %s already exists", dst)
	}
	if err := os.Rename(t.Path, dst); err != nil {
		return err
	}
	uid := im.list.NextUID()
	im.list.Records = append(im.list.Records, UIDRecord{UID: uid, Base: n.Base})
	im.list.HeaderNext = uid + 1
	return nil
}

// Commit は dovecot-keywords と dovecot-uidlist を書いて終わる。
func (im *Importer) Commit() error {
	defer im.lock.Release()
	if err := syncDir(filepath.Join(im.m.Dir, "cur")); err != nil {
		return err
	}
	if im.kwCh {
		if err := WriteKeywords(im.m.Dir, im.kw); err != nil {
			return err
		}
	}
	return im.lock.Commit(im.list)
}

// Release は uidlist を書かずに終わる。Commit の後に呼んでもよい（defer 用）。
func (im *Importer) Release() { im.lock.Release() }
