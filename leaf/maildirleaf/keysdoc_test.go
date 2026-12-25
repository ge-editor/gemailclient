package maildirleaf

import (
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// docs/keys.md の一覧が窓の定義と同じ。
func TestKeysDoc(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	leaftest.CheckKeysDoc(t, "dir", "dir.window", l.defs, l.Commands())
}
