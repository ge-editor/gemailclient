package account

import (
	"strings"
	"testing"
)

func TestUILanguage(t *testing.T) {
	for lang, ok := range map[string]bool{"": true, "ja": true, "en": true, "ja_JP.UTF-8": true, "fr": false} {
		c := &Config{UI: UI{Language: lang}}
		err := c.Normalize()
		if (err == nil) != ok {
			t.Errorf("%q: %v", lang, err)
		}
		if err != nil && !strings.Contains(err.Error(), "unknown language") {
			t.Errorf("%q: %v", lang, err)
		}
	}
}
