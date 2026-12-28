package rules

import (
	"bufio"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
)

const sample = `
[[rule]]
name = "請求書"
account = "home"
stop = true
[rule.if]
from = ["*@billing.home.arpa"]
[rule.unless]
subject = ["re:^(re|fwd):"]
[rule.then]
move = "/仕事/請求/"
seen = false
keywords = ["$billing"]

[[rule]]
account = "*"
name = "メーリングリスト"
[[rule.if.header]]
name = "List-Id"
value = "*<dev.lists.home.arpa>"
[rule.then]
move = "ML/dev"
seen = true

[[rule]]
account = "*"
name = "重要"
match = "any"
[rule.if]
subject = ["至急", "urgent"]
to_or_cc = ["boss"]
[rule.then]
flagged = true
keywords = ["$important", "$billing"]
`

func msg(from, subject string, hdr map[string]string) Message {
	m := Message{Account: "home", Subject: subject, To: []Address{{Address: "me@home.arpa"}}}
	if from != "" {
		m.From = []Address{{Name: "差出人", Address: from}}
	}
	m.Header = func(name string) []string {
		for k, v := range hdr {
			if strings.EqualFold(k, name) {
				return []string{v}
			}
		}
		return nil
	}
	return m
}

func TestApply(t *testing.T) {
	r, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if r.Len() != 3 {
		t.Fatalf("len %d", r.Len())
	}
	f, tr := false, true
	cases := []struct {
		name string
		m    Message
		want Actions
	}{
		{"billing (stop)", msg("Invoice@Billing.home.arpa", "12 月の請求 至急", nil),
			Actions{Move: "仕事/請求", Seen: &f, Keywords: []string{"$billing"}, Matched: []string{"請求書"}}},
		{"unless: reply is not moved", msg("x@billing.home.arpa", "Re: 12 月の請求", nil), Actions{}},
		{"list + important (any; keywords merged)", msg("a@home.arpa", "URGENT: build", map[string]string{"list-id": "Dev <dev.lists.home.arpa>"}),
			Actions{Move: "ML/dev", Seen: &tr, Flagged: &tr, Keywords: []string{"$important", "$billing"}, Matched: []string{"メーリングリスト", "重要"}}},
		{"to_or_cc on display name", func() Message {
			m := msg("a@home.arpa", "hello", nil)
			m.Cc = []Address{{Name: "Boss", Address: "b@home.arpa"}}
			return m
		}(), Actions{Flagged: &tr, Keywords: []string{"$important", "$billing"}, Matched: []string{"重要"}}},
		{"no match", msg("a@home.arpa", "hello", nil), Actions{}},
	}
	for _, c := range cases {
		got := r.Apply(c.m)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
	// account が違えば請求書の規則は当たらない
	m := msg("x@billing.home.arpa", "請求", nil)
	m.Account = "work"
	if a := r.Apply(m); a.Move != "" {
		t.Errorf("other account: %+v", a)
	}
	var none *Rules
	if a := none.Apply(m); !a.Empty() {
		t.Errorf("nil rules: %+v", a)
	}
}

func TestPatterns(t *testing.T) {
	cases := []struct {
		pat, s string
		want   bool
	}{
		{"請求", "12 月の請求書", true},
		{"INVOICE", "your invoice", true},
		{"*@example.jp", "a@example.jp", true},
		{"*@example.jp", "a@example.jp.evil", false}, // ワイルドカードは値全体
		{"a?c", "ABC", true},
		{"re:^\\[dev\\]", "[DEV] build", true},
		{"re:^\\[dev\\]", "x [dev]", false},
		{"a.b", "axb", false}, // 部分一致では . は文字
	}
	for _, c := range cases {
		ps, err := compilePatterns([]string{c.pat})
		if err != nil {
			t.Fatal(err)
		}
		if got := ps[0].match(c.s); got != c.want {
			t.Errorf("%q ~ %q = %v", c.pat, c.s, got)
		}
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"no account", "[[rule]]\nname=\"x\"\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "rule 1 (x): account is required"},
		{"empty account", "[[rule]]\naccount=\"\"\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "account is required"},
		{"empty account list", "[[rule]]\naccount=[]\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "account is required"},
		{"bad account", "[[rule]]\naccount=1\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "account: must be"},
		{"unknown key", "[[rule]]\naccount = \"*\"\nfoo = 1\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "unknown keys"},
		{"unknown condition", "[[rule]]\naccount = \"*\"\n[rule.if]\nsize=[\"a\"]\n[rule.then]\nseen=true\n", "unknown keys"},
		{"no condition", "[[rule]]\naccount = \"*\"\nname=\"x\"\n[rule.then]\nseen=true\n", "rule 1 (x): no condition"},
		{"no action", "[[rule]]\naccount = \"*\"\n[rule.if]\nfrom=[\"a\"]\n", "no action"},
		{"bad regexp", "[[rule]]\naccount = \"*\"\n[rule.if]\nsubject=[\"re:(\"]\n[rule.then]\nseen=true\n", "bad regular expression"},
		{"bad match", "[[rule]]\naccount = \"*\"\nmatch=\"some\"\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nseen=true\n", "match must be"},
		{"bad keyword", "[[rule]]\naccount = \"*\"\n[rule.if]\nfrom=[\"a\"]\n[rule.then]\nkeywords=[\"a b\"]\n", "not a keyword"},
		{"empty value", "[[rule]]\naccount = \"*\"\n[rule.if]\nfrom=[\"\"]\n[rule.then]\nseen=true\n", "empty value"},
		{"header without name", "[[rule]]\naccount = \"*\"\n[[rule.if.header]]\nvalue=\"x\"\n[rule.then]\nseen=true\n", "bad name"},
		{"header unknown key", "[[rule]]\naccount = \"*\"\n[[rule.if.header]]\nname=\"X\"\nvalu=\"x\"\n[rule.then]\nseen=true\n", "unknown key"},
	} {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", c.name, err, c.want)
		}
	}
}

func TestHeaderPresenceAndString(t *testing.T) {
	r, err := Parse("[[rule]]\naccount = \"*\"\n[[rule.if.header]]\nname=\"List-Unsubscribe\"\n[rule.then]\nmove=\"News\"\n" +
		"[[rule]]\naccount = \"*\"\n[[rule.if.header]]\nname=\"X-Spam\"\nvalue=\"yes\"\n[rule.then]\nmove=\"Junk\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if a := r.Apply(msg("a@b", "s", map[string]string{"List-Unsubscribe": "<mailto:x>"})); a.Move != "News" {
		t.Errorf("presence: %+v", a)
	}
	if a := r.Apply(msg("a@b", "s", map[string]string{"X-Spam": "YES"})); a.Move != "Junk" {
		t.Errorf("string value: %+v", a)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	r, err := Load(filepath.Join(dir, "missing.toml"))
	if err != nil || r.Len() != 0 {
		t.Fatalf("missing file: %v %v", r, err)
	}
	p := filepath.Join(dir, FileName)
	if err := os.WriteFile(p, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(p); err != nil || r.Len() != 3 {
		t.Fatalf("load: %v %v", r.Len(), err)
	}
	if err := os.WriteFile(p, []byte("[[rule]]\naccount = \"*\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil || !strings.HasPrefix(err.Error(), p+": rule 1") {
		t.Errorf("error has no path: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	if got, _ := DefaultPath("work"); got != filepath.Join(dir, "work", FileName) {
		t.Errorf("DefaultPath %q", got)
	}
	if got, _ := DefaultPath(""); got != filepath.Join(dir, "gemail", FileName) {
		t.Errorf("DefaultPath default %q", got)
	}
}

// ISO-2022-JP の件名と表示名、List-Id を生のヘッダから読む。
func TestFromHeader(t *testing.T) {
	raw := "From: =?ISO-2022-JP?B?GyRCOzNFRBsoQg==?= <yamada@billing.home.arpa>\r\n" +
		"To: me@home.arpa, Boss <boss@home.arpa>\r\n" +
		"Subject: =?ISO-2022-JP?B?GyRCQEE1YT1xGyhC?=\r\n" +
		"List-Id: Dev <dev.lists.home.arpa>\r\n\r\n"
	th, err := textproto.ReadHeader(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	m := FromHeader("home", mail.Header{Header: message.Header{Header: th}})
	if m.Subject != "請求書" || len(m.From) != 1 || m.From[0].Name != "山田" || len(m.To) != 2 {
		t.Fatalf("message %+v", m)
	}
	r, _ := Parse(sample)
	a := r.Apply(m)
	if a.Move != "仕事/請求" {
		t.Errorf("actions %+v", a)
	}
	m.Subject = "Re: 請求書"
	m.From = nil
	if a := r.Apply(m); a.Move != "ML/dev" { // From が無くても List-Id の規則は当たる
		t.Errorf("list: %+v", a)
	}
}
