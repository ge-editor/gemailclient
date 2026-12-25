// Package htmltext は text/html の本文を表示用のテキストにする。
//
// スクリプト・スタイルは捨て、画像は読み込まずに代替テキストだけを出す
// （外部のリソースには一切アクセスしない）。リンクは「文字列 <URL>」の形で残す。
package htmltext

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Options は ConvertWith の指定。
type Options struct {
	// Image は <img> の src と alt を受け、その画像を行として出すなら、その行の文字列と true を返す
	// （その行はそれだけで 1 行になる）。false なら代替テキスト「[画像: alt]」のまま。nil なら常にそのまま。
	// 外部のリソースを読むかどうかは呼び出し側の責任（gemail は cid: の画像だけを返す）。
	Image func(src, alt string) (line string, ok bool)
}

// Convert は HTML をテキストにする。
func Convert(src string) string { return ConvertWith(src, Options{}) }

// ConvertWith は Options に従って HTML をテキストにする。
func ConvertWith(src string, o Options) string {
	z := html.NewTokenizer(strings.NewReader(src))
	c := &conv{}
	skip := 0 // script・style などの中
	pre := 0
	var href []string
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return c.result()
		case html.TextToken:
			if skip > 0 {
				continue
			}
			t := string(z.Text())
			if pre > 0 {
				c.raw(t)
			} else {
				c.text(t)
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			a := atom.Lookup(name)
			attrs := map[string]string{}
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				attrs[string(k)] = string(v)
			}
			switch a {
			case atom.Script, atom.Style, atom.Head, atom.Title, atom.Noscript, atom.Template, atom.Iframe, atom.Object:
				if tt == html.StartTagToken {
					skip++
				}
			case atom.Br:
				c.newline()
			case atom.Hr:
				c.block()
				c.raw("----------------------------------------")
				c.block()
			case atom.Img:
				if o.Image != nil && c.quote == 0 { // 引用の中は行の頭に "> " が付くので画像にしない
					if line, ok := o.Image(strings.TrimSpace(attrs["src"]), strings.TrimSpace(attrs["alt"])); ok {
						c.block()
						c.raw(line)
						c.block()
						continue
					}
				}
				if alt := strings.TrimSpace(attrs["alt"]); alt != "" {
					c.text("[画像: " + alt + "]")
				} else {
					c.text("[画像]")
				}
			case atom.Li:
				c.newline()
				c.raw("・")
			case atom.Pre:
				c.block()
				pre++
			case atom.A:
				href = append(href, attrs["href"])
			case atom.Td, atom.Th:
				c.text(" ")
			case atom.Blockquote:
				c.block()
				c.quote++
			default:
				if isBlock(a) {
					c.block()
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			a := atom.Lookup(name)
			switch a {
			case atom.Script, atom.Style, atom.Head, atom.Title, atom.Noscript, atom.Template, atom.Iframe, atom.Object:
				if skip > 0 {
					skip--
				}
			case atom.Pre:
				if pre > 0 {
					pre--
				}
				c.block()
			case atom.A:
				if n := len(href); n > 0 {
					u := href[n-1]
					href = href[:n-1]
					if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "mailto:")) &&
						!strings.Contains(c.lastLine(), u) {
						c.text(" <" + u + ">")
					}
				}
			case atom.Blockquote:
				if c.quote > 0 {
					c.quote--
				}
				c.block()
			default:
				if isBlock(a) {
					c.block()
				}
			}
		}
	}
}

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.P, atom.Div, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Ul, atom.Ol,
		atom.Table, atom.Tr, atom.Section, atom.Article, atom.Header, atom.Footer, atom.Nav,
		atom.Dl, atom.Dt, atom.Dd, atom.Address, atom.Figure, atom.Main, atom.Center, atom.Body, atom.Html:
		return true
	}
	return false
}

// conv はテキストを組み立てる。行の空白をまとめ、空行は 1 行までにする。
type conv struct {
	lines []string
	cur   strings.Builder
	space bool // 次の文字の前に空白を入れる
	quote int
}

func (c *conv) prefix() {
	if c.cur.Len() == 0 && c.quote > 0 {
		c.cur.WriteString(strings.Repeat("> ", c.quote))
	}
}

func (c *conv) text(t string) {
	lead := len(t) > 0 && isSpace(rune(t[0]))
	fields := strings.FieldsFunc(t, isSpace)
	if len(fields) == 0 {
		if lead && c.cur.Len() > 0 {
			c.space = true
		}
		return
	}
	if lead && c.cur.Len() > 0 {
		c.space = true
	}
	for i, f := range fields {
		c.prefix()
		if (i > 0 || c.space) && c.cur.Len() > 0 && !strings.HasSuffix(c.cur.String(), " ") {
			c.cur.WriteByte(' ')
		}
		c.cur.WriteString(f)
		c.space = false
	}
	if isSpace(rune(t[len(t)-1])) {
		c.space = true
	}
}

func (c *conv) raw(t string) {
	parts := strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n")
	for i, p := range parts {
		if i > 0 {
			c.newline()
		}
		c.prefix()
		c.cur.WriteString(p)
	}
	c.space = false
}

func (c *conv) newline() {
	c.lines = append(c.lines, strings.TrimRight(c.cur.String(), " "))
	c.cur.Reset()
	c.space = false
}

// block は段落の区切り（空行 1 つ）。
func (c *conv) block() {
	if c.cur.Len() > 0 {
		c.newline()
	}
	if n := len(c.lines); n > 0 && c.lines[n-1] != "" {
		c.lines = append(c.lines, "")
	}
}

func (c *conv) lastLine() string { return c.cur.String() }

func (c *conv) result() string {
	if c.cur.Len() > 0 {
		c.newline()
	}
	// 空行の連続をまとめ、前後の空行を除く
	var out []string
	for _, l := range c.lines {
		if l == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == ' '
}
