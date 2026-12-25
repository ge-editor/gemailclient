package mailcomposeleaf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 添付は続けて選べ、次は前に選んだディレクトリから始まる。Attach: の行で Alt+o・Alt+s。
func TestAttachOpenSave(t *testing.T) {
	e, _, _, l := setup(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "見積書.pdf"), filepath.Join(dir, "run.sh")
	os.WriteFile(a, []byte("%PDF-1.4"), 0o600)
	os.WriteFile(b, []byte("#!/bin/sh\n"), 0o700)
	defer func(w func() (string, error), d1, d2 string) { Getwd, LastAttachDir, LastSaveDir = w, d1, d2 }(Getwd, LastAttachDir, LastSaveDir)
	LastAttachDir, LastSaveDir = "", ""
	Getwd = func() (string, error) { return dir, nil }

	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	e.Prompt.Answers = []string{a, b, "\x00"} // 2 つ選んで C-g
	keys(l, "Ctrl+C", "Ctrl+A")
	asked := e.Prompt.Asked
	if len(asked) != 3 || asked[0] != "添付するファイル: ["+dir+"/]" || asked[1] != "続けて添付するファイル（C-g で終わる）: ["+dir+"/]" {
		t.Fatalf("asked %q", asked)
	}
	text := l.Text()
	if !strings.Contains(text, "Attach: "+a+"\nAttach: "+b+"\n") {
		t.Fatalf("attach lines:\n%s", text)
	}

	var opened []string
	defer func(o func(string) error) { Opener = o }(Opener)
	Opener = func(p string) error { opened = append(opened, p); return nil }
	// Alt+o：Attach: の行のファイルを開く
	l.GotoLine(row(l, "Attach: "+a), 0)
	if h := l.hints(); len(h) < 2 || h[0].Key != "M-o" || h[1].Key != "M-s" {
		t.Errorf("hints on an Attach line: %+v", h)
	}
	keys(l, "Alt+o")
	if len(opened) != 1 || opened[0] != a {
		t.Fatalf("opened %q", opened)
	}
	// 実行できるファイルは確かめる（いいえなら開かない）
	e.Prompt.Yes = false
	l.GotoLine(row(l, "Attach: "+b), 0)
	keys(l, "Alt+o")
	if len(opened) != 1 || !strings.HasSuffix(e.Prompt.Asked[len(e.Prompt.Asked)-1], "run.sh は実行できるファイルかもしれません。開きますか? ") {
		t.Errorf("risky: opened %q asked %q", opened, e.Prompt.Asked)
	}

	// Alt+s：別の場所に保存（ディレクトリなら同じ名前で）。あれば上書きを確かめる
	out := t.TempDir()
	l.GotoLine(row(l, "Attach: "+a), 0)
	e.Prompt.Answers = []string{out + "/"}
	keys(l, "Alt+s")
	if got, err := os.ReadFile(filepath.Join(out, "見積書.pdf")); err != nil || string(got) != "%PDF-1.4" {
		t.Fatalf("saved %q %v", got, err)
	}
	if LastSaveDir != out {
		t.Errorf("last save dir %q", LastSaveDir)
	}
	os.WriteFile(a, []byte("%PDF-2"), 0o600)
	e.Prompt.Answers, e.Prompt.Yes = []string{filepath.Join(out, "見積書.pdf")}, true
	keys(l, "Alt+s")
	if got, _ := os.ReadFile(filepath.Join(out, "見積書.pdf")); string(got) != "%PDF-2" {
		t.Errorf("overwrite %q", got)
	}
	if q := e.Prompt.Asked[len(e.Prompt.Asked)-1]; !strings.HasSuffix(q, "を上書きしますか? ") {
		t.Errorf("not asked to overwrite: %q", q)
	}
	// Attach: の行でなければ保存しない
	l.GotoLine(row(l, "Subject:"), 0)
	if h := l.hints(); h[0].Key == "M-o" {
		t.Errorf("hints off an Attach line: %+v", h)
	}
	keys(l, "Alt+s")
	if e.LastEcho() != "Attach: の行にカーソルを置いてください" {
		t.Errorf("echo %q", e.LastEcho())
	}

	// file:// の URL も Attach: に書ける
	edit(t, l, "Attach: "+a+"\n", "Attach: file://"+a+"\n")
	l.GotoLine(row(l, "Attach: file://"), 0)
	keys(l, "Alt+o")
	if len(opened) != 2 || opened[1] != a {
		t.Errorf("file url opened %q", opened)
	}
	d, herr := parseDraft(l.Text(), l.meta, nil, false)
	if herr != nil || len(d.Attachments) != 2 || d.Attachments[0].Path != a {
		t.Errorf("parse %+v %v", d.Attachments, herr)
	}
}
