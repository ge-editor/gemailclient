package htmltext

import (
	"strings"
	"testing"
)

func TestConvert(t *testing.T) {
	cases := []struct{ in, want string }{
		{`<html><head><title>T</title><style>p{}</style></head><body><p>こんにちは、
  世界</p><p>2 段落目<br>改行</p></body></html>`, "こんにちは、 世界\n\n2 段落目\n改行"},
		{`<script>alert(1)</script><div>本文 &amp; 記号 &lt;x&gt;</div>`, "本文 & 記号 <x>"},
		{`<p>画像 <img src="http://example.invalid/a.png" alt="ロゴ"> と <img src="cid:x"></p>`, "画像 [画像: ロゴ] と [画像]"},
		{`<a href="https://example.invalid/x">リンク</a>`, "リンク <https://example.invalid/x>"},
		{`<a href="https://example.invalid/x">https://example.invalid/x</a>`, "https://example.invalid/x"},
		{`<a href="javascript:evil()">押す</a>`, "押す"},
		{`<ul><li>一つ</li><li>二つ</li></ul>`, "・一つ\n・二つ"},
		{`<pre>  a  b
c</pre>`, "  a  b\nc"},
		{`<blockquote>引用</blockquote>後`, "> 引用\n\n後"},
	}
	for _, c := range cases {
		if got := Convert(c.in); got != c.want {
			t.Errorf("Convert(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestConvertWithImage(t *testing.T) {
	img := func(src, alt string) (string, bool) {
		if strings.HasPrefix(src, "cid:") {
			return "IMG " + src + " " + alt, true
		}
		return "", false
	}
	got := ConvertWith(`<p>前<img src="cid:a@x" alt="図">後</p><img src="https://example.com/t.png" alt="外"><blockquote><img src="cid:q" alt="引用"></blockquote>`, Options{Image: img})
	want := "前\n\nIMG cid:a@x 図\n\n後\n\n[画像: 外]\n\n> [画像: 引用]"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if Convert(`<img src="cid:a" alt="図">`) != "[画像: 図]" {
		t.Error(Convert(`<img src="cid:a" alt="図">`))
	}
}
