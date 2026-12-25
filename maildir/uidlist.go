package maildir

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// UIDListName は UID 対応表のファイル名。
const UIDListName = "dovecot-uidlist"

// UIDList は dovecot-uidlist（バージョン 3）の内容。
//
//	3 V1797505828 N9 G9071af3724c3236bc453000064f7c8a2
//	1 :1797505828.M934211P21444.host1,S=255,W=265
//	1 G1797505954.2215…host1 :1797505977.M914507P22326.host1,W=219
//
// 1 行目のヘッダ: V = UIDVALIDITY、N = 次の UID、G = メールボックス GUID。それ以外のフィールドは
// Extra にそのまま残す。2 行目以降: "UID [拡張フィールド…] :Base"。
type UIDList struct {
	UIDValidity uint32
	// HeaderNext はヘッダの N。Dovecot は行を追記するだけでヘッダを書き直さないことがあり、
	// 古いことがある。次の UID は NextUID() を使う。
	HeaderNext uint32
	GUID       string
	Extra      []string
	Records    []UIDRecord // UID の昇順
}

// UIDRecord は uidlist の 1 行。
type UIDRecord struct {
	UID  uint32
	Ext  []string // ":" より前の拡張フィールド（"G…"、"W…" など）。そのまま保持する
	Base string
}

// ParseUIDList は dovecot-uidlist を読む。バージョン 3 以外はエラー。
func ParseUIDList(r io.Reader) (*UIDList, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("dovecot-uidlist: empty file")
	}
	head := strings.Fields(sc.Text())
	if len(head) == 0 || head[0] != "3" {
		return nil, fmt.Errorf("dovecot-uidlist: unsupported header %q", sc.Text())
	}
	l := &UIDList{}
	for _, h := range head[1:] {
		var err error
		switch h[0] {
		case 'V':
			l.UIDValidity, err = parseUint32(h[1:])
		case 'N':
			l.HeaderNext, err = parseUint32(h[1:])
		case 'G':
			l.GUID = h[1:]
		default:
			l.Extra = append(l.Extra, h)
		}
		if err != nil {
			return nil, fmt.Errorf("dovecot-uidlist: bad header field %q", h)
		}
	}
	var last uint32
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		pre, base, ok := strings.Cut(line, ":")
		fs := strings.Fields(pre)
		if !ok || base == "" || len(fs) == 0 {
			return nil, fmt.Errorf("dovecot-uidlist: bad line %q", line)
		}
		uid, err := parseUint32(fs[0])
		if err != nil || uid == 0 {
			return nil, fmt.Errorf("dovecot-uidlist: bad uid in %q", line)
		}
		if uid <= last {
			return nil, fmt.Errorf("dovecot-uidlist: uid %d not ascending", uid)
		}
		last = uid
		l.Records = append(l.Records, UIDRecord{UID: uid, Ext: fs[1:], Base: base})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return l, nil
}

func parseUint32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err
}

// ReadUIDList は dir の dovecot-uidlist を読む。無ければ os.ErrNotExist を包んだエラー。
func ReadUIDList(dir string) (*UIDList, error) {
	f, err := os.Open(filepath.Join(dir, UIDListName))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseUIDList(f)
}

// NewUIDList は新しいメールボックス用の uidlist を作る（GUID は乱数）。
func NewUIDList(uidValidity uint32) (*UIDList, error) {
	g, err := NewGUID()
	if err != nil {
		return nil, err
	}
	return &UIDList{UIDValidity: uidValidity, HeaderNext: 1, GUID: g}, nil
}

// NewGUID はメールボックス GUID（16 バイトの 16 進 32 文字、Dovecot と同じ長さ）を作る。
func NewGUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// MaxUID は行の中で最大の UID（行が無ければ 0）。
func (l *UIDList) MaxUID() uint32 {
	if len(l.Records) == 0 {
		return 0
	}
	return l.Records[len(l.Records)-1].UID
}

// NextUID は次に割り当てる UID。ヘッダの N と「最大 UID + 1」の大きい方
// （N は古いことがある: verify/gomaildir で N9 なのに UID 10 の行があった）。
func (l *UIDList) NextUID() uint32 {
	n := l.HeaderNext
	if m := l.MaxUID() + 1; m > n {
		n = m
	}
	if n == 0 {
		n = 1
	}
	return n
}

// Lookup は Base の UID を返す。
func (l *UIDList) Lookup(base string) (uint32, bool) {
	for _, r := range l.Records {
		if r.Base == base {
			return r.UID, true
		}
	}
	return 0, false
}

// Base は UID の Base を返す。
func (l *UIDList) Base(uid uint32) (string, bool) {
	i := sort.Search(len(l.Records), func(i int) bool { return l.Records[i].UID >= uid })
	if i < len(l.Records) && l.Records[i].UID == uid {
		return l.Records[i].Base, true
	}
	return "", false
}

// Assign は Base に UID を割り当てる。既にあればその UID を返す。新しい UID は NextUID()。
func (l *UIDList) Assign(base string) uint32 {
	if uid, ok := l.Lookup(base); ok {
		return uid
	}
	uid := l.NextUID()
	l.Records = append(l.Records, UIDRecord{UID: uid, Base: base})
	l.HeaderNext = uid + 1
	return uid
}

// Remove は Base の行を消す。次の UID は戻さない（UID は再利用しない）。
func (l *UIDList) Remove(base string) bool {
	for i, r := range l.Records {
		if r.Base == base {
			l.keepNext()
			l.Records = append(l.Records[:i], l.Records[i+1:]...)
			return true
		}
	}
	return false
}

// Prune は exists が false を返す行（ファイルが無い = 削除済み）を消し、消した UID を返す。
func (l *UIDList) Prune(exists func(base string) bool) []uint32 {
	var removed []uint32
	kept := l.Records[:0]
	l.keepNext()
	for _, r := range l.Records {
		if exists(r.Base) {
			kept = append(kept, r)
		} else {
			removed = append(removed, r.UID)
		}
	}
	l.Records = kept
	return removed
}

// keepNext は行を消す前に、ヘッダの N を「次の UID」まで進めておく（最大 UID の行を消しても
// その UID を再利用しないため）。
func (l *UIDList) keepNext() { l.HeaderNext = l.NextUID() }

// Bytes は dovecot-uidlist の内容を返す。ヘッダの N は NextUID() で書く。
func (l *UIDList) Bytes() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "3 V%d N%d", l.UIDValidity, l.NextUID())
	if l.GUID != "" {
		fmt.Fprintf(&b, " G%s", l.GUID)
	}
	for _, x := range l.Extra {
		b.WriteByte(' ')
		b.WriteString(x)
	}
	b.WriteByte('\n')
	for _, r := range l.Records {
		b.WriteString(strconv.FormatUint(uint64(r.UID), 10))
		for _, x := range r.Ext {
			b.WriteByte(' ')
			b.WriteString(x)
		}
		b.WriteString(" :")
		b.WriteString(r.Base)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// UIDListLock は dovecot-uidlist のドットロック。Load で読み、変更して Commit で書く。
type UIDListLock struct {
	dir  string
	lock *dotlock
}

// LockUIDList は dir の dovecot-uidlist をロックする。終わったら Commit か Release を呼ぶ。
func LockUIDList(dir string) (*UIDListLock, error) {
	l, err := acquireLock(filepath.Join(dir, UIDListName))
	if err != nil {
		return nil, err
	}
	return &UIDListLock{dir: dir, lock: l}, nil
}

// Load はロック中に dovecot-uidlist を読む（無ければ os.ErrNotExist を包んだエラー）。
func (u *UIDListLock) Load() (*UIDList, error) { return ReadUIDList(u.dir) }

// Commit は l を書いてロックを手放す。
func (u *UIDListLock) Commit(l *UIDList) error {
	sort.Slice(l.Records, func(i, j int) bool { return l.Records[i].UID < l.Records[j].UID })
	return u.lock.commit(l.Bytes())
}

// Release は書かずにロックを手放す。Commit 後に呼んでもよい（defer 用）。
func (u *UIDListLock) Release() { u.lock.release() }
