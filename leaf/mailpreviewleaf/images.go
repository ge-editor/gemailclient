package mailpreviewleaf

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"github.com/ge-editor/editorleaf/embed" // image.DecodeConfig の形式（png・jpeg・gif・webp）もここで登録される
	"github.com/ge-editor/gecore/graphics"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// 画像の埋め込み表示：端末が Kitty graphics を使えるときだけ、添付の画像と HTML の cid: の画像を
// 状態ディレクトリの images/ に取り出し（ディレクトリ 0700、ファイル 0600）、本文に画像の行
// （mailmode.ImageLine）を書く。editorleaf がその行を画像として表示する。使えない端末では何も
// 取り出さず、これまでどおり「[画像: 名前]」と添付の一覧だけ。外部の URL の画像は読まない。

// imagesEnabled は画像を表示できる端末なら true（テストで差し替える）。
var imagesEnabled = func() bool { return graphics.Current() != nil }

const (
	// MaxImageBytes を超える画像は取り出さない（「大きすぎる」と添付の行に出す）。
	MaxImageBytes = 20 << 20
	// MaxImages は 1 通で表示する画像の数の上限。
	MaxImages = 30
)

// imageTypes は表示する画像の Content-Type（editorleaf/embed が読めるもの）と拡張子。
var imageTypes = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/jpg": ".jpg", "image/pjpeg": ".jpg",
	"image/gif": ".gif", "image/webp": ".webp",
}

// shownImage は取り出した画像（Path）か、表示できない理由（Err）。
type shownImage struct {
	Path string
	Err  string
}

// isImagePart は表示できる種類の画像なら true。
func isImagePart(p mailcore.Part) bool { _, ok := imageTypes[p.ContentType]; return ok }

// extractImages は msg の画像の添付を新しいディレクトリに取り出す。添付の番号 → 結果。
// 画像が無ければ dir は ""。stale が true になったら（別のメールを表示する）残りは取り出さない。
func extractImages(ctx context.Context, core mailcore.Core, msg mailcore.Message, stale func() bool) (dir string, out map[int]shownImage, err error) {
	var idx []int
	for i, a := range msg.Attachments {
		if isImagePart(a) {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return "", nil, nil
	}
	base, err := mailenv.Dir("images")
	if err != nil {
		return "", nil, err
	}
	mailmode.SetImageRoot(base)
	cleanOpened(base) // 12 時間より古いもの（他の窓・前のプロセスの残り）
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", nil, err
	}
	dir = filepath.Join(base, hex.EncodeToString(b[:]))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", nil, err
	}
	out = map[int]shownImage{}
	for n, i := range idx {
		if ctx.Err() != nil || stale() {
			break
		}
		a := msg.Attachments[i]
		if n >= MaxImages {
			out[i] = shownImage{Err: i18n.T("preview.image.toomany", "max", MaxImages)}
			continue
		}
		name := compose.SafeFilename(a.Filename)
		if name == "" {
			name = "image"
		}
		name = strings.TrimSuffix(name, filepath.Ext(name)) + imageTypes[a.ContentType]
		path := filepath.Join(dir, fmt.Sprintf("%d-%s", i+1, name))
		if err := extractImage(ctx, core, msg.Summary.ID, a.ID, path); err != nil {
			out[i] = shownImage{Err: err.Error()}
			continue
		}
		out[i] = shownImage{Path: path}
	}
	return dir, out, nil
}

// errTooLarge は画像が大きすぎること（文は表示のときの言語）。
var errTooLarge error = tooLargeError{}

type tooLargeError struct{}

func (tooLargeError) Error() string { return i18n.T("preview.image.toolarge") }

// extractImage は 1 枚を path に取り出し、画像として読めて大きすぎないことを確かめる。
// だめならファイルを消して理由を返す。
func extractImage(ctx context.Context, core mailcore.Core, id mailcore.MessageID, part mailcore.PartID, path string) error {
	err := writeImage(ctx, core, id, part, path)
	if err == nil {
		if err = checkImage(path); err != nil {
			os.Remove(path)
		}
	}
	return err
}

// checkImage は画像として読めて、editorleaf が表示できる大きさなら nil。
func checkImage(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(bufio.NewReader(f))
	switch {
	case err != nil:
		return errors.New(i18n.T("preview.image.bad"))
	case cfg.Width <= 0 || cfg.Height <= 0:
		return errors.New(i18n.T("preview.image.bad"))
	case int64(cfg.Width)*int64(cfg.Height) > embed.MaxPixels:
		return errTooLarge
	}
	return nil
}

// dropImages は表示していた画像のファイルを消す（別のメールにしたとき・窓を閉じたとき）。
func (l *Leaf) dropImages() {
	for _, im := range l.images {
		if im.Path != "" {
			embed.Forget(im.Path)
		}
	}
	if l.imgDir != "" {
		os.RemoveAll(l.imgDir)
	}
	l.imgDir, l.images, l.inlined = "", nil, nil
}

// htmlImage は HTML の <img> を画像の行にする（cid: で、取り出せた添付の画像だけ）。
func (l *Leaf) htmlImage(src, alt string) (string, bool) {
	if l.msg == nil {
		return "", false
	}
	p, ok := l.msg.PartByCID(l.msg.HTMLPart, src)
	if !ok {
		return "", false
	}
	for i, a := range l.msg.Attachments {
		if im, ok := l.images[i]; ok && im.Path != "" && a.ID == p.ID {
			if alt == "" {
				alt = a.Filename
			}
			l.inlined[i] = true
			return mailmode.ImageLine(alt, im.Path), true
		}
	}
	return "", false
}
