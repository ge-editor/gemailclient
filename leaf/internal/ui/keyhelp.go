package ui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
)

// KeyDef は窓のキー 1 つ分の定義。割り当て（BindDefs）・キー案内行（Hints）・全キーの一覧（KeyListText）を
// すべてこの表から作るので、案内とキー割り当てが食い違わない。
type KeyDef struct {
	// Keys は割り当てるキー（keychord の書き方、続けて押すキーは空白区切り：「Ctrl+C Ctrl+F」）。
	// 1 文字（「m」「!」）は文字キー、「Space」は空白。先頭が案内に出す代表のキー。
	Keys []string
	// Label は動作の短い説明（案内行と一覧に出す）。
	Label string
	// Hint なら案内行に出す（表の順が優先度。入らない分は省く）。
	Hint bool
	// Group は全キーの一覧の見出し（空なら前と同じ）。
	Group string
	// Gap なら全キーの一覧でこの行の前を 1 行あける（見出しの中の区切り）。
	Gap bool
	// Fn は動作。nil なら説明だけ（editorleaf の既存のキーなど、割り当ては別にあるもの）。
	Fn func()
}

// keySpec は Keys の 1 つを keychord に渡す形にする。
func keySpec(s string) []string {
	if s == "Space" {
		return []string{" "}
	}
	return strings.Fields(s)
}

// IsLetter は修飾キーなしの 1 文字のキー（窓の OnText で受けるもの）なら true。
func IsLetter(s string) bool {
	return s == "Space" || utf8.RuneCountInString(s) == 1
}

// BindDefs は defs を割り当てる。文字キー（IsLetter）は keychord ではなく返す表に入れる
// （窓の OnText から LetterFunc で呼ぶ：絞り込みの入力中は文字として入るようにするため）。
func BindDefs(km *keychord.RootNode, defs []KeyDef) map[string]func() {
	letters := map[string]func(){}
	for _, d := range defs {
		if d.Fn == nil {
			continue
		}
		for _, k := range d.Keys {
			if IsLetter(k) {
				if k == "Space" {
					k = " "
				}
				letters[k] = d.Fn
				continue
			}
			Bind(km, keySpec(k)...)(d.Fn)
		}
	}
	return letters
}

// BindKeys は defs をすべて keychord に割り当てる（文字キーも。エディタの窓用）。
func BindKeys(km *keychord.RootNode, defs []KeyDef) {
	for _, d := range defs {
		if d.Fn == nil {
			continue
		}
		for _, k := range d.Keys {
			Bind(km, keySpec(k)...)(d.Fn)
		}
	}
}

// BoundKeys は defs のうち、窓が割り当てるキー（説明だけの項目は除く）。
func BoundKeys(defs []KeyDef) []string {
	var keys []string
	for _, d := range defs {
		if d.Fn != nil {
			keys = append(keys, d.Keys...)
		}
	}
	return keys
}

// LetterFunc は BindDefs の文字キーの表を OnText に使える形にする（割り当てのない文字は捨てる）。
func LetterFunc(letters map[string]func()) func(string) {
	return func(s string) {
		if f := letters[s]; f != nil {
			f()
		}
	}
}

// KeyName は keychord の書き方を ge の表記にする（「Ctrl+C Ctrl+F」→「C-c C-f」、「Alt+m」→「M-m」）。
func KeyName(s string) string {
	if s == "Space" || s == " " {
		return "Space"
	}
	parts := strings.Fields(s)
	for i, p := range parts {
		switch {
		case strings.HasPrefix(p, "Ctrl+") && utf8.RuneCountInString(p) == 6:
			parts[i] = "C-" + strings.ToLower(p[5:])
		case strings.HasPrefix(p, "Ctrl+"):
			parts[i] = "C-" + p[5:]
		case strings.HasPrefix(p, "Alt+"):
			parts[i] = "M-" + p[4:]
		case p == "Esc":
			parts[i] = "ESC"
		}
	}
	return strings.Join(parts, " ")
}

// Hint は案内行の 1 項目。
type Hint struct {
	Key, Label string
}

// Hints は defs のうち案内に出すものを順に返す。
func Hints(defs []KeyDef) []Hint {
	var hs []Hint
	for _, d := range defs {
		if d.Hint && len(d.Keys) > 0 {
			hs = append(hs, Hint{Key: KeyName(d.Keys[0]), Label: i18n.T(d.Label)})
		}
	}
	return hs
}

// FilterHints は絞り込みの入力中の案内（窓に共通）。
func FilterHints() []Hint {
	return []Hint{
		{Key: "Enter/C-g", Label: i18n.T("ui.hint.filter.back")},
		{Key: "BS", Label: i18n.T("ui.hint.filter.bs")},
		{Key: "↑↓", Label: i18n.T("ui.hint.filter.select")},
		{Key: "C-u", Label: i18n.T("ui.hint.filter.clear")},
	}
}

// ---- 表示するかどうか ----

var keyHints atomic.Bool

func init() { keyHints.Store(true) }

// KeyHintsShown はキー案内行を出すなら true（既定 true。accounts.toml の [ui] key_hints と
// ESC x mail-key-hints で変える）。
func KeyHintsShown() bool { return keyHints.Load() }

// SetKeyHints はキー案内行を出すかどうかを変えて、描き直させる。
func SetKeyHints(on bool) {
	keyHints.Store(on)
	Wake()
}

// ---- 描画 ----

const hintSep = "  "

// FitHints は幅 w に入るだけの項目を返す。最後の項目（全キーの一覧のキー）は必ず残し、前から
// 入るだけ並べる（表の順が優先度）。
func FitHints(hs []Hint, w int) []Hint {
	if len(hs) == 0 {
		return nil
	}
	width := func(h Hint) int { return Width(h.Key) + 1 + Width(h.Label) }
	last := hs[len(hs)-1]
	used := 1 + width(last) // 頭の空白 1 桁
	var out []Hint
	for _, h := range hs[:len(hs)-1] {
		n := width(h) + Width(hintSep)
		if used+n > w {
			break
		}
		used += n
		out = append(out, h)
	}
	if used > w && len(out) == 0 {
		return nil // 最後の 1 つも入らない
	}
	return append(out, last)
}

// HintText は案内行の文字列（テストと低い窓の表示用）。
func HintText(hs []Hint) string {
	parts := make([]string, len(hs))
	for i, h := range hs {
		parts[i] = h.Key + " " + h.Label
	}
	return " " + strings.Join(parts, hintSep)
}

var (
	styleHintRow = StyleNormal.Background(tcell.NewRGBColor(45, 45, 48))
	styleHintKey = styleHintRow.Foreground(tcell.NewRGBColor(86, 156, 214)).Bold(true)
	styleHintLbl = styleHintRow.Foreground(tcell.NewRGBColor(190, 190, 190))
)

// HintRow は y 行目にキー案内行を描く：「 Enter 表示  Space 印  m 移動 …  ? 全キー」。
// キーは強調し、幅に入らない項目は省く。
func (p Painter) HintRow(y int, hs []Hint) {
	p.Line(y, 0, "", styleHintRow)
	x := 1
	for i, h := range FitHints(hs, p.Area.Width) {
		if i > 0 {
			x = p.Text(y, x, hintSep, styleHintRow)
		}
		x = p.Text(y, x, h.Key, styleHintKey)
		x = p.Text(y, x, " "+h.Label, styleHintLbl)
	}
}

// KeyListText は全キーの一覧のテキスト（docs/keys.md に載せ、テストで比べる。? はミニバッファの KeyListItems）。
func KeyListText(title string, defs []KeyDef) string {
	var b strings.Builder
	b.WriteString(i18n.T("ui.keys.title", "title", title) + "\n")
	kw := keyColumnMin
	for _, d := range defs {
		kw = max(kw, Width(keysText(d.Keys)))
	}
	for _, d := range defs {
		if d.Group != "" {
			b.WriteString("\n" + i18n.T("ui.keys.group", "group", i18n.T(d.Group)) + "\n")
		} else if d.Gap {
			b.WriteString("\n")
		}
		k := keysText(d.Keys)
		fmt.Fprintf(&b, "  %s%s  %s\n", k, strings.Repeat(" ", kw-Width(k)), i18n.T(d.Label))
	}
	return b.String()
}

// keyColumnMin は全キーの一覧のキーの列の最小の幅（窓ごとに説明の位置が大きく変わらないように）。
const keyColumnMin = 20

func keysText(keys []string) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = KeyName(k)
	}
	return strings.Join(names, " / ")
}

// KeyListItems は全キーの一覧の行（ミニバッファの絞り込みとポップアップで選ぶ形。ge の
// lsp-document-symbols などと同じ）。見出しは選べない行。filter の語（空白区切り）が全部、キー・説明・
// 見出しのどこかに含まれる行だけを残す（大文字・小文字を区別しない）。合う行の無い見出しは出さない。
// 行の Value は KeyDef。
func KeyListItems(defs []KeyDef, filter string) []PickItem {
	words := strings.Fields(strings.ToLower(filter))
	kw := keyColumnMin
	for _, d := range defs {
		kw = max(kw, Width(keysText(d.Keys)))
	}
	var items []PickItem
	group, groupShown := "", false
	for _, d := range defs {
		if d.Group != "" {
			group, groupShown = i18n.T(d.Group), false
		}
		k, label := keysText(d.Keys), i18n.T(d.Label)
		hay := strings.ToLower(k + " " + label + " " + group)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if group != "" && !groupShown {
			items = append(items, PickItem{Label: i18n.T("ui.keys.group", "group", group), Disabled: i18n.T("ui.keys.heading")})
			groupShown = true
		}
		items = append(items, PickItem{Label: "  " + Pad(k, kw) + "  " + label, Value: d})
	}
	return items
}

// ShowKeys は全キーの一覧をミニバッファとポップアップに出す。文字を打つと絞り込み、↑↓ で動かし、
// Enter でそのキーの動作を実行する（説明だけのキーは実行せずキーを案内する）。C-g で閉じる。
func ShowKeys(title string, defs []KeyDef) {
	n := 0
	for _, d := range defs {
		if len(d.Keys) > 0 {
			n++
		}
	}
	Pick.Pick(PickRequest{
		Prompt: i18n.T("ui.keys.prompt", "title", title, "count", n),
		Items:  func(f string) []PickItem { return KeyListItems(defs, f) },
		Done: func(it PickItem) {
			d, ok := it.Value.(KeyDef)
			if !ok {
				return
			}
			if d.Fn == nil {
				Echo(i18n.T("ui.keys.press", "key", keysText(d.Keys)))
				return
			}
			d.Fn()
		},
	})
}
