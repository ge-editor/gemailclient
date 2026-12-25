package leaftest

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// CheckKeyDefs は窓のキーの表を確かめる：動作のある項目のキーをすべて割り当て（ui.BindDefs、
// letters が false なら ui.BindKeys）、どのキーを押してもその項目の動作が呼ばれること（書き方の誤りや、
// 同じキーを別の項目が奪っていないこと）。案内行に出す項目（Hint）に動作があることも。
func CheckKeyDefs(defs []ui.KeyDef, letters bool) error {
	hit := -1
	test := make([]ui.KeyDef, len(defs))
	for i, d := range defs {
		test[i] = d
		if d.Fn != nil {
			i := i
			test[i].Fn = func() { hit = i }
		}
	}
	old := len(ui.KeyErrors)
	km := keychord.NewRootNode()
	lt := map[string]func(){}
	if letters {
		lt = ui.BindDefs(km, test)
	} else {
		ui.BindKeys(km, test)
	}
	if errs := ui.KeyErrors[old:]; len(errs) > 0 {
		ui.KeyErrors = ui.KeyErrors[:old]
		return fmt.Errorf("bind errors: %v", errs)
	}
	for i, d := range defs {
		if d.Hint && d.Fn == nil {
			return fmt.Errorf("hint %q has no action", d.Label)
		}
		if d.Fn == nil {
			continue
		}
		for _, k := range d.Keys {
			hit = -1
			if letters && ui.IsLetter(k) {
				s := k
				if s == "Space" {
					s = " "
				}
				if f := lt[s]; f != nil {
					f()
				}
			} else {
				steps := strings.Fields(k)
				if k == "Space" {
					steps = []string{" "}
				}
				km.Reset()
				for _, st := range steps {
					dk, err := keychord.Decode(st)
					if err != nil {
						return fmt.Errorf("%q: %v", k, err)
					}
					km.Dispatch(*tcell.NewEventKey(dk.Key, dk.Str, dk.Mod))
				}
			}
			if hit != i {
				return fmt.Errorf("key %q of %q runs item %d, want %d", k, d.Label, hit, i)
			}
		}
	}
	return nil
}
