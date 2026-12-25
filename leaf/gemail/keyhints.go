package gemail

import (
	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// registerKeyHintCommand は ESC x mail-key-hints（キー案内行の表示の切り替え）を登録する。
func registerKeyHintCommand() {
	addGlobal(ui.Command{N: "mail-key-hints", D: "gemail.cmd.keyhints",
		Run: func([]string) error {
			on := !ui.KeyHintsShown()
			ui.SetKeyHints(on)
			if on {
				ui.Echo(i18n.T("gemail.keyhints.on"))
			} else {
				ui.Echo(i18n.T("gemail.keyhints.off"))
			}
			return nil
		}})
}
