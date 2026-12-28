package tbimport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/ge-editor/gemailclient/maildir"
)

// Folder は移すフォルダ 1 つ。
type Folder struct {
	Name   string // 変換先のメールボックス名（区切りは "."）
	Source string // mbox のパス。子だけを持つフォルダは空
	Size   int64
	Notes  []string // 名前を変えたことなど
}

// 索引・設定・記録など、メールではないファイル
var notMail = regexp.MustCompile(`(?i)(\.(msf|dat|json|sqlite|html|rdf|bak|log)$|^\.)`)

var hashTail = regexp.MustCompile(`[0-9a-f]{8}$`)

// nameHash は Thunderbird がファイル名に使えない文字や長すぎる名前のときに末尾に付ける 8 桁
// （NS_MsgHashIfNecessary）。名前の UTF-16LE のバイト列から求める。
func nameHash(s string) string {
	h := uint32(1)
	for _, u := range utf16.Encode([]rune(s)) {
		for _, c := range []byte{byte(u), byte(u >> 8)} {
			h = 0x63c63cd9*h + 0x9c39c33d + uint32(c)
		}
	}
	return fmt.Sprintf("%08x", h)
}

// loadNames はプロファイルの folderCache.json にあるフォルダの名前を「ハッシュの 8 桁 → 名前」で返す。
// ハッシュが合うものだけなので、別のフォルダの名前や文字化けした名前は入らない。
func loadNames(profile string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(profile, "folderCache.json"))
	if err != nil {
		return out
	}
	var cache map[string]struct {
		FolderName string `json:"folderName"`
	}
	if json.Unmarshal(b, &cache) != nil {
		return out
	}
	for _, v := range cache {
		if v.FolderName != "" {
			out[nameHash(v.FolderName)] = v.FolderName
		}
	}
	return out
}

// segment はファイル名 1 つをメールボックス名の 1 階層にする。
func segment(file string, names map[string]string) (string, []string) {
	var notes []string
	s := file
	if h := hashTail.FindString(file); h != "" {
		if real, ok := names[h]; ok && strings.HasPrefix(real, strings.TrimSuffix(file, h)) {
			s = real
			notes = append(notes, fmt.Sprintf("元の名前に戻す: %s → %s", file, real))
		}
	}
	t := strings.Map(func(r rune) rune {
		if r == maildir.Separator || r == '/' || r < ' ' || r == 0x7f {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if t == "" {
		t = "_"
	}
	if t != s {
		notes = append(notes, fmt.Sprintf("使えない文字を変える: %q → %q", s, t))
	}
	return t, notes
}

// Folders は account（<プロファイル>/Mail/<サーバー> など）のフォルダを名前順（INBOX が先頭）で返す。
// 書き込みはしない。変換先の名前が重なるときはエラー。
func Folders(account string) ([]Folder, error) {
	names := loadNames(filepath.Dir(filepath.Dir(account)))
	var out []Folder
	var walk func(dir, prefix string) error
	walk = func(dir, prefix string) error {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		files := map[string]os.DirEntry{} // ファイル名 → mbox（nil は子だけ）
		kids := map[string]bool{}
		for _, e := range ents {
			n := e.Name()
			switch {
			case e.IsDir() && strings.HasSuffix(n, ".sbd"):
				b := strings.TrimSuffix(n, ".sbd")
				kids[b] = true
				if _, ok := files[b]; !ok {
					files[b] = nil
				}
			case e.IsDir():
				if _, err := os.Stat(filepath.Join(dir, n, "cur")); err == nil {
					return fmt.Errorf("%s は Maildir 形式です（mbox だけに対応）", filepath.Join(dir, n))
				}
			case e.Type().IsRegular() && !notMail.MatchString(n):
				files[n] = e
			}
		}
		for n, e := range files {
			seg, notes := segment(n, names)
			f := Folder{Name: prefix + seg, Notes: notes}
			if prefix == "" && maildir.IsInbox(seg) {
				f.Name = maildir.Inbox
			}
			if e != nil {
				fi, err := e.Info()
				if err != nil {
					return err
				}
				f.Source, f.Size = filepath.Join(dir, n), fi.Size()
			}
			d, err := maildir.DirName(f.Name)
			if err != nil {
				return err
			}
			if len(d) > 255 {
				return fmt.Errorf("変換先の名前が長すぎます: %s", f.Name)
			}
			out = append(out, f)
			if kids[n] {
				if err := walk(filepath.Join(dir, n+".sbd"), f.Name+string(maildir.Separator)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(account, ""); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := maildir.IsInbox(out[i].Name), maildir.IsInbox(out[j].Name); a != b {
			return a
		}
		return out[i].Name < out[j].Name
	})
	for i := 1; i < len(out); i++ {
		if out[i].Name == out[i-1].Name {
			return nil, fmt.Errorf("変換先の名前が重なります: %s（%s と %s）", out[i].Name, out[i-1].Source, out[i].Source)
		}
	}
	return out, nil
}
