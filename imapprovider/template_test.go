package imapprovider

import (
	"path/filepath"
	"testing"

	"github.com/ge-editor/gemailclient/internal/configdoc"
)

// contrib/config/imapprovider.toml.ja・.en が読め、docs/configuration(.en).md と同じく
// Config の全キーを書いている。
func TestTemplates(t *testing.T) {
	want := configdoc.StructKeys(Config{})
	for _, lang := range []string{"ja", "en"} {
		path := filepath.Join("..", "contrib", "config", "imapprovider.toml."+lang)
		c, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if len(c.Users) != 1 || c.Listen != DefaultListen {
			t.Errorf("%s: users %d, listen %q", path, len(c.Users), c.Listen)
		}
		got, err := configdoc.TemplateKeys(path)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := configdoc.Diff(want, got); a != nil || b != nil {
			t.Errorf("%s: missing keys %v, unknown keys %v", path, a, b)
		}
	}
	for _, doc := range []string{"configuration.md", "configuration.en.md"} {
		path := filepath.Join("..", "docs", doc)
		got, err := configdoc.DocKeys(path, "imapprovider.toml")
		if err != nil {
			t.Fatal(err)
		}
		if a, b := configdoc.Diff(want, got); a != nil || b != nil {
			t.Errorf("%s: missing keys %v, unknown keys %v", path, a, b)
		}
	}
}
