package mutf7

import "testing"

var pairs = []struct{ utf8, mutf7 string }{
	{"INBOX", "INBOX"},
	{"仕事", "&TtVOiw-"},
	{"仕介", "&TtVOyw-"},    // verify で Dovecot に作らせたディレクトリ .&TtVOyw-（「仕事」のつもりの手入力の誤り）
	{"これは", "&MFMwjDBv-"}, // 同 .&TtVOyw-.&MFMwjDBv- の子
	{"A&B", "A&-B"},
	{"&", "&-"},
	{"", ""},
	{"~peter/mail/台北/日本語", "~peter/mail/&U,BTFw-/&ZeVnLIqe-"}, // RFC 3501 の例
	{"Entwürfe", "Entw&APw-rfe"},
	{"😀", "&2D3eAA-"}, // サロゲートペア
	{"日本語 Archive", "&ZeVnLIqe- Archive"},
	{"\t", "&AAk-"}, // 制御文字は BASE64 側
}

func TestEncode(t *testing.T) {
	for _, p := range pairs {
		if got := Encode(p.utf8); got != p.mutf7 {
			t.Errorf("Encode(%q) = %q, want %q", p.utf8, got, p.mutf7)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, p := range pairs {
		got, err := Decode(p.mutf7)
		if err != nil || got != p.utf8 {
			t.Errorf("Decode(%q) = %q, %v; want %q", p.mutf7, got, err, p.utf8)
		}
	}
}

func TestDecodeInvalid(t *testing.T) {
	for _, s := range []string{
		"&TtVOiw",  // 閉じていない
		"仕事",       // 8 ビット文字
		"&AGE-",    // "a" を BASE64 にしている
		"&2D0-",    // 下位の無い上位サロゲート
		"&3gA-",    // 単独の下位サロゲート
		"&TtVOyx-", // 余分なビットが 0 でない
		"&Tt*Oyw-", // BASE64 でない文字
		"&TtVO-",   // UTF-16 の途中で終わる
		"a\x7fb",   // DEL
	} {
		if got, err := Decode(s); err == nil {
			t.Errorf("Decode(%q) = %q, want error", s, got)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, s := range []string{"受信箱/2026年", "a&b&&c", "Ünïcödé.x", "𠮷野家"} {
		got, err := Decode(Encode(s))
		if err != nil || got != s {
			t.Errorf("round trip %q: %q, %v", s, got, err)
		}
	}
}
