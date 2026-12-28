package rules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const relocateSrc = "\ufeff# 手書きの説明 move = \"仕事/請求\"\r\n" + `
[[rule]]
name = "請求 [[rule]] # move"        # 印
account = "home"
[rule.if]
subject = ["請求", 'a"]', """
[[rule]]
then.move = "仕事/請求" \\""" ,   # 配列の中
]
[[rule.if.header]]
name = "X"
[rule.then]   # 動作
  move   =  '仕事/請求'   # 行き先
seen = true

[[rule]]
account = ["home", "home2"]
if = { subject = ["b"], header = [{ name = "Y", value = "}" }] }
then = { flagged = true, "move" = "/仕事/請求/2026年/", keywords = ["$k"] }
# [[rule]]
# move = "仕事/請求"

[[rule]]
account = "home"
if.subject = ["c"]
then . move = "仕事/請求書"
[[rule]]
account = "*"
if.subject = ["d"]
then.move = "仕事/請求"
[[rule]]
account = ["home", "work"]
if.subject = ["e"]
then.move = "仕事/請求"
[[rule]]
account = "work"
if.subject = ["f"]
then.move = "仕事/請求"
[[rule]]
account = "home"
if.subject = ["g"]
then.seen = true`

// 移したメールボックスとその下を指す移動先だけを書き換え、ほかは 1 文字も変えない。
func TestRelocate(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(p, []byte(relocateSrc), 0o640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.toml")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	from, to := []string{"仕事", "請求"}, []string{"保管", `a"b\c`, "請求"}
	res, err := Relocate(link, []string{"home", "home2"}, from, to)
	if err != nil || res != (Relocated{Changed: 2, Shared: 2}) {
		t.Fatalf("%+v %v", res, err)
	}
	want := strings.Replace(relocateSrc, `'仕事/請求'   # 行き先`, `"保管/a\"b\\c/請求"   # 行き先`, 1)
	want = strings.Replace(want, `"/仕事/請求/2026年/"`, `"保管/a\"b\\c/請求/2026年"`, 1)
	if got := read(p); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if read(p+BackupSuffix) != relocateSrc {
		t.Error("backup differs")
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", fi.Mode())
	}
	if l, _ := os.ReadDir(filepath.Dir(p)); len(l) != 2 {
		t.Errorf("files left: %v", l)
	}
	// 戻す移動で、意味は元どおり
	if _, err := Relocate(p, []string{"home", "home2"}, to, from); err != nil {
		t.Fatal(err)
	}
	r, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := []string{r.list[0].then.Move, r.list[1].then.Move}; !reflect.DeepEqual(got, []string{"仕事/請求", "仕事/請求/2026年"}) {
		t.Errorf("moved back: %q", got)
	}
}

// 書けないときは、エラーにしてファイルを変えない。
func TestRelocateRefuses(t *testing.T) {
	for name, c := range map[string]struct{ src, to string }{
		"broken file":      {"[[rule]]\nbroken = \n", "B"},
		"no account":       {"[[rule]]\nif.subject=[\"a\"]\nthen.move=\"A\"\n", "B"},
		"slash in name":    {"[[rule]]\naccount=\"home\"\nif.subject=[\"a\"]\nthen.move=\"A\"\n", "B/C"},
		"array of tables ": {"rule = [{account=\"home\", if={subject=[\"a\"]}, then={move=\"A\"}}]\n", "B"},
	} {
		p := filepath.Join(t.TempDir(), FileName)
		if err := os.WriteFile(p, []byte(c.src), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := Relocate(p, []string{"home"}, []string{"A"}, []string{c.to})
		if err == nil || res.Changed != 0 {
			t.Errorf("%s: %+v %v", name, res, err)
		}
		if b, _ := os.ReadFile(p); string(b) != c.src {
			t.Errorf("%s: the file was changed", name)
		}
	}
	missing := filepath.Join(t.TempDir(), FileName)
	if res, err := Relocate(missing, []string{"home"}, []string{"A"}, []string{"B"}); err != nil || res != (Relocated{}) {
		t.Errorf("no file: %+v %v", res, err)
	}
}
