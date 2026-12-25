package ui

import (
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
)

// DesktopOpen はファイルを xdg-open で開く（終わるのを待たない。出力は捨てて端末の画面を壊さない）。
func DesktopOpen(path string) error {
	exe, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New(i18n.T("ui.xdgopen.missing"))
	}
	cmd := exec.Command(exe, path)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// riskyExt は開く前に確認する拡張子（実行できる・スクリプトのもの）。
var riskyExt = map[string]bool{
	".exe": true, ".com": true, ".bat": true, ".cmd": true, ".scr": true, ".msi": true, ".pif": true,
	".ps1": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".hta": true,
	".jar": true, ".sh": true, ".bash": true, ".zsh": true, ".csh": true, ".py": true, ".pl": true,
	".rb": true, ".php": true, ".desktop": true, ".appimage": true, ".run": true, ".bin": true,
	".deb": true, ".rpm": true, ".lnk": true, ".reg": true, ".apk": true, ".dll": true, ".so": true,
	".elf": true, ".command": true, ".iso": true, ".img": true,
}

// Risky は名前か中身の先頭から、実行できるファイルかもしれなければ true（開く前に確かめる）。
func Risky(name string, head []byte) bool {
	if riskyExt[strings.ToLower(filepath.Ext(name))] {
		return true
	}
	for _, magic := range [][]byte{{0x7f, 'E', 'L', 'F'}, []byte("#!"), []byte("MZ")} {
		if bytes.HasPrefix(head, magic) {
			return true
		}
	}
	return false
}

// FileHead はファイルの先頭 n バイト（読めなければ空）。
func FileHead(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b := make([]byte, n)
	k, _ := io.ReadFull(f, b)
	return b[:k]
}

// LocalPath はパスか file:// の URL をパスにする（~ を展開）。
func LocalPath(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "file:") {
		u, err := url.Parse(s)
		if err != nil {
			return "", err
		}
		if u.Host != "" && u.Host != "localhost" {
			return "", errors.New(i18n.T("ui.file.remote", "url", s))
		}
		s = u.Path
	}
	return AbsPath(s), nil
}

// CopyFile は src を dst に写す（一時ファイルに書いてから名前を変える。権限は 0600）。
// overwrite が偽なら、dst があれば失敗する。
func CopyFile(src, dst string, overwrite bool) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".gemail-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if !overwrite {
		return os.Link(tmp.Name(), dst)
	}
	return os.Rename(tmp.Name(), dst)
}
