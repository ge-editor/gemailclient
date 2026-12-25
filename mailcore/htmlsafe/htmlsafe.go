// Package htmlsafe はメールの text/html を、ブラウザで見るための HTML に作り直す。
//
// 守りは 2 段：(1) スクリプト・埋め込み・フォームの送り先・外部やローカルの参照などを取り除き、
// (2) 残っていても動かない・読まれないように Content-Security-Policy を先頭に置く。取り除く側は
// 完全なサニタイザーではなく、CSP で止まらないもの（meta refresh など）を確実に消すのが主な役目。
//
// ファイルもブラウザも扱わない。cid: の画像をどこに置くかは呼び出し側が決める。保存するときは
// これを通さず、元の HTML をそのまま使うこと。
package htmlsafe

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Policy は出力に入れる Content-Security-Policy。通信はすべて禁止で、読めるのは同じ端末に
// 取り出した画像（file:）と data: の画像、HTML の中のスタイルだけ。
const Policy = "default-src 'none'; script-src 'none'; img-src file: data:; style-src 'unsafe-inline'; " +
	"form-action 'none'; base-uri 'none'"

// Options は Convert の指定。
type Options struct {
	// CID は "cid:…" の参照を、HTML に書く URL（同じディレクトリのファイル名など）にする。
	// false なら参照を消す。nil なら常に消す。
	CID func(ref string) (url string, ok bool)
}

// dropped は中身ごと取り除く要素。svg・math は、書き出して読み直すと別の構造になる抜け道がある。
var dropped = map[string]bool{
	"script": true, "noscript": true, "template": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "param": true, "portal": true,
	"meta": true, "link": true, "base": true, "title": true, "svg": true, "math": true,
	"audio": true, "video": true, "source": true, "track": true,
	"noembed": true, "noframes": true, "xmp": true, "plaintext": true,
}

// urlAttrs は URL を持つ属性（href・src・background は別に扱う）。すべて取り除く。
var urlAttrs = map[string]bool{
	"srcset": true, "imagesrcset": true, "poster": true, "data": true, "action": true, "formaction": true,
	"ping": true, "manifest": true, "codebase": true, "classid": true, "archive": true, "profile": true,
	"longdesc": true, "lowsrc": true, "dynsrc": true, "cite": true, "srcdoc": true, "xlink:href": true,
	"autofocus": true, "http-equiv": true,
}

// Convert は UTF-8 の HTML を表示用の HTML（UTF-8）にする。
func Convert(src string, o Options) (string, error) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return "", err
	}
	c := &conv{o: o}
	c.clean(doc)
	head := find(doc, atom.Head)
	if head == nil { // html.Parse は必ず head を作るので、ここには来ない
		head = &html.Node{Type: html.ElementNode, DataAtom: atom.Head, Data: "head"}
		doc.AppendChild(head)
	}
	// 先頭に置く（CSP の meta は、それより後の内容にだけ効く）
	first := head.FirstChild
	for _, m := range [][]html.Attribute{
		{{Key: "charset", Val: "utf-8"}},
		{{Key: "http-equiv", Val: "Content-Security-Policy"}, {Key: "content", Val: Policy}},
		{{Key: "http-equiv", Val: "x-dns-prefetch-control"}, {Key: "content", Val: "off"}},
		{{Key: "name", Val: "referrer"}, {Key: "content", Val: "no-referrer"}},
	} {
		head.InsertBefore(&html.Node{Type: html.ElementNode, DataAtom: atom.Meta, Data: "meta", Attr: m}, first)
	}
	var b strings.Builder
	if err := html.Render(&b, doc); err != nil {
		return "", err
	}
	return b.String(), nil
}

func find(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, a); f != nil {
			return f
		}
	}
	return nil
}

type conv struct{ o Options }

func (c *conv) clean(n *html.Node) {
	for ch := n.FirstChild; ch != nil; {
		next := ch.NextSibling
		switch {
		case ch.Type == html.CommentNode, ch.Type == html.ElementNode && (dropped[ch.Data] || ch.Namespace != ""):
			n.RemoveChild(ch)
		default:
			if ch.Type == html.ElementNode {
				c.attrs(ch)
				if ch.DataAtom == atom.Style {
					for t := ch.FirstChild; t != nil; t = t.NextSibling {
						t.Data = c.css(t.Data)
					}
				}
			}
			c.clean(ch)
		}
		ch = next
	}
}

func (c *conv) attrs(n *html.Node) {
	out := n.Attr[:0]
	for _, a := range n.Attr {
		k := strings.ToLower(a.Key)
		switch {
		case strings.HasPrefix(k, "on"), urlAttrs[k], a.Namespace != "":
			continue
		case k == "href":
			if n.DataAtom != atom.A && n.DataAtom != atom.Area || !safeLink(a.Val) {
				continue
			}
		case k == "src", k == "background":
			u, ok := c.image(a.Val)
			if !ok {
				continue
			}
			a.Val = u
		case k == "style":
			a.Val = c.css(a.Val)
		}
		out = append(out, a)
	}
	n.Attr = out
	if n.DataAtom == atom.A || n.DataAtom == atom.Area {
		n.Attr = append(n.Attr, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
	}
}

// safeLink は利用者が押して開いてよいリンク（ウェブ・メール・ページの中）なら true。
func safeLink(u string) bool {
	u = strings.ToLower(strings.TrimSpace(u))
	for _, p := range []string{"http://", "https://", "mailto:", "#"} {
		if strings.HasPrefix(u, p) {
			return true
		}
	}
	return false
}

// image は画像の参照を、cid: なら呼び出し側の URL に、data: の画像ならそのまま返す。他は false。
func (c *conv) image(u string) (string, bool) {
	u = strings.TrimSpace(u)
	switch l := strings.ToLower(u[:min(len(u), 11)]); {
	case strings.HasPrefix(l, "cid:"):
		if c.o.CID != nil {
			return c.o.CID(u)
		}
	case l == "data:image/":
		return u, true
	}
	return "", false
}

var (
	cssURL    = regexp.MustCompile(`(?i)url\(\s*("[^"]*"|'[^']*'|[^"')]*)\s*\)`)
	cssImport = regexp.MustCompile(`(?i)@import\b[^;]*;?`)
)

// css はスタイルの中の url(…) を image と同じ決まりで書き換え、@import を消す。書き方を変えた参照が
// 残っても、外部のものは Policy で読まれない。
func (c *conv) css(s string) string {
	s = cssImport.ReplaceAllString(s, "")
	return cssURL.ReplaceAllStringFunc(s, func(m string) string {
		if u, ok := c.image(strings.Trim(cssURL.FindStringSubmatch(m)[1], `"' `)); ok && !strings.ContainsAny(u, "\"'()\\<>\n") {
			return "url('" + u + "')"
		}
		return "none"
	})
}
