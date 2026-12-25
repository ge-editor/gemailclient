package mailmode

import (
	"path/filepath"
	"testing"

	"github.com/ge-editor/editorleaf/embed"
)

func TestDetectImage(t *testing.T) {
	root := t.TempDir()
	SetImageRoot(root)
	p := filepath.Join(root, "x", "1-a.png")
	line := ImageLine("図](1)", p)
	s, ok := DetectImage([]byte(line))
	if !ok || s.Kind != embed.KindImage || s.Target != p || s.Alt != "図] (1)" {
		t.Fatalf("%q: %+v %v", line, s, ok)
	}
	Register()
	if _, ok := embed.LookupDetector(Name); !ok {
		t.Error("detector not registered")
	}
	for _, row := range []string{
		"[画像: 図]",                        // 非対応端末の形（画像にしない）
		"[画像: 図](/etc/passwd)",           // 置き場所の外
		"[画像: 図](" + root + "/../x.png)", // 外に出るパス
		"[画像: 図](x/1.png)",               // 相対パス
		" [画像: 図](" + p + ")",            // 行の頭でない
		"本文 [画像: 図](" + p + ")",
	} {
		if _, ok := DetectImage([]byte(row)); ok {
			t.Errorf("detected %q", row)
		}
	}
}
