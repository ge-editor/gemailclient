package maildir

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Message はメールボックス内のメールファイル 1 つ。
type Message struct {
	UID  uint32   // dovecot-uidlist の UID。まだ割り当てられていなければ 0
	Name Filename // ファイル名
	New  bool     // new/ にある（\Recent 相当、まだ誰も見ていない）
	Path string   // ファイルのパス
}

func (m Mailbox) subdir(isNew bool) string {
	if isNew {
		return filepath.Join(m.Dir, "new")
	}
	return filepath.Join(m.Dir, "cur")
}

// list は new/ か cur/ のファイルを名前順に返す（"." で始まるものは除く）。
func (m Mailbox) list(isNew bool) ([]Message, error) {
	dir := m.subdir(isNew)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, e := range ents {
		n := e.Name()
		if n == "" || n[0] == '.' || e.IsDir() {
			continue
		}
		out = append(out, Message{Name: ParseFilename(n), New: isNew, Path: filepath.Join(dir, n)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name.Base < out[j].Name.Base })
	return out, nil
}

// NewMessages は new/ のメールを、cur/ へ移さずに返す（go-maildir の Unseen は全件を移してしまう）。
// UID は入らない（Messages / Sync を使う）。
func (m Mailbox) NewMessages() ([]Message, error) { return m.list(true) }

// Find は Base のメールを new/ と cur/ から探す。UID は入らない。
func (m Mailbox) Find(base string) (Message, error) {
	for _, isNew := range []bool{false, true} {
		msgs, err := m.list(isNew)
		if err != nil {
			return Message{}, err
		}
		for _, x := range msgs {
			if x.Name.Base == base {
				return x, nil
			}
		}
	}
	return Message{}, fmt.Errorf("%w: message %q in %q", ErrNotFound, base, m.Name)
}

// Sync は dovecot-uidlist をファイルに合わせる: ファイルの無い行を消し（削除済み）、
// UID の無いファイルに UID を割り当てる（Base の順 = おおむね到着順）。
// 全メールを UID 順で返す。uidlist が無ければ作る。
func (m Mailbox) Sync() ([]Message, error) {
	if _, err := m.store.ensureUIDList(m); err != nil {
		return nil, err
	}
	lk, err := LockUIDList(m.Dir)
	if err != nil {
		return nil, err
	}
	defer lk.Release()
	l, err := lk.Load()
	if err != nil {
		return nil, err
	}
	cur, err := m.list(false)
	if err != nil {
		return nil, err
	}
	nw, err := m.list(true)
	if err != nil {
		return nil, err
	}
	all := append(cur, nw...)
	byBase := make(map[string]int, len(all))
	for i, x := range all {
		byBase[x.Name.Base] = i
	}
	removed := l.Prune(func(base string) bool { _, ok := byBase[base]; return ok })
	changed := len(removed) > 0
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name.Base < all[j].Name.Base })
	for i := range all {
		uid, ok := l.Lookup(all[i].Name.Base)
		if !ok {
			uid = l.Assign(all[i].Name.Base)
			changed = true
		}
		all[i].UID = uid
	}
	if changed || l.HeaderNext != l.NextUID() {
		if err := lk.Commit(l); err != nil {
			return nil, err
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].UID < all[j].UID })
	return all, nil
}

// assign は Base に UID を割り当てて uidlist を書く。
func (m Mailbox) assign(base string) (uint32, error) {
	if _, err := m.store.ensureUIDList(m); err != nil {
		return 0, err
	}
	lk, err := LockUIDList(m.Dir)
	if err != nil {
		return 0, err
	}
	defer lk.Release()
	l, err := lk.Load()
	if err != nil {
		return 0, err
	}
	uid := l.Assign(base)
	return uid, lk.Commit(l)
}

// forget は Base の行を uidlist から消す（UID は再利用しない）。
func (m Mailbox) forget(base string) error {
	lk, err := LockUIDList(m.Dir)
	if err != nil {
		return err
	}
	defer lk.Release()
	l, err := lk.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !l.Remove(base) {
		return nil
	}
	return lk.Commit(l)
}

// Deliver はメールを配送する。tmp/ に書いてから rename し、Dovecot と同じ ",S=,W=" 付きの
// 名前にする。letters（フラグとキーワードの文字）が空なら new/ へ、あれば cur/ へ置く。
// UID を割り当てて返す。
func (m Mailbox) Deliver(r io.Reader, letters string) (Message, error) {
	t, err := m.WriteTmp(r, "")
	if err != nil {
		return Message{}, err
	}
	return m.CommitTmp(t, NewBase(time.Now(), t.Size, t.VSize), letters)
}

// TmpMessage は tmp/ に書いて fsync したメール（まだ配送していない）。
type TmpMessage struct {
	Path  string
	Size  int64 // S=
	VSize int64 // W=（CRLF での大きさ）
}

// WriteTmp は r を tmp/name に書いて fsync する。name が空なら一意な名前にする。
// 既に同じ名前があれば上書きする（中断した書き込みのやり直し）。
// Deliver を 2 段に分けたもので、配送先の名前（Base）を配送より前に決めて記録したい
// とき（POP3 の取得のように、クラッシュしても重複も消失もさせたくないとき）に使う。
func (m Mailbox) WriteTmp(r io.Reader, name string) (TmpMessage, error) {
	if name == "" {
		name = fmt.Sprintf("%d.%d.deliver", time.Now().UnixNano(), os.Getpid())
	}
	if strings.ContainsAny(name, "/:") {
		return TmpMessage{}, fmt.Errorf("maildir: invalid tmp name %q", name)
	}
	path := filepath.Join(m.Dir, "tmp", name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return TmpMessage{}, err
	}
	size, vsize, err := copyCountingCRLF(f, r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return TmpMessage{}, err
	}
	return TmpMessage{Path: path, Size: size, VSize: vsize}, nil
}

// CommitTmp は WriteTmp したファイルを base の名前で new/（letters があれば cur/）に移し、
// ディレクトリを fsync して UID を割り当てる。
func (m Mailbox) CommitTmp(t TmpMessage, base, letters string) (Message, error) {
	name := Filename{Base: base}
	isNew := letters == ""
	if !isNew {
		name = name.WithInfo(letters)
	}
	dst := filepath.Join(m.subdir(isNew), name.String())
	if _, err := os.Stat(dst); err == nil {
		return Message{}, fmt.Errorf("maildir: %s already exists", dst)
	}
	if err := os.Rename(t.Path, dst); err != nil {
		return Message{}, err
	}
	if err := syncDir(m.subdir(isNew)); err != nil {
		return Message{}, err
	}
	uid, err := m.assign(name.Base)
	if err != nil {
		return Message{}, err
	}
	return Message{UID: uid, Name: name, New: isNew, Path: dst}, nil
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// copyCountingCRLF は r を w に写し、実サイズと「LF を CRLF にしたサイズ」を返す。
func copyCountingCRLF(w io.Writer, r io.Reader) (size, vsize int64, err error) {
	br := bufio.NewReader(r)
	bw := bufio.NewWriter(w)
	var prev byte
	for {
		c, err := br.ReadByte()
		if err == io.EOF {
			break
		} else if err != nil {
			return 0, 0, err
		}
		if err := bw.WriteByte(c); err != nil {
			return 0, 0, err
		}
		size++
		vsize++
		if c == '\n' && prev != '\r' {
			vsize++
		}
		prev = c
	}
	return size, vsize, bw.Flush()
}

// MoveToCur は new/ の 1 通だけを cur/ へ移す（フラグは付けない ":2,"）。
// 既に cur/ にあればそのまま返す。
func (m Mailbox) MoveToCur(base string) (Message, error) {
	x, err := m.Find(base)
	if err != nil {
		return Message{}, err
	}
	if !x.New {
		return x, nil
	}
	name := x.Name.WithInfo(x.Name.Info)
	dst := filepath.Join(m.subdir(false), name.String())
	if err := os.Rename(x.Path, dst); err != nil {
		return Message{}, err
	}
	return Message{UID: x.UID, Name: name, Path: dst}, nil
}

// Flags はメールのフラグ（Maildir の大文字）とキーワード名を返す。
func (m Mailbox) Flags(x Message) (flags string, keywords []string, err error) {
	kw, err := ReadKeywords(m.Dir)
	if err != nil {
		return "", nil, err
	}
	return x.Name.Flags(), kw.Names(x.Name.KeywordLetters()), nil
}

// SetFlags はメールのフラグとキーワードを置き換える。flags は Maildir の大文字（"SF" など）、
// keywords はキーワード名。未知のキーワードは dovecot-keywords に追加する。
// new/ のメールは cur/ へ移る。
func (m Mailbox) SetFlags(base, flags string, keywords []string) (Message, error) {
	for i := 0; i < len(flags); i++ {
		if c := flags[i]; c < 'A' || c > 'Z' {
			return Message{}, fmt.Errorf("maildir: invalid flag letter %q", c)
		}
	}
	letters := flags
	if len(keywords) > 0 {
		kw, err := ReadKeywords(m.Dir)
		if err != nil {
			return Message{}, err
		}
		changed := false
		for _, k := range keywords {
			c, added, err := kw.Add(k)
			if err != nil {
				return Message{}, err
			}
			changed = changed || added
			letters += string(c)
		}
		if changed {
			if err := WriteKeywords(m.Dir, kw); err != nil {
				return Message{}, err
			}
		}
	}
	x, err := m.Find(base)
	if err != nil {
		return Message{}, err
	}
	name := x.Name.WithInfo(letters)
	dst := filepath.Join(m.subdir(false), name.String())
	if dst != x.Path {
		if err := os.Rename(x.Path, dst); err != nil {
			return Message{}, err
		}
	}
	return Message{UID: x.UID, Name: name, Path: dst}, nil
}

// MoveTo はメールを dst へ移す。キーワード文字を dst の dovecot-keywords の番号に付け替え、
// dst で新しい UID を割り当て、元の uidlist から消す。ファイル名の Base は変えない
// （Dovecot と同じ）。新しい UID を返す。
func (m Mailbox) MoveTo(base string, dst Mailbox) (uint32, error) {
	if m.Dir == dst.Dir {
		return 0, fmt.Errorf("maildir: move to the same mailbox %q", m.Name)
	}
	x, err := m.Find(base)
	if err != nil {
		return 0, err
	}
	name, err := m.remapInfo(x.Name, dst)
	if err != nil {
		return 0, err
	}
	to := filepath.Join(dst.subdir(false), name.String())
	if err := os.Rename(x.Path, to); err != nil {
		return 0, err
	}
	uid, err := dst.assign(name.Base)
	if err != nil {
		return 0, err
	}
	return uid, m.forget(base)
}

// CopyTo はメールを dst へコピーする（ハードリンクできればリンク、できなければ複製）。
// コピーは新しい Base（",S= ,W=" は元のもの）になる。dst での UID を返す。
func (m Mailbox) CopyTo(base string, dst Mailbox) (uint32, error) {
	x, err := m.Find(base)
	if err != nil {
		return 0, err
	}
	name, err := m.remapInfo(x.Name, dst)
	if err != nil {
		return 0, err
	}
	size, okS := x.Name.Size()
	vsize, okW := x.Name.VirtualSize()
	if !okS {
		size = -1
	}
	if !okW {
		vsize = -1
	}
	name.Base = NewBase(time.Now(), size, vsize)
	to := filepath.Join(dst.subdir(false), name.String())
	if err := os.Link(x.Path, to); err != nil {
		if err := copyFile(x.Path, to, filepath.Join(dst.Dir, "tmp")); err != nil {
			return 0, err
		}
	}
	return dst.assign(name.Base)
}

func copyFile(src, dst, tmpDir string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(tmpDir, "copy.*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// remapInfo は移動・コピー先のキーワード番号に合わせた Info を作る（先の dovecot-keywords は必要なら書く）。
func (m Mailbox) remapInfo(n Filename, dst Mailbox) (Filename, error) {
	letters := n.KeywordLetters()
	if letters == "" {
		return n.WithInfo(n.Flags()), nil
	}
	from, err := ReadKeywords(m.Dir)
	if err != nil {
		return Filename{}, err
	}
	to, err := ReadKeywords(dst.Dir)
	if err != nil {
		return Filename{}, err
	}
	mapped, changed, err := Remap(letters, from, &to)
	if err != nil {
		return Filename{}, err
	}
	if changed {
		if err := WriteKeywords(dst.Dir, to); err != nil {
			return Filename{}, err
		}
	}
	return n.WithInfo(n.Flags() + mapped), nil
}

// Expunge はメールを消す（ファイルを消し、uidlist から除く。UID は再利用しない）。
func (m Mailbox) Expunge(base string) error {
	x, err := m.Find(base)
	if err != nil {
		return err
	}
	if err := os.Remove(x.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return m.forget(base)
}

// ExpungeDeleted は \Deleted（T）の付いたメールをすべて消し、消した Base を返す。
func (m Mailbox) ExpungeDeleted() ([]string, error) {
	cur, err := m.list(false)
	if err != nil {
		return nil, err
	}
	var gone []string
	for _, x := range cur {
		if !x.Name.Has(FlagTrashed) {
			continue
		}
		if err := m.Expunge(x.Name.Base); err != nil {
			return gone, err
		}
		gone = append(gone, x.Name.Base)
	}
	return gone, nil
}
