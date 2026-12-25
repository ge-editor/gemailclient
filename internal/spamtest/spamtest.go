// Package spamtest はテスト用の、学習を済ませた迷惑メールのフィルタと見本のメール。
package spamtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/spam"
)

// Spam と Ham は i 通目の見本のメール（CRLF）。
func Spam(i int) string {
	return crlf(fmt.Sprintf("From: win%d@prize.home.arpa\nTo: me@home.arpa\nSubject: winner %d\nMIME-Version: 1.0\nContent-Type: text/plain; charset=UTF-8\nContent-Transfer-Encoding: 8bit\n\n無料プレゼント当選 http://prize.home.arpa/%d\n", i, i, i))
}

func Ham(i int) string {
	return crlf(fmt.Sprintf("From: yamada@work.home.arpa\nTo: me@home.arpa\nSubject: minutes %d\nMIME-Version: 1.0\nContent-Type: text/plain; charset=UTF-8\nContent-Transfer-Encoding: 8bit\n\n打ち合わせの議事録と資料 %d\n", i, i))
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// Write は dir に spam.toml を書き、設定とデータベースのパスを返す。
func Write(t *testing.T, dir, conf string) (config, db string) {
	t.Helper()
	config, db = filepath.Join(dir, spam.FileName), filepath.Join(dir, spam.DBName)
	if err := os.WriteFile(config, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	return config, db
}

// New は conf の設定のフィルタを作り、迷惑と正常を n 通ずつ学ばせる。
func New(t *testing.T, conf string, n int) *spam.Filter {
	t.Helper()
	config, db := Write(t, t.TempDir(), conf)
	f := spam.New(spam.Options{ConfigPath: config, DB: db})
	t.Cleanup(func() { f.Close() })
	Train(t, f, n)
	return f
}

// Train は迷惑と正常を n 通ずつ学ばせる。
func Train(t *testing.T, f *spam.Filter, n int) {
	t.Helper()
	for i := range n {
		for isSpam, raw := range map[bool]string{true: Spam(i), false: Ham(i)} {
			if _, err := f.Learn(context.Background(), strings.NewReader(raw), isSpam); err != nil {
				t.Fatal(err)
			}
		}
	}
}
