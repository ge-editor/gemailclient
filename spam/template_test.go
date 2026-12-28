package spam

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// contrib/config の spam.toml の雛形：そのままで読めて既定値と同じ、全部のキーがあり、省略できるキーの
// 値も読める。docs/spam.md・spam.ja.md の表にも全部のキーがある。
func TestTemplates(t *testing.T) {
	var keys []string
	for i := range reflect.TypeFor[Config]().NumField() {
		keys = append(keys, reflect.TypeFor[Config]().Field(i).Tag.Get("toml"))
	}
	for _, lang := range []string{"ja", "en"} {
		path := "../contrib/config/spam.toml." + lang
		if c, err := LoadConfig(path); err != nil || c != defaults() {
			t.Errorf("%s: %+v %v", path, c, err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		full := regexp.MustCompile(`(?m)^# ([a-z_]+ = )`).ReplaceAllString(string(b), "$1")
		p := t.TempDir() + "/spam.toml"
		if err := os.WriteFile(p, []byte(full), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := LoadConfig(p)
		if err != nil {
			t.Errorf("%s uncommented: %v", path, err)
		}
		c.Contacts, c.AuthServer, c.DB = "", "", ""
		if c != defaults() {
			t.Errorf("%s: the shown defaults differ: %+v", path, c)
		}
		doc, err := os.ReadFile(map[string]string{"ja": "../docs/spam.ja.md", "en": "../docs/spam.md"}[lang])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if !regexp.MustCompile(`(?m)^` + k + ` = `).MatchString(full) {
				t.Errorf("%s: no key %s", path, k)
			}
			if !strings.Contains(string(doc), "\n| `"+k+"` |") {
				t.Errorf("docs/spam (%s): no key %s", lang, k)
			}
		}
	}
}
