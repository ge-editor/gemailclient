package account

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ge-editor/gemailclient/permcheck"
)

func TestPermTargetsState(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf", "accounts.toml")
	st := filepath.Join(dir, "state")
	os.MkdirAll(filepath.Join(st, "preview", "1"), 0o700)
	os.MkdirAll(filepath.Dir(conf), 0o700)
	os.WriteFile(conf, nil, 0o600)
	os.WriteFile(filepath.Join(st, "preview", "1", "本文.eml"), nil, 0o444)
	os.WriteFile(filepath.Join(st, "excommand_history.json"), nil, 0o600)
	os.Chmod(filepath.Join(st, "excommand_history.json"), 0o644)
	for _, f := range []string{"state.json", "search_history.json"} {
		os.WriteFile(filepath.Join(st, f), nil, 0o600)
		os.Chmod(filepath.Join(st, f), 0o644)
	}
	os.WriteFile(filepath.Join(st, "gemail.log"), nil, 0o600)
	os.Chmod(filepath.Join(st, "gemail.log"), 0o644)
	os.Chmod(st, 0o700)
	pw := filepath.Join(dir, "smtp.pass")
	os.WriteFile(pw, nil, 0o600)
	os.Chmod(pw, 0o644)
	c := &Config{Accounts: []Account{{IMAP: Server{PasswordFile: filepath.Join(dir, "conf", "x.pass")}, SMTP: &Server{PasswordFile: pw}}}}
	var got []string
	for _, it := range permcheck.Scan(c.PermTargets(conf, st, filepath.Join(dir, "none"))) {
		got = append(got, it.Path)
	}
	if len(got) != 2 || got[0] != pw || got[1] != filepath.Join(st, "gemail.log") {
		t.Errorf("got %q", got)
	}
}
