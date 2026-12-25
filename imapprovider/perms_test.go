package imapprovider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/permcheck"
	"github.com/ge-editor/gemailclient/pop3"
)

func TestPermTargets(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf", "imapprovider.toml")
	md := filepath.Join(dir, "Maildir")
	os.MkdirAll(filepath.Join(md, "gemail-pop3"), 0o755)
	os.MkdirAll(filepath.Join(md, ".Sent", "cur"), 0o755)
	os.WriteFile(filepath.Join(md, ".Sent", "cur", "1:2,S"), nil, 0o644) // メールは見ない
	os.WriteFile(filepath.Join(md, "gemail-pop3", "isp.json"), nil, 0o644)
	os.MkdirAll(filepath.Dir(conf), 0o755)
	os.WriteFile(conf, nil, 0o644)
	key := filepath.Join(dir, "key.pem")
	os.WriteFile(key, nil, 0o644)
	pw := filepath.Join(dir, "isp.pass")
	os.WriteFile(pw, nil, 0o644)
	c := &Config{TLS: &TLSConfig{Cert: filepath.Join(dir, "cert.pem"), Key: key}, Users: []User{{Name: "me", Maildir: md}},
		POP3: []POP3{{Account: pop3.Account{PasswordFile: pw}}}}
	var got []string
	for _, it := range permcheck.Scan(c.PermTargets(conf)) {
		got = append(got, strings.TrimPrefix(it.Path, dir+"/")+":"+i18n.T(it.Why))
	}
	want := "Maildir:Maildir Maildir/gemail-pop3:POP3 の対応表 Maildir/gemail-pop3/isp.json:POP3 の対応表 conf:設定のディレクトリ conf/imapprovider.toml:設定 isp.pass:POP3 のパスワード key.pem:TLS の鍵"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}
