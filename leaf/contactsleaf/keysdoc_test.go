package contactsleaf

import (
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// docs/keys.md の一覧が窓の定義と同じ。
func TestKeysDoc(t *testing.T) {
	_, _, l := setup(t)
	leaftest.CheckKeysDoc(t, "contacts", "contacts.window", l.defs, l.Commands())
}
