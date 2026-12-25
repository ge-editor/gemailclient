package htmlsafe

import (
	"strings"
	"testing"
)

func convert(t *testing.T, src string) string {
	t.Helper()
	out, err := Convert(src, Options{CID: func(ref string) (string, bool) {
		if ref == "cid:fig@x" {
			return "image-1.png", true
		}
		return "", false
	}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestKeepsContent(t *testing.T) {
	out := convert(t, `<html><head><meta charset="iso-2022-jp"><style>p{color:red;background:url(cid:fig@x)}</style></head>
<body bgcolor="#eee"><p style="font-size:12px">こんにちは &amp; <b>太字</b></p><img src="cid:fig@x" alt="図" width="10">
<img src="data:image/png;base64,AAAA"><a href="https://example.com/?a=1&amp;b=2">リンク</a><a href="mailto:a@example.com">m</a>
<table><tr><td background="cid:fig@x">表</td></tr></table></body></html>`)
	for _, want := range []string{
		"こんにちは &amp; <b>太字</b>", `src="image-1.png"`, `alt="図"`, `width="10"`, "data:image/png;base64,AAAA", "font-size:12px",
		`href="https://example.com/?a=1&amp;b=2"`, `href="mailto:a@example.com"`, "color:red", "url('image-1.png')", `background="image-1.png"`, `bgcolor="#eee"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	// 文字コードは UTF-8 と書き直し、CSP は head の先頭の側に置く
	if strings.Contains(out, "iso-2022-jp") || !strings.HasPrefix(out, `<html><head><meta charset="utf-8"/><meta http-equiv="Content-Security-Policy"`) {
		t.Errorf("head:\n%s", out)
	}
}

func TestRemovesDangerous(t *testing.T) {
	for _, src := range []string{
		`<script>EVIL</script>`,
		`<SCRIPT SRC="https://EVIL/x.js"></SCRIPT>`,
		`<img src="https://EVIL/track.png">`,
		`<img src="//EVIL/track.png">`,
		`<img srcset="https://EVIL/a.png 1x">`,
		`<img src="file:///EVIL/passwd">`,
		`<img src=x onerror="EVIL()">`,
		`<body onload=EVIL()>`,
		`<iframe src="https://EVIL/"></iframe>`,
		`<iframe srcdoc="EVIL"></iframe>`,
		`<object data="https://EVIL/"></object>`,
		`<embed src="https://EVIL/">`,
		`<meta http-equiv="refresh" content="0;url=https://EVIL/">`,
		`<link rel="stylesheet" href="https://EVIL/a.css">`,
		`<link rel="dns-prefetch" href="//EVIL">`,
		`<base href="https://EVIL/">`,
		`<form action="https://EVIL/"><input type="submit" formaction="https://EVIL/2"></form>`,
		`<a href="javascript:EVIL()">x</a>`,
		`<a href=" java&#10;script:EVIL()">x</a>`,
		`<a href="file:///EVIL">x</a>`,
		`<a href="https://ok.example/" ping="https://EVIL/">x</a>`,
		`<video poster="https://EVIL/a.png"><source src="https://EVIL/a.mp4"></video>`,
		`<table background="https://EVIL/a.png"></table>`,
		`<p style="background:url(https://EVIL/a.png)">x</p>`,
		`<p style="background:url( 'https://EVIL/a.png' )">x</p>`,
		`<style>@import "https://EVIL/a.css"; p{background:URL("https://EVIL/a)b.png")}</style>`,
		`<svg><image href="https://EVIL/a.png"/><script>EVIL</script></svg>`,
		`<svg><style>&lt;/style&gt;&lt;meta http-equiv=refresh content="0;url=https://EVIL"&gt;</style></svg>`,
		`<math><mtext><style><meta http-equiv=refresh content="0;url=https://EVIL"></style></mtext></math>`,
		`<noscript><p title="</noscript><img src=https://EVIL>"></noscript>`,
		`<!-- EVIL -->`,
	} {
		out := convert(t, src)
		if strings.Contains(out, "EVIL") {
			t.Errorf("%s\n→ %s", src, out)
		}
		if n := strings.Count(out, "Content-Security-Policy"); n != 1 {
			t.Errorf("%s: %d policies", src, n)
		}
	}
}

// メールが自分で弱い CSP を書いても、残るのはこちらのものだけ。
func TestOwnPolicyOnly(t *testing.T) {
	out := convert(t, `<meta http-equiv="Content-Security-Policy" content="default-src *">x`)
	if strings.Contains(out, "default-src *") {
		t.Error(out)
	}
}
