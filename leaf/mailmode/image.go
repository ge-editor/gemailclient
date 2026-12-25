package mailmode

import (
	"bytes"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/ge-editor/editorleaf/embed"
)

// 本文の窓は、Kitty graphics の使える端末でだけ、画像の行
//
//	[画像: 名前](/状態ディレクトリ/images/…/1-名前.png)
//
// を書く。editorleaf はこの行を画像に置き換えて表示する（embed の検出器）。使えない端末では
// この行を書かず、これまでどおり「[画像: 名前]」だけ（何も端末に送らない）。

// ImageLinePrefix は画像の行の頭。
const ImageLinePrefix = "[画像: "

// imageRoot は画像として表示してよいファイルの置き場所（状態ディレクトリの images）。
// それ以外を指す行（作成の窓に書いたものなど）は画像にしない。
var imageRoot atomic.Pointer[string]

// SetImageRoot は画像を取り出すディレクトリ（絶対パス）を登録する。
func SetImageRoot(dir string) {
	d := filepath.Clean(dir)
	imageRoot.Store(&d)
}

// ImageLine は画像の行（alt の改行と「](」は消す）。
func ImageLine(alt, path string) string {
	alt = strings.Join(strings.Fields(strings.ReplaceAll(alt, "](", "] (")), " ")
	return ImageLinePrefix + alt + "](" + path + ")"
}

// DetectImage は embed の検出器：行が画像の行で、ファイルが SetImageRoot の下にあれば Spec を返す。
func DetectImage(row []byte) (embed.Spec, bool) {
	if !bytes.HasPrefix(row, []byte(ImageLinePrefix)) || !bytes.HasSuffix(row, []byte(")")) {
		return embed.Spec{}, false
	}
	i := bytes.LastIndex(row, []byte("]("))
	if i < len(ImageLinePrefix)-1 {
		return embed.Spec{}, false
	}
	alt := string(row[len(ImageLinePrefix):i])
	path := string(row[i+2 : len(row)-1])
	root := imageRoot.Load()
	if root == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		!strings.HasPrefix(path, *root+string(filepath.Separator)) {
		return embed.Spec{}, false
	}
	return embed.Spec{Kind: embed.KindImage, Target: path, Alt: alt}, true
}
