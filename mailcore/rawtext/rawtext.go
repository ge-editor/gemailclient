// Package rawtext はメールの原文の先頭から、本文の文字を取り出す。迷惑メールのフィルタ（spam）と
// 振り分けの規則（rules）の body の条件が使う。壊れた MIME や途中で切れた原文も、読めたところまで使う。
package rawtext

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/mailcore/htmltext"
	"github.com/ge-editor/gemailclient/mailcore/textenc"
)

const (
	// Limit は 1 通のうち見る大きさ（改行を LF にそろえた原文の先頭）。
	Limit = 256 << 10
	// RawLimit は原文を先頭から何バイト読めば足りるか（すべての改行が CRLF でも Limit に届く）。
	RawLimit = 2 * Limit

	maxParts = 200
	maxDepth = 10
)

// Read は r の先頭を読み、改行を LF にそろえて Limit で切る。Maildir のファイル（LF）と IMAP の
// 原文（CRLF）、全体と先頭だけのどちらから読んでも同じになる。
func Read(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, RawLimit))
	if err != nil {
		return nil, err
	}
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return b[:min(len(b), Limit)], nil
}

// Texts は原文 r の本文を、文字だけにして返す：text/plain のもの、text/html のタグを除いたもの（それぞれ
// あれば）。添付は入れない。
func Texts(r io.Reader) ([]string, error) {
	b, err := Read(r)
	if err != nil {
		return nil, err
	}
	c := Parse(SplitHeader(b))
	var out []string
	if strings.TrimSpace(c.Plain) != "" {
		out = append(out, c.Plain)
	}
	if c.HTML != "" {
		if t := htmltext.Convert(c.HTML); strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out, nil
}

// Content は本文と添付の種類。
type Content struct {
	Plain, HTML string   // text/plain と text/html（タグのまま）を、それぞれつないだもの
	Attachments []string // 添付の拡張子（無ければ種類）
}

// Parse はヘッダと本文（SplitHeader の結果）から Content を作る。
func Parse(h Header, body []byte) Content {
	c := &content{}
	c.walk(h, body, 0)
	return Content{Plain: c.plain.String(), HTML: c.html.String(), Attachments: c.attach}
}

// Field はヘッダの 1 つ（値は符号化されたまま）。
type Field struct{ Name, Value string }

// Header はヘッダを出た順に並べたもの。
type Header []Field

// Get は最初の name の値（無ければ ""）。
func (h Header) Get(name string) string {
	for _, f := range h {
		if strings.EqualFold(f.Name, name) {
			return f.Value
		}
	}
	return ""
}

// SplitHeader はヘッダと本文に分ける。読めない行は飛ばす。
func SplitHeader(b []byte) (Header, []byte) {
	var h Header
	for len(b) > 0 {
		line, rest, _ := bytes.Cut(b, []byte("\n"))
		if len(line) == 0 {
			return h, rest
		}
		b = rest
		if line[0] == ' ' || line[0] == '\t' {
			if len(h) > 0 {
				h[len(h)-1].Value += " " + strings.TrimSpace(string(line))
			}
			continue
		}
		if n, v, ok := strings.Cut(string(line), ":"); ok {
			h = append(h, Field{strings.TrimSpace(n), strings.TrimSpace(v)})
		}
	}
	return h, nil
}

// ---- 本文 ----

type content struct {
	plain, html strings.Builder
	attach      []string
	parts       int
}

func (c *content) walk(h Header, body []byte, depth int) {
	c.parts++
	if c.parts > maxParts || depth > maxDepth {
		return
	}
	ct, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if ct == "" || err != nil && params == nil && !strings.Contains(ct, "/") {
		ct = "text/plain"
	}
	disp, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if strings.HasPrefix(ct, "multipart/") {
		if b := params["boundary"]; b != "" {
			for _, p := range split(body, b) {
				ph, pb := SplitHeader(p)
				c.walk(ph, pb, depth+1)
			}
			return
		}
		ct = "text/plain" // 区切りが分からない
	}
	name := dparams["filename"]
	if name == "" {
		name = params["name"]
	}
	if disp == "attachment" || name != "" || ct != "text/plain" && ct != "text/html" {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(textenc.Header(name)), "."))
		if ext == "" {
			ext = ct
		}
		c.attach = append(c.attach, ext)
		return
	}
	b := decodeCTE(body, h.Get("Content-Transfer-Encoding"))
	cs := params["charset"]
	if ct == "text/html" {
		if cs == "" {
			cs = textenc.Meta(b)
		}
		text, _, _ := textenc.Decode(b, cs)
		c.html.WriteString(text + "\n")
		return
	}
	text, _, _ := textenc.Decode(b, cs)
	c.plain.WriteString(text + "\n")
}

// split は multipart の本文を区切りの行で分ける。終わりの区切りが無くても残りを 1 つのパートにする。
func split(body []byte, boundary string) [][]byte {
	delim := []byte("--" + boundary)
	var out [][]byte
	start := -1
	for off := 0; off < len(body); {
		end, next := len(body), len(body)
		if i := bytes.IndexByte(body[off:], '\n'); i >= 0 {
			end, next = off+i, off+i+1
		}
		if line := body[off:end]; bytes.HasPrefix(line, delim) {
			rest := bytes.TrimRight(line[len(delim):], " \t")
			if len(rest) == 0 || string(rest) == "--" {
				if start >= 0 {
					out = append(out, body[start:max(start, off-1)])
				}
				start = next
				if len(rest) > 0 {
					return out
				}
			}
		}
		off = next
	}
	if start >= 0 && start < len(body) {
		out = append(out, body[start:])
	}
	return out
}

// decodeCTE は転送符号化を外す。壊れていれば読めたところまで。
func decodeCTE(b []byte, enc string) []byte {
	var r io.Reader
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, bytes.NewReader(b))
	case "quoted-printable":
		r = quotedprintable.NewReader(bytes.NewReader(b))
	default:
		return b
	}
	out, _ := io.ReadAll(r)
	return out
}
