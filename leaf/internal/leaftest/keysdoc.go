package leaftest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/excommand"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// UpdateDocsEnv が 1 なら CheckKeysDoc・CheckCommandsDoc は docs のキー一覧を書き直す（go test -p 1 ./... で）。
const UpdateDocsEnv = "GEMAIL_UPDATE_DOCS"

// CheckKeysDoc は、窓 id の全キーの一覧（? で出るものと同じ）とその窓の ESC x のコマンドが、
// docs/keys.md（日本語）と docs/keys.en.md（英語）の <!-- keys:id --> と <!-- /keys:id --> の間と
// 同じかを確かめる。GEMAIL_UPDATE_DOCS=1 なら書き直す。テストはリポジトリの leaf/<パッケージ> で動く前提。
func CheckKeysDoc(t *testing.T, id, titleKey string, defs []ui.KeyDef, cmds []excommand.ExCommand) {
	t.Helper()
	checkDoc(t, id, func(lang i18n.Lang) string {
		s := "```text\n" + ui.KeyListText(i18n.T(titleKey), defs) + "```\n"
		if len(cmds) > 0 {
			head := "ESC x のコマンド（この窓で）"
			if lang != i18n.Japanese {
				head = "ESC x commands (in this window)"
			}
			s += "\n" + head + "\n\n" + commandTable(lang, cmds)
		}
		return s
	})
}

// CheckCommandsDoc はどの窓でも使える ESC x のコマンドの表を確かめる（CheckKeysDoc と同じ）。
func CheckCommandsDoc(t *testing.T, id string, cmds []excommand.ExCommand) {
	t.Helper()
	checkDoc(t, id, func(lang i18n.Lang) string { return commandTable(lang, cmds) })
}

func commandTable(lang i18n.Lang, cmds []excommand.ExCommand) string {
	var b strings.Builder
	if lang == i18n.Japanese {
		b.WriteString("| コマンド | 内容 |\n|---|---|\n")
	} else {
		b.WriteString("| Command | What it does |\n|---|---|\n")
	}
	for _, c := range cmds {
		fmt.Fprintf(&b, "| `%s` | %s |\n", c.Name(), strings.ReplaceAll(c.Description(), "|", `\|`))
	}
	return b.String()
}

func checkDoc(t *testing.T, id string, render func(i18n.Lang) string) {
	t.Helper()
	prev := i18n.Current()
	defer i18n.SetLang(prev)
	for _, lang := range []i18n.Lang{i18n.Japanese, i18n.English} {
		i18n.SetLang(lang)
		name := "keys.md"
		if lang != i18n.Japanese {
			name = "keys." + string(lang) + ".md"
		}
		path := filepath.Join("..", "..", "docs", name)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		begin, end := fmt.Sprintf("<!-- keys:%s -->\n", id), fmt.Sprintf("<!-- /keys:%s -->", id)
		i, j := strings.Index(string(b), begin), strings.Index(string(b), end)
		if i < 0 || j < i {
			t.Fatalf("%s: no %q block", path, id)
		}
		want := render(lang)
		got := string(b[i+len(begin) : j])
		if got == want {
			continue
		}
		if os.Getenv(UpdateDocsEnv) == "1" {
			nb := string(b[:i+len(begin)]) + want + string(b[j:])
			if err := os.WriteFile(path, []byte(nb), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Errorf("%s: the list of %s is out of date; run: (cd leaf && %s=1 go test -p 1 ./...)\n--- got\n%s--- want\n%s", path, id, UpdateDocsEnv, got, want)
	}
}
