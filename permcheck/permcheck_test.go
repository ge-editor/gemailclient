package permcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanFix(t *testing.T) {
	root := t.TempDir()
	conf := filepath.Join(root, "gemail")
	os.Mkdir(conf, 0o755)
	os.WriteFile(filepath.Join(conf, "accounts.toml"), nil, 0o644)
	os.WriteFile(filepath.Join(conf, "accounts.toml.~20261221_132754-001~"), nil, 0o644)
	os.WriteFile(filepath.Join(conf, "home.pass"), nil, 0o600) // もう良い
	os.Mkdir(filepath.Join(conf, "sub"), 0o750)
	os.WriteFile(filepath.Join(conf, "sub", "key.pem"), nil, 0o640)
	other := filepath.Join(root, "other")
	os.Mkdir(other, 0o755)
	target := filepath.Join(other, "real.pass")
	os.WriteFile(target, nil, 0o644)
	os.Symlink(target, filepath.Join(conf, "link.pass")) // リンクの先は変えない
	pass := filepath.Join(root, "isp.pass")
	os.WriteFile(pass, nil, 0o600)
	os.Chmod(pass, 0o664)

	items := Scan([]Target{{Path: conf, Tree: true, Why: "設定"}, {Path: pass, Why: "パスワード"}, {Path: filepath.Join(root, "none")}})
	got := map[string]Item{}
	for _, it := range items {
		got[strings.TrimPrefix(it.Path, root+"/")] = it
	}
	want := map[string][2]os.FileMode{
		"gemail": {0o755, 0o700}, "gemail/accounts.toml": {0o644, 0o600}, "gemail/accounts.toml.~20261221_132754-001~": {0o644, 0o600},
		"gemail/sub": {0o750, 0o700}, "gemail/sub/key.pem": {0o640, 0o600}, "isp.pass": {0o664, 0o600},
	}
	for p, m := range want {
		it, ok := got[p]
		if !ok || it.Mode != m[0] || it.Want != m[1] || it.Skip != "" {
			t.Errorf("%s: %+v", p, it)
		}
	}
	if it := got["gemail/link.pass"]; !strings.Contains(it.Skip, "シンボリックリンク") {
		t.Errorf("symlink: %+v", it)
	}
	if _, ok := got["gemail/home.pass"]; ok {
		t.Error("tight file listed")
	}
	if fix, skip := Counts(items); fix != 6 || skip != 1 {
		t.Errorf("counts %d %d", fix, skip)
	}
	rep := Report("権限", items)
	if !strings.Contains(rep, "0644 → 0600  "+filepath.Join(conf, "accounts.toml")+"（ファイル・設定）") || !strings.Contains(rep, "直さない") {
		t.Errorf("report:\n%s", rep)
	}

	// ほかの利用者のもの（uid を変えて試す）
	defer func(f func() int) { Getuid = f }(Getuid)
	Getuid = func() int { return os.Getuid() + 1 }
	for _, it := range Scan([]Target{{Path: pass}}) {
		if !strings.Contains(it.Skip, "ほかの利用者") {
			t.Errorf("other owner: %+v", it)
		}
	}
	Getuid = os.Getuid

	n, errs := Fix(items)
	if n != 6 || len(errs) != 0 {
		t.Fatalf("fixed %d %v", n, errs)
	}
	for p, m := range want {
		st, _ := os.Stat(filepath.Join(root, p))
		if st.Mode().Perm() != m[1] {
			t.Errorf("%s: %04o", p, st.Mode().Perm())
		}
	}
	if st, _ := os.Stat(target); st.Mode().Perm() != 0o644 {
		t.Errorf("symlink target changed: %04o", st.Mode().Perm())
	}
	if left := Scan([]Target{{Path: conf, Tree: true}, {Path: pass}}); len(left) != 1 || left[0].Skip == "" {
		t.Errorf("after fix: %+v", left)
	}
}
