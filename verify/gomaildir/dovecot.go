package main

// 検証用の最小限の Dovecot 互換メタデータ処理。
// go-maildir が扱わない dovecot-uidlist / dovecot-keywords だけを読み書きする。
// 本実装ではない（ロックはドットロックの作成と rename のみ、古いロックの回収などはしない）。

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// UIDList は dovecot-uidlist（バージョン 3）の内容。
type UIDList struct {
	Version     int
	UIDValidity uint32
	NextUID     uint32
	GUID        string   // G フィールド（メールボックス GUID）
	ExtraHeader []string // V/N/G 以外のヘッダフィールド（そのまま保持）
	Entries     []UIDEntry
}

// UIDEntry は uidlist の 1 行。
type UIDEntry struct {
	UID uint32
	Ext []string // ':' より前の拡張フィールド（例: W1234）。そのまま保持
	Key string   // ':' の後ろ。Maildir のベース名（フラグ部 ":2,..." を除いたもの）
}

func uidlistPath(dir string) string { return filepath.Join(dir, "dovecot-uidlist") }

// ReadUIDList は dovecot-uidlist を読む。ファイルが無ければ nil, os.ErrNotExist。
func ReadUIDList(dir string) (*UIDList, error) {
	f, err := os.Open(uidlistPath(dir))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return nil, errors.New("dovecot-uidlist: empty")
	}
	l := &UIDList{}
	head := strings.Fields(sc.Text())
	if len(head) == 0 {
		return nil, errors.New("dovecot-uidlist: bad header")
	}
	if l.Version, err = strconv.Atoi(head[0]); err != nil || l.Version != 3 {
		return nil, fmt.Errorf("dovecot-uidlist: unsupported version %q", head[0])
	}
	for _, h := range head[1:] {
		switch h[0] {
		case 'V':
			v, _ := strconv.ParseUint(h[1:], 10, 32)
			l.UIDValidity = uint32(v)
		case 'N':
			v, _ := strconv.ParseUint(h[1:], 10, 32)
			l.NextUID = uint32(v)
		case 'G':
			l.GUID = h[1:]
		default:
			l.ExtraHeader = append(l.ExtraHeader, h)
		}
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		pre, key, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("dovecot-uidlist: bad line %q", line)
		}
		fs := strings.Fields(pre)
		uid, err := strconv.ParseUint(fs[0], 10, 32)
		if err != nil {
			return nil, fmt.Errorf("dovecot-uidlist: bad uid in %q", line)
		}
		l.Entries = append(l.Entries, UIDEntry{UID: uint32(uid), Ext: fs[1:], Key: key})
	}
	return l, sc.Err()
}

// ByKey は Key から UID を引く。
func (l *UIDList) ByKey(key string) (uint32, bool) {
	for _, e := range l.Entries {
		if e.Key == key {
			return e.UID, true
		}
	}
	return 0, false
}

// Add は新しいキーに N の値を UID として割り当て、N を進める。
func (l *UIDList) Add(key string) uint32 {
	uid := l.NextUID
	if uid == 0 {
		uid = 1
	}
	// 念のため既存の最大 UID より大きくする（uidlist の N は古いことがあるため）
	for _, e := range l.Entries {
		if e.UID >= uid {
			uid = e.UID + 1
		}
	}
	l.Entries = append(l.Entries, UIDEntry{UID: uid, Key: key})
	l.NextUID = uid + 1
	return uid
}

// Remove はキーのエントリを消す（N は戻さない＝UID は再利用しない）。
func (l *UIDList) Remove(key string) bool {
	for i, e := range l.Entries {
		if e.Key == key {
			l.Entries = append(l.Entries[:i], l.Entries[i+1:]...)
			return true
		}
	}
	return false
}

// NewUIDList は新しいメールボックス用の uidlist を作る。
func NewUIDList() *UIDList {
	return &UIDList{Version: 3, UIDValidity: uint32(time.Now().Unix()), NextUID: 1}
}

// Write は dovecot-uidlist.lock を O_EXCL で作って書き込み、rename で置き換える。
// Dovecot と同じドットロック方式（ロックファイル自体が新しい内容になる）。
func (l *UIDList) Write(dir string) error {
	sort.Slice(l.Entries, func(i, j int) bool { return l.Entries[i].UID < l.Entries[j].UID })
	lock := uidlistPath(dir) + ".lock"
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("dovecot-uidlist is locked: %w", err)
	}
	w := bufio.NewWriter(f)
	fmt.Fprintf(w, "%d V%d N%d", l.Version, l.UIDValidity, l.NextUID)
	if l.GUID != "" {
		fmt.Fprintf(w, " G%s", l.GUID)
	}
	for _, h := range l.ExtraHeader {
		fmt.Fprintf(w, " %s", h)
	}
	fmt.Fprintln(w)
	for _, e := range l.Entries {
		fmt.Fprintf(w, "%d", e.UID)
		for _, x := range e.Ext {
			fmt.Fprintf(w, " %s", x)
		}
		fmt.Fprintf(w, " :%s\n", e.Key)
	}
	if err := w.Flush(); err != nil {
		f.Close()
		os.Remove(lock)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(lock)
		return err
	}
	return os.Rename(lock, uidlistPath(dir))
}

// Keywords は dovecot-keywords（番号 → 名前）。番号 0..25 がファイル名の a..z に対応する。
type Keywords []string

func keywordsPath(dir string) string { return filepath.Join(dir, "dovecot-keywords") }

// ReadKeywords は dovecot-keywords を読む。無ければ空。
func ReadKeywords(dir string) (Keywords, error) {
	b, err := os.ReadFile(keywordsPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var kw Keywords
	for _, line := range strings.Split(string(b), "\n") {
		n, name, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		i, err := strconv.Atoi(n)
		if err != nil || i < 0 || i > 25 {
			continue
		}
		for len(kw) <= i {
			kw = append(kw, "")
		}
		kw[i] = name
	}
	return kw, nil
}

// Letter はキーワード名のファイル名文字を返す。無ければ追加する（26 個まで）。
func (kw *Keywords) Letter(name string) (rune, bool, error) {
	for i, n := range *kw {
		if n == name {
			return rune('a' + i), false, nil
		}
	}
	if len(*kw) >= 26 {
		return 0, false, errors.New("dovecot-keywords: no free letter (max 26)")
	}
	*kw = append(*kw, name)
	return rune('a' + len(*kw) - 1), true, nil
}

// Name はファイル名文字からキーワード名を返す。
func (kw Keywords) Name(letter rune) (string, bool) {
	i := int(letter - 'a')
	if i < 0 || i >= len(kw) || kw[i] == "" {
		return "", false
	}
	return kw[i], true
}

// Write は dovecot-keywords を一時ファイル + rename で書く。
func (kw Keywords) Write(dir string) error {
	var sb strings.Builder
	for i, n := range kw {
		if n != "" {
			fmt.Fprintf(&sb, "%d %s\n", i, n)
		}
	}
	tmp := keywordsPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, keywordsPath(dir))
}
