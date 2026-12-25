package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFileItems(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"見積書.pdf", "mitsumori.txt", "Memo.md", ".hidden", "notes.txt"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o600)
	}
	os.Mkdir(filepath.Join(dir, "mail"), 0o700)
	os.Symlink(filepath.Join(dir, "mail"), filepath.Join(dir, "maillink"))
	d := dir + "/"
	if got := FileItems(d); !reflect.DeepEqual(got, []string{"mail/", "maillink/", "Memo.md", "mitsumori.txt", "notes.txt", "見積書.pdf"}) {
		t.Errorf("all: %q", got)
	}
	// 始まるもの、次に含むもの。大文字・小文字は区別しない
	if got := FileItems(d + "m"); !reflect.DeepEqual(got, []string{"mail/", "maillink/", "Memo.md", "mitsumori.txt"}) {
		t.Errorf("m: %q", got)
	}
	if got := FileItems(d + "ote"); !reflect.DeepEqual(got, []string{"notes.txt"}) {
		t.Errorf("contains: %q", got)
	}
	if got := FileItems(d + "."); !reflect.DeepEqual(got, []string{".hidden"}) {
		t.Errorf("hidden: %q", got)
	}
	// 打った名前そのもの 1 つだけなら出さない
	if got := FileItems(d + "notes.txt"); got != nil {
		t.Errorf("exact: %q", got)
	}
	if got := FileAccept(d+"me", "Memo.md"); got != d+"Memo.md" {
		t.Errorf("accept %q", got)
	}
	if got := FileAccept(d+"ma", "mail/"); got != d+"mail/" {
		t.Errorf("accept dir %q", got)
	}
	// ~ の展開
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.WriteFile(filepath.Join(home, "a.txt"), nil, 0o600)
	if got := FileItems("~/"); !reflect.DeepEqual(got, []string{"a.txt"}) {
		t.Errorf("home: %q", got)
	}
	if got := FileAccept("~", "a.txt"); got != "~/a.txt" {
		t.Errorf("accept ~ %q", got)
	}
	if got := AbsPath("~/a.txt"); got != filepath.Join(home, "a.txt") {
		t.Errorf("abs %q", got)
	}
	if got := TildePath(filepath.Join(home, "doc"), true); got != "~/doc/" {
		t.Errorf("tilde %q", got)
	}
}
