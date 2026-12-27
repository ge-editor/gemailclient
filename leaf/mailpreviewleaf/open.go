package mailpreviewleaf

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// Opener は取り出した添付を開く（既定は xdg-open。テストで差し替える）。終わるのを待たない。
var Opener = ui.DesktopOpen

// openKeep は取り出した添付を残しておく時間（開いたアプリが読み終わるまで）。次に開くときに、
// これより古いものを消す。
const openKeep = 12 * time.Hour

// risky は実行できるファイルかもしれなければ true。
func risky(name string, head []byte) bool { return ui.Risky(name, head) }

// OpenAttachment（C-c C-o）はカーソルの行の添付を開く。本文の HTML のパートなら表示用に作り直して
// ブラウザで開く（browser.go）。添付の行でなければ ge と同じくカーソルの URL を開く。添付は状態ディレクトリの open/ に取り出し（0600）、xdg-open に渡す。
// 実行できるファイルかもしれないときは確かめる。
func (l *Leaf) OpenAttachment() {
	i, ok := l.attRows[l.CursorRowIndex()]
	if !ok || l.msg == nil || i >= len(listed(l.msg)) {
		l.OpenURL()
		return
	}
	p := listed(l.msg)[i]
	name := fileName(l.msg, i)
	if i >= len(l.msg.Attachments) && p.ContentType == "text/html" {
		l.openHTML(p, name)
		return
	}
	id := l.id
	l.Go(func(ctx context.Context) func() {
		path, head, err := extractPart(ctx, id, p.ID, name)
		return func() {
			if err != nil {
				ui.ShowError(i18n.T("preview.open.op"), err)
				return
			}
			open := func() {
				if err := Opener(path); err != nil {
					ui.ShowError(i18n.T("preview.open.op"), err)
					return
				}
				ui.Echo(i18n.T("preview.opened", "name", name))
			}
			if risky(name, head) {
				ui.ConfirmLong(ui.Confirmation{Full: i18n.T("preview.open.risky", "name", name), Short: i18n.T("preview.open.risky.short"), Details: []string{name}, Yes: open})
				return
			}
			open()
		}
	})
}

// extractPart はパートを <状態>/open/<乱数>/<name> に取り出す（ディレクトリ 0700、ファイル 0600）。
// 先頭の数バイトも返す（実行できるファイルかどうかを見る）。
func extractPart(ctx context.Context, id mailcore.MessageID, part mailcore.PartID, name string) (string, []byte, error) {
	env, err := mailenv.Wait(ctx)
	if err != nil {
		return "", nil, err
	}
	dir, err := openDir()
	if err != nil {
		return "", nil, err
	}
	r, err := env.Core.OpenPart(ctx, id, part)
	if err != nil {
		os.Remove(dir)
		return "", nil, err
	}
	defer r.Close()
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		os.Remove(dir)
		return "", nil, err
	}
	head := &headWriter{n: 8}
	_, err = io.Copy(io.MultiWriter(f, head), r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	return path, head.b, nil
}

// openDir は取り出し先の新しいディレクトリ <状態>/open/<乱数>（0700）を作る。古いものは消す。
func openDir() (string, error) {
	base, err := mailenv.Dir("open")
	if err != nil {
		return "", err
	}
	cleanOpened(base)
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(base, hex.EncodeToString(b[:]))
	return dir, os.Mkdir(dir, 0o700)
}

type headWriter struct {
	b []byte
	n int
}

func (h *headWriter) Write(p []byte) (int, error) {
	if k := h.n - len(h.b); k > 0 {
		h.b = append(h.b, p[:min(k, len(p))]...)
	}
	return len(p), nil
}

// cleanOpened は openKeep より古い取り出したファイルを消す。
func cleanOpened(base string) {
	ents, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range ents {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > openKeep {
			os.RemoveAll(filepath.Join(base, e.Name()))
		}
	}
}
