package mailpreviewleaf

import (
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// docs/keys.md の一覧が窓の定義と同じ。
func TestKeysDoc(t *testing.T) {
	e, _, _ := setup(t)
	l := newLeaf(t, e)
	leaftest.CheckKeysDoc(t, "preview", "preview.window", l.defs, l.commands())
}
