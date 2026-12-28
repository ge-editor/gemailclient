package maildir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	gomaildir "github.com/emersion/go-maildir"

	"github.com/ge-editor/gemailclient/internal/mutf7"
)

// Separator はメールボックス名の階層の区切り（Dovecot の Maildir++ と同じ）。
const Separator = '.'

// Inbox は INBOX の名前。
const Inbox = "INBOX"

const (
	// trashedPrefix は削除中のディレクトリ名（Dovecot と同じ。一覧には出さない）。
	trashedPrefix     = ".DOVECOT-TRASHED"
	maildirFolderName = "maildirfolder"
	uidValidityName   = "dovecot-uidvalidity"
)

var (
	// ErrNotFound はメールボックスやメールが無い。
	ErrNotFound = errors.New("maildir: not found")
	// ErrExists は作成・改名先のメールボックスが既にある。
	ErrExists = errors.New("maildir: already exists")
	// ErrInvalidName はメールボックス名に使えない。
	ErrInvalidName = errors.New("maildir: invalid mailbox name")
)

// Store は Maildir++ の 1 アカウント分（ルートが INBOX）。
type Store struct {
	Root string
}

// Open は root の Maildir を開く。無ければ作る（tmp/new/cur は go-maildir の Init）。
func Open(root string) (*Store, error) {
	if err := gomaildir.Dir(root).Init(); err != nil {
		return nil, err
	}
	return &Store{Root: root}, nil
}

// IsInbox は name が INBOX か（大文字小文字を区別しない）。
func IsInbox(name string) bool { return strings.EqualFold(name, Inbox) }

// checkName はメールボックス名（UTF-8、区切り Separator）を確かめる。
func checkName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty", ErrInvalidName)
	}
	for _, seg := range strings.Split(name, string(Separator)) {
		if seg == "" {
			return fmt.Errorf("%w: %q has an empty level", ErrInvalidName, name)
		}
		if strings.ContainsAny(seg, "/\x00\t\r\n") || seg == ".." {
			return fmt.Errorf("%w: %q", ErrInvalidName, name)
		}
	}
	return nil
}

// DirName は UTF-8 のメールボックス名をディレクトリ名（".A.B"、各階層は修正 UTF-7）にする。
// INBOX は "" を返す（ルート）。
func DirName(name string) (string, error) {
	if IsInbox(name) {
		return "", nil
	}
	if err := checkName(name); err != nil {
		return "", err
	}
	segs := strings.Split(name, string(Separator))
	for i, s := range segs {
		segs[i] = mutf7.Encode(s)
	}
	return string(Separator) + strings.Join(segs, string(Separator)), nil
}

// NameOfDir はディレクトリ名（".A.B"）を UTF-8 のメールボックス名にする。
func NameOfDir(dir string) (string, error) {
	if len(dir) < 2 || dir[0] != Separator {
		return "", fmt.Errorf("%w: directory %q", ErrInvalidName, dir)
	}
	segs := strings.Split(dir[1:], string(Separator))
	for i, s := range segs {
		d, err := mutf7.Decode(s)
		if err != nil {
			return "", fmt.Errorf("%w: directory %q: %v", ErrInvalidName, dir, err)
		}
		segs[i] = d
	}
	return strings.Join(segs, string(Separator)), nil
}

// Mailbox は 1 つのメールボックス。
type Mailbox struct {
	Name string // UTF-8 のフルネーム（区切り Separator）。INBOX は "INBOX"
	Dir  string // ディレクトリのパス

	store *Store // UIDVALIDITY の採番に使う（Store のメソッドが設定する）
}

// Mailbox は name のメールボックスを返す。ディレクトリが無ければ ErrNotFound。
func (s *Store) Mailbox(name string) (Mailbox, error) {
	d, err := DirName(name)
	if err != nil {
		return Mailbox{}, err
	}
	m := Mailbox{Name: name, Dir: filepath.Join(s.Root, d), store: s}
	if IsInbox(name) {
		m.Name = Inbox
	}
	if fi, err := os.Stat(filepath.Join(m.Dir, "cur")); err != nil || !fi.IsDir() {
		return Mailbox{}, fmt.Errorf("%w: mailbox %q", ErrNotFound, name)
	}
	return m, nil
}

// Mailboxes は INBOX と全サブフォルダを名前順（INBOX が先頭）で返す。
// ディレクトリ名が修正 UTF-7 として読めないものと、cur/ の無いものは除く。
func (s *Store) Mailboxes() ([]Mailbox, error) {
	ents, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, err
	}
	out := []Mailbox{{Name: Inbox, Dir: s.Root, store: s}}
	var subs []Mailbox
	for _, e := range ents {
		n := e.Name()
		if !e.IsDir() || len(n) < 2 || n[0] != Separator || n == ".." || strings.HasPrefix(n, trashedPrefix) {
			continue
		}
		name, err := NameOfDir(n)
		if err != nil {
			continue
		}
		dir := filepath.Join(s.Root, n)
		if fi, err := os.Stat(filepath.Join(dir, "cur")); err != nil || !fi.IsDir() {
			continue
		}
		subs = append(subs, Mailbox{Name: name, Dir: dir, store: s})
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].Name < subs[j].Name })
	return append(out, subs...), nil
}

// HasChildren は name の下にメールボックスがあるか。
func (s *Store) HasChildren(name string) (bool, error) {
	all, err := s.Mailboxes()
	if err != nil {
		return false, err
	}
	prefix := name + string(Separator)
	for _, m := range all {
		if strings.HasPrefix(m.Name, prefix) {
			return true, nil
		}
	}
	return false, nil
}

// Create はメールボックスを作る: ディレクトリ（tmp/new/cur）、maildirfolder、
// 新しい UIDVALIDITY と GUID を持つ dovecot-uidlist。
func (s *Store) Create(name string) (Mailbox, error) {
	if IsInbox(name) {
		return Mailbox{}, fmt.Errorf("%w: INBOX", ErrExists)
	}
	d, err := DirName(name)
	if err != nil {
		return Mailbox{}, err
	}
	dir := filepath.Join(s.Root, d)
	if err := os.Mkdir(dir, 0700); errors.Is(err, os.ErrExist) {
		return Mailbox{}, fmt.Errorf("%w: mailbox %q", ErrExists, name)
	} else if err != nil {
		return Mailbox{}, err
	}
	if err := gomaildir.Dir(dir).Init(); err != nil {
		return Mailbox{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, maildirFolderName), nil, 0600); err != nil {
		return Mailbox{}, err
	}
	m := Mailbox{Name: name, Dir: dir, store: s}
	if _, err := s.ensureUIDList(m); err != nil {
		return Mailbox{}, err
	}
	return m, nil
}

// Rename は改名する。子のメールボックス（".old.*"）も一緒に改名する。
// dovecot-uidlist はディレクトリと一緒に動くので、UIDVALIDITY と GUID（MAILBOXID）は変わらない。
// 新しい名前の階層が違えば、別の親の下（または最上位）への移動になる。
// 途中で失敗したら、変えた分を元の名前に戻す（木が 2 か所に分かれたままにしない）。
// 購読一覧は変えない（IMAP の RENAME と同じ）。INBOX の改名はできない。
func (s *Store) Rename(oldName, newName string) error {
	if IsInbox(oldName) {
		return fmt.Errorf("%w: renaming INBOX is not supported", ErrInvalidName)
	}
	if IsInbox(newName) {
		return fmt.Errorf("%w: INBOX", ErrExists)
	}
	from, err := s.Mailbox(oldName)
	if err != nil {
		return err
	}
	if strings.HasPrefix(newName+string(Separator), oldName+string(Separator)) {
		return fmt.Errorf("%w: cannot move %q under itself", ErrInvalidName, oldName)
	}
	all, err := s.Mailboxes()
	if err != nil {
		return err
	}
	type mv struct{ from, to string }
	var moves []mv
	for _, m := range all {
		var to string
		switch {
		case m.Name == from.Name:
			to = newName
		case strings.HasPrefix(m.Name, oldName+string(Separator)):
			to = newName + m.Name[len(oldName):]
		default:
			continue
		}
		d, err := DirName(to)
		if err != nil {
			return err
		}
		dst := filepath.Join(s.Root, d)
		if _, err := os.Stat(dst); err == nil {
			return fmt.Errorf("%w: mailbox %q", ErrExists, to)
		} else if errors.Is(err, syscall.ENAMETOOLONG) {
			return fmt.Errorf("%w: %q is too long", ErrInvalidName, to)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		moves = append(moves, mv{m.Dir, dst})
	}
	for i, x := range moves {
		if err := os.Rename(x.from, x.to); err != nil {
			for _, y := range moves[:i] {
				if berr := os.Rename(y.to, y.from); berr != nil {
					err = errors.Join(err, berr)
				}
			}
			return err
		}
	}
	return nil
}

// Delete はメールボックスを消す（中のメールも消える）。子のメールボックスは残る。INBOX は消せない。
func (s *Store) Delete(name string) error {
	if IsInbox(name) {
		return fmt.Errorf("%w: cannot delete INBOX", ErrInvalidName)
	}
	m, err := s.Mailbox(name)
	if err != nil {
		return err
	}
	// 先に別名へ rename してから消す（途中で失敗しても、中途半端なメールボックスが見えない）
	tmp := filepath.Join(s.Root, fmt.Sprintf("%s%d.%d", trashedPrefix, time.Now().UnixNano(), os.Getpid()))
	if err := os.Rename(m.Dir, tmp); err != nil {
		return err
	}
	return os.RemoveAll(tmp)
}

// GUID はメールボックス GUID（dovecot-uidlist の G）を返す。IMAP の MAILBOXID に使う。
// uidlist が無い・G が無いときは作って書く。
func (s *Store) GUID(name string) (string, error) {
	m, err := s.Mailbox(name)
	if err != nil {
		return "", err
	}
	l, err := s.ensureUIDList(m)
	if err != nil {
		return "", err
	}
	return l.GUID, nil
}

// UIDValidity はメールボックスの UIDVALIDITY を返す（無ければ作る）。
func (s *Store) UIDValidity(name string) (uint32, error) {
	m, err := s.Mailbox(name)
	if err != nil {
		return 0, err
	}
	l, err := s.ensureUIDList(m)
	if err != nil {
		return 0, err
	}
	return l.UIDValidity, nil
}

// ensureUIDList は m の uidlist を読む。無い・GUID や UIDVALIDITY が無いときは補って書く。
func (s *Store) ensureUIDList(m Mailbox) (*UIDList, error) {
	if l, err := ReadUIDList(m.Dir); err == nil && l.GUID != "" && l.UIDValidity != 0 {
		return l, nil
	}
	lk, err := LockUIDList(m.Dir)
	if err != nil {
		return nil, err
	}
	defer lk.Release()
	l, err := lk.Load()
	switch {
	case errors.Is(err, os.ErrNotExist):
		uv, err := s.NextUIDValidity()
		if err != nil {
			return nil, err
		}
		if l, err = NewUIDList(uv); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if l.GUID != "" && l.UIDValidity != 0 {
			return l, nil // ロックを待つ間に他が作った
		}
		if l.GUID == "" {
			if l.GUID, err = NewGUID(); err != nil {
				return nil, err
			}
		}
		if l.UIDValidity == 0 {
			if l.UIDValidity, err = s.NextUIDValidity(); err != nil {
				return nil, err
			}
		}
	}
	if err := lk.Commit(l); err != nil {
		return nil, err
	}
	return l, nil
}

// NextUIDValidity は新しいメールボックス用の UIDVALIDITY を返す。Dovecot と同じく
// ルートの "dovecot-uidvalidity"（16 進）と "dovecot-uidvalidity.<16進>" で採番する:
// 次の値は max(前の値+1, 現在の UNIX 時刻)。"dovecot-uidvalidity.<前>" を
// "dovecot-uidvalidity.<次>" に rename することで、他のプロセスとの競合を防ぐ。
func (s *Store) NextUIDValidity() (uint32, error) {
	for try := 0; try < 10; try++ {
		cur, curName, err := s.currentUIDValidity()
		if err != nil {
			return 0, err
		}
		next := cur + 1
		if now := uint32(time.Now().Unix()); now > next {
			next = now
		}
		nextName := filepath.Join(s.Root, fmt.Sprintf("%s.%08x", uidValidityName, next))
		if curName == "" {
			f, err := os.OpenFile(nextName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if errors.Is(err, os.ErrExist) {
				continue
			} else if err != nil {
				return 0, err
			}
			f.Close()
		} else if err := os.Rename(curName, nextName); errors.Is(err, os.ErrNotExist) {
			continue // 他のプロセスが先に進めた
		} else if err != nil {
			return 0, err
		}
		// 内容のファイルは参考情報（Dovecot も書く）。失敗しても採番は済んでいる
		tmp := filepath.Join(s.Root, uidValidityName+".tmp")
		if os.WriteFile(tmp, []byte(fmt.Sprintf("%08x", next)), 0600) == nil {
			os.Rename(tmp, filepath.Join(s.Root, uidValidityName))
		}
		return next, nil
	}
	return 0, errors.New("maildir: could not allocate UIDVALIDITY")
}

// currentUIDValidity は "dovecot-uidvalidity.<16進>" の最大値とそのパスを返す。
// 無ければ "dovecot-uidvalidity" の内容（無ければ 0）とパス "" を返す。
func (s *Store) currentUIDValidity() (uint32, string, error) {
	ents, err := os.ReadDir(s.Root)
	if err != nil {
		return 0, "", err
	}
	var best uint32
	var bestName string
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, uidValidityName+".") {
			continue
		}
		v, err := strconv.ParseUint(n[len(uidValidityName)+1:], 16, 32)
		if err != nil {
			continue
		}
		if bestName == "" || uint32(v) > best {
			best, bestName = uint32(v), filepath.Join(s.Root, n)
		}
	}
	if bestName != "" {
		return best, bestName, nil
	}
	if b, err := os.ReadFile(filepath.Join(s.Root, uidValidityName)); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 32); err == nil {
			return uint32(v), "", nil
		}
	}
	return 0, "", nil
}
