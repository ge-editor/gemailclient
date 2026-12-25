package gemail

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestPathsFromEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEMAIL_CONFIG", filepath.Join(dir, "a.toml"))
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	if got := ConfigPath(); got != filepath.Join(dir, "a.toml") {
		t.Errorf("ConfigPath %s", got)
	}
	if got, err := StateDir(); err != nil || got != filepath.Join(dir, "st") {
		t.Errorf("StateDir %s %v", got, err)
	}
}

func TestLoaderMissingConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEMAIL_CONFIG", filepath.Join(dir, "none.toml"))
	t.Setenv("GEMAIL_STATE_DIR", filepath.Join(dir, "st"))
	env, err := DefaultLoader(context.Background())
	if err == nil {
		env.Close()
		t.Fatal("no error for a missing config")
	}
	if !strings.Contains(err.Error(), "none.toml") {
		t.Errorf("error does not name the file: %v", err)
	}
}
