package mailpreviewleaf

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// prefixMargin は上限より多めに読む分（上限のすぐ後の改行で切れるように）。
const prefixMargin = 64 << 10

// showText はメモリ上のバッファに出す（テストで差し替える）。
var showText = ui.ShowTextBeside

// cutText は s を limit バイトまでにする（文字の途中では切らず、近くに改行があればそこで切る）。
// 省いたバイト数を返す。
func cutText(s string, limit int64) (string, int) {
	if limit <= 0 || int64(len(s)) <= limit {
		return s, 0
	}
	n := int(limit)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	if i := strings.LastIndexByte(s[:n], '\n'); i >= 0 && n-i < 4096 {
		n = i + 1
	}
	return s[:n], len(s) - n
}

// LoadAll（C-c C-l）は上限で省いた本文も全部読み込む。
func (l *Leaf) LoadAll() {
	if l.omitted == 0 {
		ui.Echo(i18n.T("preview.loadall.none"))
		return
	}
	l.full = true
	l.Reload()
}

// ShowRaw（C-c C-v、mail-raw）はメールの原文（受信したままの RFC 5322）をメモリ上の読み取り専用の
// バッファ「*原文: 件名*」に出す（ファイルは作らない）。先頭から [ui] raw_limit（既定 1 MiB）まで。
// UTF-8 として読めないバイトは \xNN、8 行以上続く base64 の塊は 1 行にまとめる。full（mail-raw-full）
// なら上限なしで、まとめもしない。
func (l *Leaf) ShowRaw(full bool) {
	if l.msg == nil {
		ui.Echo(i18n.T("list.choose.message"))
		return
	}
	id, subject := l.id, l.msg.Summary.Envelope.Subject
	_, _, limit := ui.Limits()
	l.Go(func(ctx context.Context) func() {
		var data []byte
		env, err := mailenv.Wait(ctx)
		if err == nil {
			var rc io.ReadCloser
			if full {
				rc, err = env.Core.OpenRaw(ctx, id)
			} else {
				rc, err = env.Core.OpenRawPrefix(ctx, id, limit+1) // サーバーからも先頭だけ
			}
			if err == nil {
				data, err = io.ReadAll(rc)
				rc.Close()
			}
		}
		return func() {
			if err != nil {
				ui.ShowError(i18n.T("preview.op.raw"), err)
				return
			}
			omitted := false
			if !full && int64(len(data)) > limit {
				data, omitted = data[:limit], true
			}
			text := rawText(data, !full)
			if omitted {
				text += "\n" + i18n.T("preview.raw.omitted", "size", ui.Size(limit)) + "\n"
			}
			title := i18n.T("preview.raw.title", "subject", strings.TrimRight(ui.Fit(subject, 30), " "))
			if err := showText(title, text); err != nil {
				ui.ShowError(i18n.T("preview.op.raw"), err)
				return
			}
			rawViews[ui.TextViewName(title)] = rawView{leaf: l, id: id, subject: subject}
		}
	})
}

// rawText は原文を表示する文にする：改行は LF、UTF-8 でないバイトは \xNN（\ は \\ にしない。
// 見るためのもの）。fold なら 8 行以上続く base64 の行を「[base64 N 行・大きさ 省略]」の 1 行にする。
func rawText(data []byte, fold bool) string {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var b strings.Builder
	for i := 0; i < len(lines); i++ {
		if fold {
			j := i
			size := 0
			for j < len(lines) && isBase64Line(lines[j]) {
				size += len(lines[j])
				j++
			}
			if j-i >= 8 {
				b.WriteString(i18n.T("preview.raw.base64", "lines", j-i, "size", ui.Size(int64(size*3/4))) + "\n")
				i = j - 1
				continue
			}
		}
		b.WriteString(escapeBytes(lines[i]))
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func isBase64Line(s string) bool {
	if len(s) < 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=') {
			return false
		}
	}
	return true
}

func escapeBytes(s string) string {
	if utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r") {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n <= 1 || r == 0 || r == '\r' {
			fmt.Fprintf(&b, "\\x%02X", s[0])
			s = s[1:]
			continue
		}
		b.WriteString(s[:n])
		s = s[n:]
	}
	return b.String()
}

// rawView は原文のバッファが見せているメール（そのバッファから mail-save-eml で保存するため）。
type rawView struct {
	leaf    *Leaf
	id      mailcore.MessageID
	subject string
}

// rawViews は原文のバッファの名前 → メール（UI ゴルーチンだけが触る）。
var rawViews = map[string]rawView{}

// GlobalCommands は本文の窓の外でも使う Ex コマンド（gemail が excommand.RegisterGlobal する）。
//
//   - mail-save-eml：原文のバッファ（*原文: 件名*）ならそのメールを、本文の窓ならそのメールを .eml に保存
func GlobalCommands() []excommand.ExCommand {
	return ui.Commands(ui.Command{N: "mail-save-eml", D: "preview.cmd.saveeml", Run: func([]string) error {
		if rv, ok := rawViews[ui.ActiveTextView()]; ok {
			rv.leaf.saveEML(rv.id, rv.subject)
			return nil
		}
		if a := tree.GetActiveTree(); a != nil {
			if l, ok := a.GetLeaf().(*Leaf); ok {
				l.SaveEML()
				return nil
			}
		}
		ui.Echo(i18n.T("preview.eml.where"))
		return nil
	}})
}

// emlName は件名から作る .eml のファイル名。
func emlName(subject string) string {
	name := strings.TrimSpace(compose.SafeFilename(subject))
	name = strings.Trim(name, ". ")
	if name == "" {
		name = "mail"
	}
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	return name + ".eml"
}

// SaveEML（C-c C-s で添付が無いか番号を空にしたとき、mail-save-eml）はメール全体の原文（受信したまま）を .eml の
// ファイルに保存する。保存先はミニバッファで聞く（既定は件名から作った名前、0600）。原文のバッファで
// ESC x mail-save-eml すると、そのバッファのメールを保存する。
func (l *Leaf) SaveEML() {
	if l.msg == nil {
		ui.Echo(i18n.T("list.choose.message"))
		return
	}
	l.saveEML(l.id, l.msg.Summary.Envelope.Subject)
}

func (l *Leaf) saveEML(id mailcore.MessageID, subject string) {
	name := emlName(subject)
	ui.AskFile(ui.FileRequest{Prompt: i18n.T("preview.eml.saveto"), Initial: ui.TildePath(filepath.Join(defaultDir(), name), false), Save: true, Done: func(path string) {
		if path == "" {
			return
		}
		path = expandHome(path)
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			path = filepath.Join(path, name)
		}
		save := func(overwrite bool) {
			l.Go(func(ctx context.Context) func() {
				// 上限なしで全体を取る
				err := saveFrom(ctx, path, overwrite, func(env *mailenv.Env) (io.ReadCloser, error) { return env.Core.OpenRaw(ctx, id) })
				return func() {
					if err != nil {
						ui.ShowError(i18n.T("preview.op.save"), err)
						return
					}
					ui.Echo(i18n.T("preview.saved", "path", path))
				}
			})
		}
		if _, err := os.Stat(path); err == nil {
			ui.ConfirmLong(ui.Confirmation{Full: i18n.T("preview.overwrite", "path", path), Short: i18n.T("preview.overwrite.short"), Details: []string{path}, Yes: func() { save(true) }})
			return
		}
		save(false)
	}})
}
