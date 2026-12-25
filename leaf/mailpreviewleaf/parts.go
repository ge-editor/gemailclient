package mailpreviewleaf

import (
	"strconv"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// listed は添付の一覧に出すパート：添付、その後に本文側のパート（HTML など）。添付の番号は
// 本文側のパートがあっても変わらない。
func listed(m *mailcore.Message) []mailcore.Part {
	return append(m.Attachments[:len(m.Attachments):len(m.Attachments)], m.BodyParts...)
}

// fileName は一覧の i 番目を保存・取り出すときのファイル名。メールに名前が無ければ、本文側のパートは
// message.html・message-2.html（text/plain は .txt）、添付は attachment-<番号>。
func fileName(m *mailcore.Message, i int) string {
	parts := listed(m)
	p := parts[i]
	if name := compose.SafeFilename(p.Filename); name != "" {
		return name
	}
	if i < len(m.Attachments) {
		return "attachment-" + strconv.Itoa(i+1)
	}
	n := 1
	for _, q := range parts[len(m.Attachments):i] {
		if q.ContentType == p.ContentType && compose.SafeFilename(q.Filename) == "" {
			n++
		}
	}
	name, ext := "message", ".txt"
	if p.ContentType == "text/html" {
		ext = ".html"
	}
	if n > 1 {
		name += "-" + strconv.Itoa(n)
	}
	return name + ext
}

// decodedSize は転送符号化を外した大きさの目安。
func decodedSize(p mailcore.Part) int64 {
	switch strings.ToLower(p.Encoding) {
	case "quoted-printable", "7bit", "8bit", "binary":
		return p.Size
	}
	if strings.HasPrefix(p.ContentType, "text/") && p.Encoding == "" {
		return p.Size
	}
	return p.Size * 3 / 4 // base64
}

// htmlResources は本文の HTML から参照されるためのパート（multipart/related の画像など）の ID。
func htmlResources(m *mailcore.Message) map[mailcore.PartID]bool {
	out := map[mailcore.PartID]bool{}
	for _, b := range m.BodyParts {
		if b.ContentType != "text/html" {
			continue
		}
		for _, p := range m.Related(b.ID) {
			if p.Disposition != "attachment" && strings.HasPrefix(p.ContentType, "image/") {
				out[p.ID] = true
			}
		}
	}
	return out
}
