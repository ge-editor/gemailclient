package gemail

import (
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// docs/keys.md のどの窓でも使えるコマンドの表が、登録するコマンドと同じ。
func TestCommandsDoc(t *testing.T) {
	if len(globalCmds) == 0 {
		registerCommands()
	}
	leaftest.CheckCommandsDoc(t, "global", globalCmds)
}
