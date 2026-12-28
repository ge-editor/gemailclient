package rules

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// contrib/config の rules.toml の雛形：そのままでは規則なし、例のコメントを外すと 4 つの規則として読めて当たる。
func TestTemplates(t *testing.T) {
	code := regexp.MustCompile(`^# (\[|\[\[|[a-z_]+ = )`)
	for _, lang := range []string{"ja", "en"} {
		path := "../contrib/config/rules.toml." + lang
		r, err := Load(path)
		if err != nil || r.Len() != 0 {
			t.Fatalf("%s as is: %v rules, %v", path, r.Len(), err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range strings.Split(string(b), "\n") {
			if code.MatchString(l) {
				l = strings.TrimPrefix(l, "# ")
			}
			out = append(out, l)
		}
		r, err = Parse(strings.Join(out, "\n"))
		if err != nil {
			t.Fatalf("%s uncommented: %v", path, err)
		}
		if r.Len() != 4 {
			t.Fatalf("%s: %d rules", path, r.Len())
		}
		dom := map[string]string{"ja": "example.jp", "en": "example.com"}[lang]
		subj := map[string]string{"ja": "12 月の請求", "en": "your invoice"}[lang]
		a := r.Apply(Message{Account: "home", From: []Address{{Address: "x@billing." + dom}}, Subject: subj})
		if a.Move == "" || a.Seen == nil || !*a.Seen || len(a.Keywords) != 1 {
			t.Errorf("%s: example 1: %+v", path, a)
		}
		a = r.Apply(Message{Account: "work", Subject: "hi", Header: func(n string) []string {
			if strings.EqualFold(n, "list-id") {
				return []string{"Dev <dev.lists." + dom + ">"}
			}
			return nil
		}})
		if a.Move != "ML/dev" {
			t.Errorf("%s: example 2: %+v", path, a)
		}
		a = r.Apply(Message{Account: "work", Cc: []Address{{Address: "boss@" + dom}}})
		if a.Flagged == nil || a.Move != "" {
			t.Errorf("%s: example 3: %+v", path, a)
		}
		for text, want := range map[string]bool{map[string]string{"ja": "配信停止はこちら", "en": "Unsubscribe here"}[lang]: true, "x": false} {
			a = r.Apply(Message{Account: "work", From: []Address{{Address: "a@news." + dom}}, Body: func() []string { return []string{text} }})
			if (a.Move != "") != want {
				t.Errorf("%s: example 4: %q: %+v", path, text, a)
			}
		}
	}
}
