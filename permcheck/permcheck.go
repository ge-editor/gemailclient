// Package permcheck は設定・パスワード・状態のファイルとディレクトリの権限を確かめて直す。
//
// 緩い権限とは、グループかほかの利用者に何かの権限があること（mode & 077 != 0）。直すときは
// その部分だけを外す（持ち主の権限はそのまま。ファイルなら 0600、ディレクトリなら 0700 に
// なるのがふつう）。シンボリックリンクとほかの利用者のものは変えずに知らせる。
package permcheck

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/ge-editor/gemailclient/i18n"
)

// Target は確かめるもの。
type Target struct {
	Path string
	// Tree ならディレクトリの下をすべて（ディレクトリとファイル）。偽ならそのものだけ。
	Tree bool
	// Why は一覧に出す説明（「設定」「パスワード」など）。
	Why string
	// Ignore が true を返すもの（Tree の下のファイル）は見ない。
	Ignore func(path string, info fs.FileInfo) bool
}

// Item は確かめた結果の 1 つ（直すもの、または直せないもの）。
type Item struct {
	Path string
	Why  string
	Dir  bool
	Mode fs.FileMode // 今の権限（perm の部分）
	Want fs.FileMode // 直した後の権限
	// Skip は直さない理由（シンボリックリンク、ほかの利用者のもの）。空なら直す。
	Skip string
}

// Loose は perm が緩い（グループ・ほかの利用者に権限がある）なら true。
func Loose(perm fs.FileMode) bool { return perm&0o077 != 0 }

// Scan は targets を確かめ、緩いものと、確かめたが直さないもの（Skip）を返す。無いパスは
// 飛ばす。同じパスは 1 度だけ。
func Scan(targets []Target) []Item {
	seen := map[string]bool{}
	var out []Item
	add := func(path, why string, info fs.FileInfo) {
		if seen[path] {
			return
		}
		seen[path] = true
		it := Item{Path: path, Why: why, Dir: info.IsDir(), Mode: info.Mode().Perm()}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			// リンクの先は変えない。先が緩ければ知らせる
			st, err := os.Stat(path)
			if err != nil || !Loose(st.Mode().Perm()) {
				return
			}
			it.Mode, it.Dir = st.Mode().Perm(), st.IsDir()
			it.Skip = i18n.T("perm.skip.symlink")
		case !Loose(it.Mode):
			return
		case !mine(info):
			it.Skip = i18n.T("perm.skip.owner", "uid", owner(info))
		case !info.Mode().IsRegular() && !info.IsDir():
			return // ソケットなどは見ない
		}
		it.Want = it.Mode &^ 0o077
		out = append(out, it)
	}
	for _, t := range targets {
		if t.Path == "" {
			continue
		}
		p := filepath.Clean(t.Path)
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}
		add(p, t.Why, info)
		if !t.Tree || !info.IsDir() {
			continue
		}
		filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil || path == p {
				return nil
			}
			if info, err := d.Info(); err == nil && (t.Ignore == nil || info.IsDir() || !t.Ignore(path, info)) {
				add(path, t.Why, info)
			}
			return nil // WalkDir はシンボリックリンクの先には入らない
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Fix は Skip の無いものを直す。直す前にもう一度確かめ（シンボリックリンクになっていない、
// 持ち主が同じ）、直した数とエラーを返す。
func Fix(items []Item) (int, []error) {
	n := 0
	var errs []error
	for _, it := range items {
		if it.Skip != "" {
			continue
		}
		info, err := os.Lstat(it.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 || !mine(info) {
			errs = append(errs, fmt.Errorf("%s: %s", it.Path, i18n.T("perm.changed")))
			continue
		}
		if err := os.Chmod(it.Path, info.Mode().Perm()&^0o077); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errs
}

// Report は一覧の文（読み取り専用の窓や端末に出す）。
func Report(title string, items []Item) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", title)
	if len(items) == 0 {
		b.WriteString(i18n.T("perm.none") + "\n")
		return b.String()
	}
	fix := 0
	for _, it := range items {
		if it.Skip == "" {
			fix++
		}
	}
	b.WriteString(i18n.T("perm.summary", "fix", fix, "skip", len(items)-fix) + "\n\n")
	for _, it := range items {
		kind := i18n.T("perm.kind.file")
		if it.Dir {
			kind = i18n.T("perm.kind.dir")
		}
		if it.Skip != "" {
			fmt.Fprintf(&b, "  %s %04o          %s%s: %s\n", i18n.T("perm.notfix"), it.Mode, it.Path, i18n.T("perm.what", "kind", kind, "why", i18n.T(it.Why)), it.Skip)
			continue
		}
		fmt.Fprintf(&b, "  %04o → %04o  %s%s\n", it.Mode, it.Want, it.Path, i18n.T("perm.what", "kind", kind, "why", i18n.T(it.Why)))
	}
	return b.String()
}

// Counts は直すものと直さないものの数。
func Counts(items []Item) (fix, skip int) {
	for _, it := range items {
		if it.Skip == "" {
			fix++
		} else {
			skip++
		}
	}
	return
}

func owner(info fs.FileInfo) int {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return -1
}

// Getuid は自分の uid（テストで差し替える）。
var Getuid = os.Getuid

func mine(info fs.FileInfo) bool {
	o := owner(info)
	return o < 0 || o == Getuid()
}
