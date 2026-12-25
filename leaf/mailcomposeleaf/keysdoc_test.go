package mailcomposeleaf

import (
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// docs/keys.md の一覧が窓の定義と同じ。
func TestKeysDoc(t *testing.T) {
	_, _, _, l := setup(t)
	leaftest.CheckKeysDoc(t, "compose", "compose.window", l.defs, l.commands())
}
