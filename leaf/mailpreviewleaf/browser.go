package mailpreviewleaf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/htmlsafe"
)

// 本文の HTML を外部のブラウザで開く。表示用に作り直した HTML（htmlsafe）と、それが参照する cid: の
// 画像を <状態>/open/<乱数>/ に書き、添付と同じ Opener（xdg-open）に渡す。元の HTML は変えない
// （保存は savePart が元のデータを書く）。

const (
	// maxBrowserHTML を超える HTML はブラウザ用に作り直さない（作り直しは全体をメモリに置くため）。
	maxBrowserHTML = 16 << 20
	// maxBrowserImages は 1 通で取り出す cid: の画像の数の上限。
	maxBrowserImages = 200
)

// browserImageTypes はブラウザに見せる画像の Content-Type と拡張子。
var browserImageTypes = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/jpg": ".jpg", "image/pjpeg": ".jpg", "image/gif": ".gif",
	"image/webp": ".webp", "image/bmp": ".bmp", "image/x-ms-bmp": ".bmp", "image/avif": ".avif", "image/svg+xml": ".svg",
}

// browserImageExt は p をブラウザに見せる画像として書くときの拡張子。画像でなければ ""。
// Content-Type が application/octet-stream の画像は名前の拡張子で決める。
func browserImageExt(p mailcore.Part) string {
	if ext := browserImageTypes[p.ContentType]; ext != "" {
		return ext
	}
	if p.ContentType == "application/octet-stream" {
		switch ext := strings.ToLower(filepath.Ext(p.Filename)); ext {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
			return ext
		}
	}
	return ""
}

// openHTML は本文の HTML のパート p をブラウザで開く。
func (l *Leaf) openHTML(p mailcore.Part, name string) {
	msg := *l.msg
	l.Go(func(ctx context.Context) func() {
		path, err := writeBrowserHTML(ctx, msg, p)
		return func() {
			if err == nil {
				err = Opener(path)
			}
			if err != nil {
				ui.ShowError(i18n.T("preview.open.op"), err)
				return
			}
			ui.Echo(i18n.T("preview.open.browser", "name", name))
		}
	})
}

// writeBrowserHTML は表示用の HTML と画像を新しいディレクトリに書き、HTML のパスを返す。
// ファイル名はすべてこちらで付ける（メールの中の名前は使わない）。
func writeBrowserHTML(ctx context.Context, msg mailcore.Message, p mailcore.Part) (path string, err error) {
	errLarge := errors.New(i18n.T("preview.open.toolarge", "size", ui.Size(maxBrowserHTML)))
	if decodedSize(p) > maxBrowserHTML {
		return "", errLarge
	}
	env, err := mailenv.Wait(ctx)
	if err != nil {
		return "", err
	}
	id := msg.Summary.ID
	tb, err := env.Core.Text(ctx, id, p.ID)
	if err != nil {
		return "", err
	}
	if len(tb.Text) > 2*maxBrowserHTML { // 大きさの申告が無い・違うとき（UTF-8 にすると増える分は許す）
		return "", errLarge
	}
	dir, err := openDir()
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	files := map[mailcore.PartID]string{} // 取り出した画像（"" は取り出せなかったもの）
	out, err := htmlsafe.Convert(tb.Text, htmlsafe.Options{CID: func(ref string) (string, bool) {
		img, ok := msg.PartByCID(p.ID, ref)
		if !ok {
			return "", false
		}
		name, done := files[img.ID]
		if !done && ctx.Err() == nil && len(files) < maxBrowserImages {
			if ext := browserImageExt(img); ext != "" {
				name = fmt.Sprintf("image-%d%s", len(files)+1, ext)
				if writeImage(ctx, env.Core, id, img.ID, filepath.Join(dir, name)) != nil {
					name = "" // 画像は出さずに HTML は開く
				}
			}
			files[img.ID] = name
		}
		return name, name != ""
	}})
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return "", err
	}
	path = filepath.Join(dir, "message.html")
	return path, os.WriteFile(path, []byte(out), 0o600)
}

// writeImage は画像のパートを path に書く（0600、MaxImageBytes まで）。だめならファイルを残さない。
func writeImage(ctx context.Context, core mailcore.Core, id mailcore.MessageID, part mailcore.PartID, path string) error {
	r, err := core.OpenPart(ctx, id, part)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, MaxImageBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > MaxImageBytes {
		err = errTooLarge
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}
