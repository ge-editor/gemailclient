package rules

import (
	"fmt"
	"strings"
	"testing"
)

// body はほかの項目と同じ 1 つの条件：match = "all" なら全部、"any" ならどれか 1 つ、unless はどれか 1 つ。
// 件名・ヘッダ・本文の合う・合わないの全部の組み合わせを、定義どおりに計算したものと比べる。
func TestBodyMatch(t *testing.T) {
	cond := func(table string, on [3]bool) string {
		s := "[rule." + table + "]\n"
		if on[0] {
			s += "subject = [\"SUBJ\"]\n"
		}
		if on[2] {
			s += "body = [\"BODY\", \"never\"]\n"
		}
		if on[1] {
			s += "[[rule." + table + ".header]]\nname = \"X-H\"\nvalue = \"HEAD\"\n"
		}
		return s
	}
	bits := func(n int) [3]bool { return [3]bool{n&1 != 0, n&2 != 0, n&4 != 0} }
	for _, match := range []string{"all", "any"} {
		for ifs := 1; ifs < 8; ifs++ {
			for unless := range 8 {
				src := "[[rule]]\naccount = \"*\"\nmatch = \"" + match + "\"\n" + cond("if", bits(ifs))
				if unless > 0 {
					src += cond("unless", bits(unless))
				}
				r, err := Parse(src + "[rule.then]\nmove = \"X\"\n")
				if err != nil {
					t.Fatal(err)
				}
				for state := range 8 {
					has := bits(state)
					hit, miss, excluded := 0, 0, false
					for i := range 3 {
						if bits(ifs)[i] {
							if has[i] {
								hit++
							} else {
								miss++
							}
						}
						excluded = excluded || bits(unless)[i] && has[i]
					}
					want := (match == "all" && miss == 0 || match == "any" && hit > 0) && !excluded
					m := Message{Subject: "-", Header: func(string) []string { return nil }}
					if has[0] {
						m.Subject = "a subj"
					}
					if has[1] {
						m.Header = func(string) []string { return []string{"head"} }
					}
					reads := 0
					m.Body = func() []string {
						reads++
						if has[2] {
							return []string{"text", "some body here"}
						}
						return []string{"text"}
					}
					if got := r.Apply(m).Move != ""; got != want {
						t.Errorf("%s if %v unless %v, mail %v: %v, want %v", match, bits(ifs), bits(unless), has, got, want)
					}
					if usesBody := bits(ifs)[2] || bits(unless)[2]; reads > 1 || reads > 0 && !usesBody {
						t.Errorf("read %d times", reads)
					}
				}
			}
		}
	}
}

// 本文は何個の規則が使っても 1 度だけ読み、結果がもう決まっている規則では読まない。
func TestBodyReads(t *testing.T) {
	rule := func(match, body string) string {
		return fmt.Sprintf("[[rule]]\naccount = \"*\"\nmatch = %q\n[rule.if]\nsubject = [\"s\"]\nbody = [%q]\n[rule.then]\nkeywords = [%q]\n", match, body, body)
	}
	for _, tc := range []struct {
		src, subject string
		reads        int
		keywords     string
	}{
		{rule("all", "aa"), "x", 0, ""},
		{rule("any", "aa"), "s", 0, "aa"},
		{rule("all", "aa") + rule("all", "bb") + rule("any", "zz"), "s", 1, "aa bb zz"},
		{rule("any", "aa") + rule("any", "zz"), "x", 1, "aa"},
	} {
		r, err := Parse(tc.src)
		if err != nil {
			t.Fatal(err)
		}
		reads := 0
		a := r.Apply(Message{Subject: tc.subject, Body: func() []string { reads++; return []string{"aa bb"} }})
		if reads != tc.reads || strings.Join(a.Keywords, " ") != tc.keywords {
			t.Errorf("%q: %d reads, %q", tc.src, reads, a.Keywords)
		}
	}
	r, _ := Parse(rule("any", "aa"))
	if r.NeedsHeaders() {
		t.Error("body needs no headers")
	}
	if a := r.Apply(Message{Subject: "x"}); !a.Empty() { // 本文が無い
		t.Errorf("no body: %+v", a)
	}
}

func TestBodyPatterns(t *testing.T) {
	text := "お客様\n\nこのメールの配信\n停止はこちら。\nPlease click\n  Unsubscribe now\n\n合計\n\n金額"
	for v, want := range map[string]bool{
		"配信停止": true, "CLICK UNSUBSCRIBE": true, "clickunsubscribe": false, "合計金額": false, // 空行はつながない
		"re:^please": false, "re:(?m)^please": true, "re:配信停止": false, `re:配信\\s*停止`: true,
		"*配信*こちら*": true, "配信*": false, "お客様*金額": true, "無い": false,
	} {
		r, err := Parse("[[rule]]\naccount = \"*\"\n[rule.if]\nbody = [\"" + v + "\"]\n[rule.then]\nseen = true\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := !r.Apply(Message{Body: func() []string { return []string{"other", text} }}).Empty(); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
}
