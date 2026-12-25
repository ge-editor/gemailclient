package mailcore

import "testing"

func TestIsExample(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{
		{"example.com", true}, {"smtp.example.jp", true}, {"Imap.Example.ORG.", true}, {"a.example.co.jp", true},
		{"host.test", true}, {"x.example", true}, {"mail.invalid", true},
		{"notexample.ne.jp", false}, {"example.com.evil.jp", false}, {"myexample.com", false},
		{"127.0.0.1", false}, {"::1", false}, {"", false},
	} {
		if got := IsExampleDomain(c.s); got != c.want {
			t.Errorf("IsExampleDomain(%q) = %v", c.s, got)
		}
	}
	if !IsExampleAddress("me@example.jp") || IsExampleAddress("ge@home.arpa") || IsExampleAddress("noat") {
		t.Error("IsExampleAddress")
	}
}
