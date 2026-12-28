package imapprovider

import (
	"bufio"
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/textproto"
)

// メールの一覧の情報（エンベロープ・BODYSTRUCTURE・大きさ・受信日時・ヘッダ）のキャッシュ。
//
// Maildir のメールのファイルは中身が変わらない（フラグが変わるとファイル名の ":2," の後ろが変わるだけ）
// ので、ファイル名の Base（":" の前）をキーにすれば、ファイルが消えるまで同じ値を使える。
// 1 通目の FETCH でファイルを丸ごと読んで全部を作り、以後はファイルを読まない。
//
//   - メモリ：Provider 全体で上限つきの LRU（cacheEntries 件）。
//   - ディスク：メールボックスごとに 1 つのファイル <cache_dir>/<利用者>/<メールボックス>.cache（0600）。
//     1 行目が見出し（版・UIDVALIDITY）、2 行目からが「Base<TAB>JSON」の 1 通 1 行で、足すときは
//     末尾に書き足す（同じ Base の古い行は無効になる）。開くときに行の位置だけを読み、使うときにその
//     行を読む。無効な行が多くなったら書き直す。版や UIDVALIDITY が違う・壊れているなら捨てて作り直す。

const (
	cacheVersion = 1
	cacheMagic   = "gemail-imapprovider-cache"
	// DefaultCacheEntries はメモリのキャッシュの既定の件数。
	DefaultCacheEntries = 20000
)

// DefaultCacheDir はキャッシュの既定の場所（$XDG_STATE_HOME/imapprovider/cache、無ければ
// ~/.local/state/imapprovider/cache）。決められなければ ""（ディスクには置かない）。
func DefaultCacheDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" && filepath.IsAbs(d) {
		return filepath.Join(d, "imapprovider", "cache")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "imapprovider", "cache")
}

// msgInfo は 1 通の一覧の情報。
type msgInfo struct {
	Size int64          `json:"s"` // RFC822.SIZE（CRLF での大きさ）
	Date int64          `json:"d"` // 受信日時（ファイルの mtime、UnixNano）
	Env  *imap.Envelope `json:"e,omitempty"`
	BS   *bsJSON        `json:"b,omitempty"`
	Hdr  []byte         `json:"h,omitempty"` // ヘッダ（droppedField を除く）と空行。CRLF

	bs imap.BodyStructure // BS を戻したもの（メモリだけ）
}

func (i *msgInfo) date() time.Time { return time.Unix(0, i.Date) }

func (i *msgInfo) bodyStructure() imap.BodyStructure {
	if i.bs == nil && i.BS != nil {
		i.bs = fillEmptyMultipart(i.BS.value()) // 前の版が書いたキャッシュには子の無い multipart がある
	}
	return i.bs
}

// fillEmptyMultipart は、子の無い multipart（boundary が合わないなどの壊れたメール）に、Dovecot と同じく
// 大きさ 0 の text/plain を 1 つ入れて返す。IMAP の BODYSTRUCTURE では子の無い multipart を表せず、
// go-imap は panic する。
func fillEmptyMultipart(bs imap.BodyStructure) imap.BodyStructure {
	switch bs := bs.(type) {
	case *imap.BodyStructureMultiPart:
		if len(bs.Children) == 0 {
			bs.Children = []imap.BodyStructure{&imap.BodyStructureSinglePart{Type: "text", Subtype: "plain",
				Params: map[string]string{"charset": "us-ascii"}, Encoding: "7bit",
				Text: &imap.BodyStructureText{}, Extended: &imap.BodyStructureSinglePartExt{}}}
		}
		for _, c := range bs.Children {
			fillEmptyMultipart(c)
		}
	case *imap.BodyStructureSinglePart:
		if bs.MessageRFC822 != nil {
			fillEmptyMultipart(bs.MessageRFC822.BodyStructure)
		}
	}
	return bs
}

// droppedField は、キャッシュのヘッダに入れない（大きくて一覧では使わない）フィールド。
func droppedField(k string) bool {
	k = strings.ToLower(k)
	switch k {
	case "received", "x-received", "dkim-signature", "authentication-results", "received-spf",
		"x-google-dkim-signature", "x-gm-message-state", "x-google-smtp-source", "x-forefront-antispam-report",
		"domainkey-signature", "x-originating-ip":
		return true
	}
	return strings.HasPrefix(k, "arc-") || strings.HasPrefix(k, "x-ms-exchange-") || strings.HasPrefix(k, "x-microsoft-antispam")
}

// infoFromFile はファイルを読んで一覧の情報を作る。
func infoFromFile(path string) (*msgInfo, error) {
	buf, err := readCRLF(path)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return infoFromBytes(buf, fi.ModTime()), nil
}

func infoFromBytes(buf []byte, mtime time.Time) *msgInfo {
	info := &msgInfo{Size: int64(len(buf)), Date: mtime.UnixNano(), Env: envelope(buf)}
	info.bs = fillEmptyMultipart(imapserver.ExtractBodyStructure(bytes.NewReader(buf)))
	info.BS = toBSJSON(info.bs)
	info.Hdr = trimmedHeader(buf)
	return info
}

// trimmedHeader はヘッダから droppedField を除いたもの（末尾に空行）。
func trimmedHeader(buf []byte) []byte {
	h, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(buf)))
	if err != nil {
		return nil
	}
	f := h.Fields()
	var del []string
	for f.Next() {
		if droppedField(f.Key()) {
			del = append(del, f.Key())
		}
	}
	for _, k := range del {
		h.Del(k)
	}
	var out bytes.Buffer
	if textproto.WriteHeader(&out, h) != nil {
		return nil
	}
	return out.Bytes()
}

// fromCache は、この BODY[...] をキャッシュのヘッダから作れるなら true（HEADER.FIELDS で、
// droppedField を含まず、範囲指定が無いもの）。
func fromCache(bs *imap.FetchItemBodySection) bool {
	if bs.Specifier != imap.PartSpecifierHeader || len(bs.Part) > 0 || bs.HeaderFieldsNot != nil || len(bs.HeaderFields) == 0 || bs.Partial != nil {
		return false
	}
	for _, k := range bs.HeaderFields {
		if droppedField(k) {
			return false
		}
	}
	return true
}

// ---- メモリの LRU ----

type memKey struct {
	box  *boxCache
	base string
}

type memEntry struct {
	key  memKey
	info *msgInfo
}

// memCache は Provider 全体のメモリのキャッシュ。
type memCache struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[memKey]*list.Element
}

func newMemCache(max int) *memCache {
	return &memCache{max: max, ll: list.New(), m: map[memKey]*list.Element{}}
}

func (c *memCache) get(k memKey) *msgInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*memEntry).info
	}
	return nil
}

func (c *memCache) put(k memKey, info *msgInfo) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		e.Value.(*memEntry).info = info
		c.ll.MoveToFront(e)
		return
	}
	c.m[k] = c.ll.PushFront(&memEntry{key: k, info: info})
	for c.ll.Len() > c.max {
		e := c.ll.Back()
		c.ll.Remove(e)
		delete(c.m, e.Value.(*memEntry).key)
	}
}

func (c *memCache) remove(k memKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.ll.Remove(e)
		delete(c.m, k)
	}
}

// removeBox はメールボックスの分を全部消す。
func (c *memCache) removeBox(b *boxCache) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.m {
		if k.box == b {
			c.ll.Remove(e)
			delete(c.m, k)
		}
	}
}

func (c *memCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// ---- ディスク ----

type cacheHeader struct {
	Magic       string `json:"magic"`
	Version     int    `json:"version"`
	UIDValidity uint32 `json:"uidvalidity"`
}

type recLoc struct {
	off int64
	n   int // 行の長さ（改行を含む）
}

// boxCache は 1 つのメールボックスのキャッシュ（メモリの LRU とディスクのファイル）。mailbox.mu で守る。
type boxCache struct {
	mem     *memCache
	path    string // "" ならディスクには置かない
	uv      uint32
	f       *os.File
	size    int64
	index   map[string]recLoc
	garbage int
	logf    func(format string, a ...any)
}

// cacheFile はメールボックスのキャッシュのファイルのパス（dir が "" なら ""）。
func cacheFile(dir, user, mailbox string) string {
	if dir == "" || dir == "off" {
		return ""
	}
	return filepath.Join(dir, url.PathEscape(user), cacheName(mailbox))
}

// maxFileName はファイル名の長さの上限（Linux の多くのファイルシステムで 255 バイト）。
const maxFileName = 255

// cacheName はメールボックスのキャッシュのファイル名。日本語は 1 文字が 9 バイトになるので、
// 上限を超えるときは頭だけを残して名前全体のハッシュを付ける。区切りの "%-" は PathEscape の
// 結果には現れないので、短い名前のファイルとは重ならない。
func cacheName(mailbox string) string {
	const ext = ".cache"
	n := url.PathEscape(mailbox)
	if len(n)+len(ext) <= maxFileName {
		return n + ext
	}
	tail := fmt.Sprintf("%%-%x", sha256.Sum256([]byte(mailbox))) + ext
	return n[:maxFileName-len(tail)] + tail
}

// openBoxCache はキャッシュを開く。ディスクのファイルが使えなければメモリだけで続ける。
func openBoxCache(mem *memCache, path string, uv uint32, logf func(string, ...any)) *boxCache {
	b := &boxCache{mem: mem, path: path, uv: uv, index: map[string]recLoc{}, logf: logf}
	if path == "" {
		return b
	}
	if err := b.load(); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("cache %s: %v (rebuilding)", path, err)
		}
		if err := b.reset(); err != nil {
			logf("cache %s: %v (memory only)", path, err)
			b.closeFile()
			b.path = ""
		}
	}
	return b
}

// load はファイルを開いて行の位置を読む。末尾の書きかけの行は切り捨てる。
func (b *boxCache) load() error {
	f, err := os.OpenFile(b.path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	if fi, err := f.Stat(); err != nil {
		return err
	} else if fi.Mode().Perm()&0o077 != 0 {
		if err := f.Chmod(0o600); err != nil {
			return err
		}
	}
	r := bufio.NewReaderSize(f, 1<<16)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("no header: %v", err)
	}
	var h cacheHeader
	if json.Unmarshal(line, &h) != nil || h.Magic != cacheMagic {
		return errors.New("not a cache file")
	}
	if h.Version != cacheVersion {
		return fmt.Errorf("version %d", h.Version)
	}
	if h.UIDValidity != b.uv {
		return fmt.Errorf("UIDVALIDITY changed (%d -> %d)", h.UIDValidity, b.uv)
	}
	off := int64(len(line))
	for {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			if len(line) > 0 { // 書きかけ
				if err := f.Truncate(off); err != nil {
					return err
				}
			}
			break
		}
		if err != nil {
			return err
		}
		tab := bytes.IndexByte(line, '\t')
		if tab <= 0 {
			return fmt.Errorf("broken line at %d", off)
		}
		base := string(line[:tab])
		if _, dup := b.index[base]; dup {
			b.garbage++
		}
		b.index[base] = recLoc{off: off, n: len(line)}
		off += int64(len(line))
	}
	b.f, b.size = f, off
	ok = true
	return nil
}

// reset はファイルを見出しだけにして作り直す。
func (b *boxCache) reset() error {
	b.closeFile()
	b.index, b.garbage = map[string]recLoc{}, 0
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(b.path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	hl, _ := json.Marshal(cacheHeader{Magic: cacheMagic, Version: cacheVersion, UIDValidity: b.uv})
	hl = append(hl, '\n')
	if _, err := f.Write(hl); err != nil {
		f.Close()
		return err
	}
	b.f, b.size = f, int64(len(hl))
	return nil
}

func (b *boxCache) closeFile() {
	if b.f != nil {
		b.f.Close()
		b.f = nil
	}
}

// close はファイルを閉じる（無効な行が多ければ先に書き直す）。
func (b *boxCache) close() {
	if b.f != nil && b.garbage > 0 && b.garbage >= len(b.index) {
		b.compact()
	}
	b.closeFile()
}

// get は Base の情報（無ければ nil）。
func (b *boxCache) get(base string) *msgInfo {
	k := memKey{b, base}
	if info := b.mem.get(k); info != nil {
		return info
	}
	loc, ok := b.index[base]
	if !ok || b.f == nil {
		return nil
	}
	line := make([]byte, loc.n)
	if _, err := b.f.ReadAt(line, loc.off); err != nil {
		b.logf("cache %s: %v", b.path, err)
		return nil
	}
	tab := bytes.IndexByte(line, '\t')
	info := &msgInfo{}
	if tab <= 0 || string(line[:tab]) != base || json.Unmarshal(line[tab+1:], info) != nil {
		b.logf("cache %s: broken record for %s", b.path, base)
		delete(b.index, base)
		return nil
	}
	b.mem.put(k, info)
	return info
}

// put は Base の情報をメモリとディスクに入れる。
func (b *boxCache) put(base string, info *msgInfo) {
	b.mem.put(memKey{b, base}, info)
	if b.f == nil || strings.ContainsAny(base, "\t\n") {
		return
	}
	js, err := json.Marshal(info)
	if err != nil {
		return
	}
	line := make([]byte, 0, len(base)+len(js)+2)
	line = append(append(append(append(line, base...), '\t'), js...), '\n')
	if _, err := b.f.WriteAt(line, b.size); err != nil {
		b.logf("cache %s: %v (memory only)", b.path, err)
		b.closeFile()
		return
	}
	if _, dup := b.index[base]; dup {
		b.garbage++
	}
	b.index[base] = recLoc{off: b.size, n: len(line)}
	b.size += int64(len(line))
}

// keep は、今あるメールの Base（live）に無いものを消す。無効な行が多ければファイルを書き直す。
func (b *boxCache) keep(live map[string]bool) {
	for base := range b.index {
		if !live[base] {
			delete(b.index, base)
			b.mem.remove(memKey{b, base})
			b.garbage++
		}
	}
	if b.f != nil && b.garbage > 1000 && b.garbage > len(b.index) {
		b.compact()
	}
}

// forget は Base の分を消す。
func (b *boxCache) forget(base string) {
	if _, ok := b.index[base]; ok {
		delete(b.index, base)
		b.garbage++
	}
	b.mem.remove(memKey{b, base})
}

// compact は有効な行だけでファイルを書き直す（一時ファイルに書いて rename）。
func (b *boxCache) compact() {
	tmp, err := os.CreateTemp(filepath.Dir(b.path), ".cache-*")
	if err != nil {
		b.logf("cache %s: %v", b.path, err)
		return
	}
	defer os.Remove(tmp.Name())
	w := bufio.NewWriterSize(tmp, 1<<16)
	hl, _ := json.Marshal(cacheHeader{Magic: cacheMagic, Version: cacheVersion, UIDValidity: b.uv})
	hl = append(hl, '\n')
	w.Write(hl)
	off := int64(len(hl))
	index := make(map[string]recLoc, len(b.index))
	for base, loc := range b.index {
		line := make([]byte, loc.n)
		if _, err := b.f.ReadAt(line, loc.off); err != nil {
			continue
		}
		w.Write(line)
		index[base] = recLoc{off: off, n: len(line)}
		off += int64(len(line))
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		b.logf("cache %s: %v", b.path, err)
		return
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return
	}
	if err := os.Rename(tmp.Name(), b.path); err != nil {
		tmp.Close()
		b.logf("cache %s: %v", b.path, err)
		return
	}
	b.closeFile()
	b.f, b.size, b.index, b.garbage = tmp, off, index, 0
}

// drop はメールボックスが消えたとき・名前が変わったときに、キャッシュを捨てる。
func (b *boxCache) drop() {
	b.closeFile()
	b.mem.removeBox(b)
	b.index = map[string]recLoc{}
	if b.path != "" {
		os.Remove(b.path)
	}
}

// ---- BODYSTRUCTURE を JSON にする（imap.BodyStructure はインターフェースなのでそのままでは戻せない） ----

type bsJSON struct {
	Single *singleJSON `json:"s,omitempty"`
	Multi  *multiJSON  `json:"m,omitempty"`
}

type singleJSON struct {
	Type, Subtype string
	Params        map[string]string
	ID            string `json:",omitempty"`
	Description   string `json:",omitempty"`
	Encoding      string `json:",omitempty"`
	Size          uint32
	RFC822        *rfc822JSON                      `json:",omitempty"`
	Text          *imap.BodyStructureText          `json:",omitempty"`
	Extended      *imap.BodyStructureSinglePartExt `json:",omitempty"`
}

type rfc822JSON struct {
	Envelope *imap.Envelope
	Body     *bsJSON
	NumLines int64
}

type multiJSON struct {
	Children []*bsJSON
	Subtype  string
	Extended *imap.BodyStructureMultiPartExt `json:",omitempty"`
}

func toBSJSON(bs imap.BodyStructure) *bsJSON {
	switch bs := bs.(type) {
	case *imap.BodyStructureSinglePart:
		s := &singleJSON{Type: bs.Type, Subtype: bs.Subtype, Params: bs.Params, ID: bs.ID, Description: bs.Description,
			Encoding: bs.Encoding, Size: bs.Size, Text: bs.Text, Extended: bs.Extended}
		if m := bs.MessageRFC822; m != nil {
			s.RFC822 = &rfc822JSON{Envelope: m.Envelope, Body: toBSJSON(m.BodyStructure), NumLines: m.NumLines}
		}
		return &bsJSON{Single: s}
	case *imap.BodyStructureMultiPart:
		m := &multiJSON{Subtype: bs.Subtype, Extended: bs.Extended}
		for _, c := range bs.Children {
			m.Children = append(m.Children, toBSJSON(c))
		}
		return &bsJSON{Multi: m}
	}
	return nil
}

func (j *bsJSON) value() imap.BodyStructure {
	switch {
	case j == nil:
		return nil
	case j.Single != nil:
		s := j.Single
		bs := &imap.BodyStructureSinglePart{Type: s.Type, Subtype: s.Subtype, Params: s.Params, ID: s.ID,
			Description: s.Description, Encoding: s.Encoding, Size: s.Size, Text: s.Text, Extended: s.Extended}
		if m := s.RFC822; m != nil {
			bs.MessageRFC822 = &imap.BodyStructureMessageRFC822{Envelope: m.Envelope, BodyStructure: m.Body.value(), NumLines: m.NumLines}
		}
		return bs
	case j.Multi != nil:
		bs := &imap.BodyStructureMultiPart{Subtype: j.Multi.Subtype, Extended: j.Multi.Extended}
		for _, c := range j.Multi.Children {
			if v := c.value(); v != nil {
				bs.Children = append(bs.Children, v)
			}
		}
		return bs
	}
	return nil
}
