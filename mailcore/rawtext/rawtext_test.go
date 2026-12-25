package rawtext

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/japanese"
)

func TestTexts(t *testing.T) {
	jis, err := japanese.ISO2022JP.NewEncoder().String("配信停止")
	if err != nil {
		t.Fatal(err)
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for name, tc := range map[string]struct {
		raw  string
		want []string
	}{
		"ISO-2022-JP": {"Subject: 件名\r\nContent-Type: text/plain; charset=ISO-2022-JP\r\n\r\n" + jis + "\r\n", []string{"配信停止"}},
		"html only": {"Content-Type: text/html; charset=utf-8\nContent-Transfer-Encoding: base64\n\n" +
			b64("<head><style>.x{}</style></head><p class=\"tag\">配<b>信</b>停止</p>"), []string{"配信停止"}},
		"both, attachment ignored": {"Content-Type: multipart/mixed; boundary=A\n\n--A\nContent-Type: multipart/alternative; boundary=B\n\n" +
			"--B\nContent-Type: text/plain\n\nplain\n--B\nContent-Type: text/html\n\n<p>rich</p>\n--B--\n" +
			"--A\nContent-Type: text/plain; name=a.txt\nContent-Disposition: attachment\n\nsecret\n--A--\n", []string{"plain", "rich"}},
		"no body": {"Subject: x\n\n", nil},
		"empty":   {"", nil},
	} {
		got, err := Texts(strings.NewReader(tc.raw))
		for i := range got {
			got[i] = strings.TrimSpace(got[i])
		}
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q %v, want %q", name, got, err, tc.want)
		}
	}
	long, _ := Texts(strings.NewReader("Subject: x\n\n" + strings.Repeat("a", Limit) + "tail"))
	if len(long) != 1 || strings.Contains(long[0], "tail") {
		t.Error("read past the limit")
	}
}
