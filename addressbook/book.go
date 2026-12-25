package addressbook

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultPath は既定の置き場所：$XDG_DATA_HOME/gemail/contacts（既定 ~/.local/share/gemail/contacts）。
func DefaultPath() (string, error) { return DefaultPathFor("gemail") }

// DefaultPathFor はメールの名前 name の既定の置き場所：$XDG_DATA_HOME/name/contacts。
func DefaultPathFor(name string) (string, error) {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, name, "contacts"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", name, "contacts"), nil
}

// Book はアドレス帳。読んだときの中身を持つ（ファイルを書き換えたら Reload）。
type Book struct {
	path   string
	single bool // path が 1 つの .vcf ファイル

	mu       sync.Mutex
	contacts []Contact
}

// Open は path のアドレス帳を読む。path が .vcf で終われば 1 つのファイル、それ以外は
// ディレクトリ（中の *.vcf を読む）。まだ無ければ空のアドレス帳（最初の保存で作る）。
func Open(path string) (*Book, error) {
	if path == "" {
		return nil, errors.New("addressbook: no path")
	}
	b := &Book{path: filepath.Clean(path), single: strings.EqualFold(filepath.Ext(path), ".vcf")}
	if st, err := os.Stat(b.path); err == nil && st.IsDir() {
		b.single = false
	}
	return b, b.Reload()
}

// Path は置き場所。
func (b *Book) Path() string { return b.path }

// Reload はファイルを読み直す。読めないファイルがあればそれを飛ばし、最初のエラーを返す。
func (b *Book) Reload() error {
	var cs []Contact
	var firstErr error
	read := func(file string) {
		data, err := os.ReadFile(file)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			return
		}
		got, err := Parse(bytes.NewReader(data))
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", file, err)
			}
			return
		}
		for i := range got {
			got[i].file = file
		}
		cs = append(cs, got...)
	}
	if b.single {
		if _, err := os.Stat(b.path); err == nil {
			read(b.path)
		} else if !os.IsNotExist(err) {
			firstErr = err
		}
	} else {
		files, err := filepath.Glob(filepath.Join(b.path, "*.vcf"))
		if err != nil {
			return err
		}
		sort.Strings(files)
		for _, f := range files {
			read(f)
		}
	}
	sortContacts(cs)
	b.mu.Lock()
	b.contacts = cs
	b.mu.Unlock()
	return firstErr
}

// All はすべての連絡先（名前の順）。
func (b *Book) All() []Contact {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Contact(nil), b.contacts...)
}

func (b *Book) filter(keep func(Contact) bool) []Contact {
	var out []Contact
	for _, c := range b.All() {
		if keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// Search は名前・アドレス・組織・タグ・メモに q を含む連絡先（大文字小文字を区別しない）。
// 「#タグ」はそのタグ（と下のタグ）を持つもの。空白で区切ると全部に合うもの。空なら全部。
func (b *Book) Search(q string) []Contact {
	words := strings.Fields(strings.ToLower(q))
	return b.filter(func(c Contact) bool {
		for _, w := range words {
			if t, ok := strings.CutPrefix(w, "#"); ok {
				if t == "" { // 「#」だけは何も絞らない
					continue
				}
				if !c.HasTag(t) {
					return false
				}
				continue
			}
			hay := strings.ToLower(strings.Join(append([]string{c.Name, c.Org, c.Note, strings.Join(c.Categories, " ")}, addresses(c)...), "\n"))
			if !strings.Contains(hay, w) {
				return false
			}
		}
		return true
	})
}

func addresses(c Contact) []string {
	out := make([]string, len(c.Emails))
	for i, e := range c.Emails {
		out[i] = e.Address
	}
	return out
}

// WithTag は tag（と下のタグ）を持つ連絡先。
func (b *Book) WithTag(tag string) []Contact {
	return b.filter(func(c Contact) bool { return c.HasTag(tag) })
}

// Tags は使われているタグ（「営業部/1課」があれば「営業部」も）を並べたもの。
func (b *Book) Tags() []string {
	seen := map[string]string{}
	for _, c := range b.All() {
		for _, t := range c.Categories {
			parts := strings.Split(t, "/")
			for i := range parts {
				p := strings.Join(parts[:i+1], "/")
				if _, ok := seen[strings.ToLower(p)]; !ok {
					seen[strings.ToLower(p)] = p
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, t := range seen {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// Find は addr を持つ連絡先。
func (b *Book) Find(addr string) (Contact, bool) {
	for _, c := range b.All() {
		if c.HasAddress(addr) {
			return c, true
		}
	}
	return Contact{}, false
}

// Add は addr の連絡先にタグを足して保存する。無ければ name で作る。作ったら created。
func (b *Book) Add(name, addr string, tags ...string) (c Contact, created bool, err error) {
	addr = strings.TrimSpace(addr)
	if addr == "" || !strings.Contains(addr, "@") {
		return Contact{}, false, fmt.Errorf("addressbook: not a mail address: %q", addr)
	}
	if c, ok := b.Find(addr); ok {
		changed := c.AddTags(tags...)
		if c.Name == "" && name != "" {
			c.Name, changed = name, true
		}
		if changed {
			err = b.Save(c)
		}
		c, _ = b.Find(addr)
		return c, false, err
	}
	if name == "" {
		name = addr
	}
	c = Contact{UID: NewUID(), Name: name, Emails: []Email{{Address: addr}}}
	c.AddTags(tags...)
	if err := b.Save(c); err != nil {
		return Contact{}, false, err
	}
	c, _ = b.Find(addr)
	return c, true, nil
}

// NewUID は新しい連絡先の UID（urn:uuid:…、ランダムな UUID）。
func NewUID() string {
	var u [16]byte
	rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// fileName は 1 連絡先 1 ファイルのときのファイル名（UID から作る）。
func fileName(uid string) string {
	s := strings.TrimPrefix(uid, "urn:uuid:")
	s = strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, s)
	s = strings.Trim(s, ".")
	if s == "" {
		s = strings.TrimPrefix(NewUID(), "urn:uuid:")
	}
	return s + ".vcf"
}

// Save は c を保存する（UID が同じものを置き換える。無ければ足す）。ファイルは 0600、
// ディレクトリは 0700。書きかけのファイルを残さない（一時ファイルに書いて置き換える）。
func (b *Book) Save(c Contact) error {
	if c.UID == "" {
		c.UID = NewUID()
	}
	if b.single {
		all := b.All()
		found := false
		for i := range all {
			if all[i].UID == c.UID {
				all[i], found = c, true
			}
		}
		if !found {
			all = append(all, c)
		}
		if err := writeAtomic(b.path, Format(all...)); err != nil {
			return err
		}
		return b.Reload()
	}
	file := c.file
	if file == "" || filepath.Dir(file) != b.path {
		file = filepath.Join(b.path, fileName(c.UID))
	}
	if err := writeAtomic(file, Format(c)); err != nil {
		return err
	}
	return b.Reload()
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".vcf-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// Remove は c（UID で探す）をアドレス帳から除く。backupDir が空でなければ、先にその vCard を
// backupDir（0700）に 0600 で書いておく（戻すときはそのファイルをアドレス帳のディレクトリに置く）。
// 書いたバックアップのパスを返す。
func (b *Book) Remove(c Contact, backupDir string) (backup string, err error) {
	if c.UID == "" {
		return "", errors.New("addressbook: no UID")
	}
	var found *Contact
	all := b.All()
	rest := all[:0:0]
	for i := range all {
		if all[i].UID == c.UID {
			found = &all[i]
			continue
		}
		rest = append(rest, all[i])
	}
	if found == nil {
		return "", fmt.Errorf("addressbook: %s: not found", c.UID)
	}
	if backupDir != "" {
		backup = filepath.Join(backupDir, time.Now().Format("20060102-150405-")+fileName(c.UID))
		if err := writeAtomic(backup, Format(*found)); err != nil {
			return "", err
		}
	}
	if b.single {
		err = writeAtomic(b.path, Format(rest...))
	} else if found.file != "" {
		// 1 ファイルに複数の連絡先があれば（手で作ったものなど）、ほかを残して書き直す
		var same []Contact
		for _, o := range rest {
			if o.file == found.file {
				same = append(same, o)
			}
		}
		if len(same) > 0 {
			err = writeAtomic(found.file, Format(same...))
		} else {
			err = os.Remove(found.file)
		}
	}
	if err != nil {
		return backup, err
	}
	return backup, b.Reload()
}
