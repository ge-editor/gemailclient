package account

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

const composeTOML = `
[compose]
cc = ["上司 <boss@home.arpa>"]
bcc = ["log@home.arpa"]
priority = "high"
read_receipt = true
signature = "A"

[[signature]]
name = "A"
text = """
山田
"""
[[signature]]
name = "B"
file = "FILE"

[[account]]
id = "a"
[account.imap]
server = "imap.home.arpa:993"

[[account]]
id = "b"
[account.imap]
server = "imap.home.arpa:993"
[account.compose]
cc = []
priority = "none"
read_receipt = false
signature = "B"
`

func loadText(t *testing.T, s string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "accounts.toml")
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(p)
}

func TestComposeDefaults(t *testing.T) {
	file := filepath.Join(t.TempDir(), "sig.txt")
	c, err := loadText(t, strings.Replace(composeTOML, "FILE", file, 1))
	if err != nil {
		t.Fatal(err)
	}
	log := []mailcore.Address{{Address: "log@home.arpa"}}
	want := map[mailcore.AccountID]mailcore.ComposeDefaults{
		"a": {Cc: []mailcore.Address{{Name: "上司", Address: "boss@home.arpa"}}, Bcc: log, Importance: "high", ReadReceipt: true, Signature: "A"},
		"b": {Bcc: log, Signature: "B"},
	}
	if got := c.ComposeDefaults(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	sigs := c.SignatureList()
	if s, err := sigs[0].Text(); err != nil || s != "山田\n" {
		t.Errorf("%q %v", s, err)
	}
	// ファイルは使うたびに読む：無くても設定は読め、作れば使える
	if _, err := sigs[1].Text(); err == nil {
		t.Error("a missing file was accepted")
	}
	os.WriteFile(file, []byte("B の署名\n"), 0600)
	if s, err := sigs[1].Text(); err != nil || s != "B の署名\n" {
		t.Errorf("%q %v", s, err)
	}
	os.WriteFile(file, []byte{0x82, 0xa0}, 0600)
	if _, err := sigs[1].Text(); err == nil {
		t.Error("a non-UTF-8 file was accepted")
	}

	// 読み直し：作り直しは要らない
	cur, _ := loadText(t, strings.Replace(strings.Replace(composeTOML, "FILE", file, 1), "read_receipt = false", "", 1))
	if ch := Compare(c, cur); ch.Core || len(ch.SMTP) > 0 || !ch.Other {
		t.Errorf("changes %+v", ch)
	}
	if ch := Compare(c, c); !ch.None() {
		t.Errorf("changes %+v", ch)
	}
}

func TestComposeErrors(t *testing.T) {
	for _, r := range [][3]string{
		{`"high"`, `"urgent"`, "priority"},
		{`"log@home.arpa"`, `"log"`, "bcc"},
		{`signature = "B"`, `signature = "C"`, `account b: compose: signature: there is no`},
		{`name = "B"`, `name = "A"`, "duplicate"},
		{`file = "FILE"`, `file = "x.txt"`, "absolute"},
		{`file = "FILE"`, ``, "exactly one"},
	} {
		s := strings.Replace(composeTOML, r[0], r[1], 1)
		if _, err := loadText(t, strings.Replace(s, "FILE", "/x", 1)); err == nil || !strings.Contains(err.Error(), r[2]) {
			t.Errorf("%s: %v", r[1], err)
		}
	}
}

// 署名の signature は id を指し、name は見せるだけ（id が無ければ name が id になる）。
func TestSignatureID(t *testing.T) {
	s := strings.Replace(composeTOML, "FILE", "/x", 1)
	c, err := loadText(t, strings.Replace(s, `name = "B"`, "id = \"B\"\nname = \"A\"", 1)) // 同じ表示名でもよい
	if err != nil {
		t.Fatal(err)
	}
	if l := c.SignatureList(); l[0].ID != "A" || l[0].Name != "A" || l[1].ID != "B" || l[1].Name != "A" {
		t.Errorf("%+v", l)
	}
	if d := c.ComposeDefaults()["b"]; d.Signature != "B" {
		t.Errorf("%+v", d)
	}
	if c, err = loadText(t, strings.Replace(s, `name = "B"`, `id = "B"`, 1)); err != nil || c.SignatureList()[1].Name != "B" {
		t.Errorf("id only: %v", err)
	}
	// id があれば、name では指せない
	if _, err := loadText(t, strings.Replace(s, `name = "B"`, "id = \"x\"\nname = \"B\"", 1)); err == nil || !strings.Contains(err.Error(), "with id") {
		t.Errorf("signature matched a name: %v", err)
	}
}

func TestTextTemplates(t *testing.T) {
	file := filepath.Join(t.TempDir(), "t.txt")
	good := "[[template]]\nname = \" A \"\nsubject = \" 件名 \"\ntext = \"\"\"\n様\n\"\"\"\n[[template]]\nname = \"B\"\nfile = \"" + file + "\"\n"
	c, err := loadText(t, composeTOML2(good))
	if err != nil {
		t.Fatal(err)
	}
	l := c.TemplateList()
	if len(l) != 2 || l[0].Name != "A" || l[0].Subject != "件名" || l[1].Subject != "" {
		t.Fatalf("%+v", l)
	}
	if s, err := l[0].Text(); err != nil || s != "様\n" {
		t.Errorf("%q %v", s, err)
	}
	if _, err := l[1].Text(); err == nil || !strings.Contains(err.Error(), `template "B"`) {
		t.Errorf("missing file: %v", err)
	}
	os.WriteFile(file, []byte("x\n"), 0600)
	if s, err := l[1].Text(); err != nil || s != "x\n" {
		t.Errorf("%q %v", s, err)
	}
	old, err := loadText(t, composeTOML2(""))
	if err != nil {
		t.Fatal(err)
	}
	if ch := Compare(old, c); !ch.Other || ch.Core {
		t.Errorf("changes %+v", ch)
	}
	if _, err := loadText(t, composeTOML2(strings.Replace(good, `name = "B"`, `name = "A"`, 1))); err != nil {
		t.Errorf("two templates with the same name: %v", err) // name は見せるだけ
	}
	for _, r := range [][3]string{
		{`subject = " 件名 "`, `subject = "a\nBcc: x@y.jp"`, "one line"},
		{`name = " A "`, ``, "name is required"},
		{`file = "` + file + `"`, ``, "exactly one"},
	} {
		if _, err := loadText(t, composeTOML2(strings.Replace(good, r[0], r[1], 1))); err == nil || !strings.Contains(err.Error(), "template") || !strings.Contains(err.Error(), r[2]) {
			t.Errorf("%s: %v", r[1], err)
		}
	}
}

// composeTOML2 は composeTOML に s を足したもの。
func composeTOML2(s string) string { return strings.Replace(composeTOML, "FILE", "/x", 1) + s }
