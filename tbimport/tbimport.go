// Package tbimport は Thunderbird のメール（mbox 形式）を、フォルダの階層を保ったまま
// Dovecot 互換の Maildir++ に変換する。元のデータは読むだけで、いつも新しい Maildir を作る。
//
//   - 階層: "A.sbd/B" → "A.B"。ディレクトリ名は修正 UTF-7。"." は区切りなので "_" に変える
//   - 名前: Thunderbird がハッシュで縮めた名前は、folderCache.json の名前とハッシュが合えば戻す
//   - 状態: X-Mozilla-Status の既読・返信済み・転送済み・スターと、X-Mozilla-Keys のタグを移す
//   - 削除済みの印のあるメール（圧縮前の mbox に残っている）は移さない
//   - 原文: 先頭に Thunderbird が足した行だけを除き、ほかのバイトは変えない（文字コードも変換しない）
package tbimport

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/ge-editor/gemailclient/maildir"
)

var errNotMbox = errors.New("mbox ではありません")

// Count は 1 フォルダの集計。
type Count struct {
	Messages int // 移す（移した）メール
	Expunged int // 削除済みなので移さないメール
	Unread   int
	Flagged  int
	Replied  int
	NoStatus int   // X-Mozilla-Status が無い（未読として移す）
	Escaped  int   // 本文の ">From " の行（そのまま残す）
	Bytes    int64 // 移すメールの大きさ
}

func (c *Count) add(m *message) {
	if m.Expunged() {
		c.Expunged++
		return
	}
	c.Messages++
	c.Bytes += int64(len(m.Raw))
	c.Escaped += m.Escaped
	for _, x := range []struct {
		on bool
		n  *int
	}{{m.Status&stRead == 0, &c.Unread}, {m.Status&stMarked != 0, &c.Flagged}, {m.Status&stReplied != 0, &c.Replied}, {!m.HasStatus, &c.NoStatus}} {
		if x.on {
			*x.n++
		}
	}
}

// Add は d を足す。
func (c *Count) Add(d Count) {
	c.Messages += d.Messages
	c.Expunged += d.Expunged
	c.Unread += d.Unread
	c.Flagged += d.Flagged
	c.Replied += d.Replied
	c.NoStatus += d.NoStatus
	c.Escaped += d.Escaped
	c.Bytes += d.Bytes
}

// scan は f のメールを fn に渡す。読む間に元のファイルが変わったらエラー。
func (f Folder) scan(fn func(*message) error) error {
	if f.Source == "" || f.Size == 0 {
		return nil
	}
	h, err := os.Open(f.Source)
	if err != nil {
		return err
	}
	defer h.Close()
	before, err := h.Stat()
	if err != nil {
		return err
	}
	if err := scanMbox(h, fn); err != nil {
		return fmt.Errorf("%s: %w", f.Source, err)
	}
	after, err := os.Stat(f.Source)
	if err != nil {
		return err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("%s: 読んでいる間に変わりました", f.Source)
	}
	return nil
}

// Scan は f を数える（書き込みはしない）。
func (f Folder) Scan() (Count, error) {
	var c Count
	err := f.scan(func(m *message) error { c.add(m); return nil })
	return c, err
}

// Running は account のプロファイルを Thunderbird が開いているか。
// プロファイルの lock は "<アドレス>:+<PID>" を指すシンボリックリンクで、終了後も残ることがある。
func Running(account string) bool {
	l, err := os.Readlink(filepath.Join(filepath.Dir(filepath.Dir(account)), "lock"))
	if err != nil {
		return false
	}
	_, pid, ok := strings.Cut(l, ":+")
	if !ok {
		return false
	}
	if _, err := strconv.Atoi(pid); err != nil {
		return false
	}
	b, err := os.ReadFile("/proc/" + pid + "/comm")
	return err == nil && strings.HasPrefix(string(b), "thunderbird")
}

// Convert は account のフォルダを新しい Maildir dst に変換し、書いた結果を元と照合する。
// dst がすでにあればエラー。dst+".partial" に作り、照合が済んでから dst に改名する。
// 途中で失敗したときは .partial を残す。done はフォルダが終わるたびに呼ぶ（nil でもよい）。
func Convert(account, dst string, done func(Folder, Count)) (Count, error) {
	var total Count
	if Running(account) {
		return total, errors.New("Thunderbird がこのプロファイルを開いています。終了してから実行してください")
	}
	folders, err := Folders(account)
	if err != nil {
		return total, err
	}
	tmp := dst + ".partial"
	for _, p := range []string{dst, tmp} {
		if _, err := os.Lstat(p); err == nil {
			return total, fmt.Errorf("%s はすでにあります", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return total, err
		}
	}
	if err := checkSpace(filepath.Dir(dst), folders); err != nil {
		return total, err
	}
	if err := os.Mkdir(tmp, 0700); err != nil {
		return total, err
	}
	st, err := maildir.Open(tmp)
	if err != nil {
		return total, err
	}
	var subs []string
	for _, f := range folders {
		var m maildir.Mailbox
		if maildir.IsInbox(f.Name) {
			m, err = st.Mailbox(f.Name)
		} else {
			m, err = st.Create(f.Name)
		}
		if err != nil {
			return total, err
		}
		subs = append(subs, m.Name)
		c, err := convertFolder(f, m)
		if err != nil {
			return total, fmt.Errorf("%s: %w", f.Name, err)
		}
		total.Add(c)
		if done != nil {
			done(f, c)
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, maildir.SubscriptionsName), maildir.SubscriptionsBytes(subs), 0600); err != nil {
		return total, err
	}
	return total, os.Rename(tmp, dst)
}

// checkSpace は dir に全部の mbox の分の空きがあるかを確かめる（削除済みも数えるので多めになる）。
func checkSpace(dir string, folders []Folder) error {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return err
	}
	var need int64
	for _, f := range folders {
		need += f.Size
	}
	if free := int64(fs.Bavail) * int64(fs.Bsize); free < need {
		return fmt.Errorf("%s の空きが足りません（最大 %d MiB 必要、空き %d MiB）", dir, need>>20, free>>20)
	}
	return nil
}

func convertFolder(f Folder, m maildir.Mailbox) (Count, error) {
	var c Count
	im, err := m.NewImporter()
	if err != nil {
		return c, err
	}
	defer im.Release()
	var want []string
	err = f.scan(func(x *message) error {
		c.add(x)
		if x.Expunged() {
			return nil
		}
		want = append(want, fingerprint(x.Raw, x.Flags(), len(x.Keywords)))
		return im.Add(bytes.NewReader(x.Raw), x.Date, x.Flags(), x.Keywords)
	})
	if err != nil {
		return c, err
	}
	if err := im.Commit(); err != nil {
		return c, err
	}
	return c, verify(m, want)
}

func fingerprint(raw []byte, flags string, keywords int) string {
	return fmt.Sprintf("%x %s %d", sha256.Sum256(raw), flags, keywords)
}

// verify は m のファイルを読み直し、内容・フラグ・通数が want と同じかを確かめる。
func verify(m maildir.Mailbox, want []string) error {
	ents, err := os.ReadDir(filepath.Join(m.Dir, "cur"))
	if err != nil {
		return err
	}
	got := make([]string, 0, len(ents))
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(m.Dir, "cur", e.Name()))
		if err != nil {
			return err
		}
		n := maildir.ParseFilename(e.Name())
		got = append(got, fingerprint(b, n.Flags(), len(n.KeywordLetters())))
	}
	want = append([]string(nil), want...)
	sort.Strings(want)
	sort.Strings(got)
	if len(got) != len(want) {
		return fmt.Errorf("照合: %d 通のはずが %d 通です", len(want), len(got))
	}
	for i := range got {
		if got[i] != want[i] {
			return errors.New("照合: 書いたメールの内容か状態が元と違います")
		}
	}
	return nil
}
