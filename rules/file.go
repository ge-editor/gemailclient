package rules

import (
	"os"
	"sync"
	"time"
)

// Source は規則のファイル。Get は変わったとき（更新時刻・大きさ）だけ読み直す。読めないときは前の
// 規則のまま使い、GetErr にその理由を返す（壊れた規則で INBOX に置かれるより、前の規則で振り分ける方がよい）。
// ファイルが無ければ規則なし。どのゴルーチンからでも呼べる。
type Source struct {
	Path string // "" か "off" なら使わない
	// OnLoad は読み直したとき（err は読めなかった理由。nil なら読めた）に呼ばれる（ログ用。nil でもよい）。
	OnLoad func(r *Rules, err error)

	mu    sync.Mutex
	r     *Rules
	err   error
	mtime time.Time
	size  int64
	seen  bool
}

// Get は今の規則（無ければ nil）を返す。
func (f *Source) Get() *Rules {
	r, _ := f.GetErr()
	return r
}

// GetErr は今の規則と、最後に読めなかった理由（読めていれば nil）を返す。
func (f *Source) GetErr() (*Rules, error) {
	if f == nil || f.Path == "" || f.Path == "off" {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	fi, err := os.Stat(f.Path)
	if err != nil {
		f.r, f.err, f.seen, f.mtime, f.size = nil, nil, true, time.Time{}, 0 // 無い（消した）：規則なし
		return nil, nil
	}
	if f.seen && fi.ModTime().Equal(f.mtime) && fi.Size() == f.size {
		return f.r, f.err
	}
	f.seen, f.mtime, f.size = true, fi.ModTime(), fi.Size()
	r, err := Load(f.Path)
	if err != nil {
		f.err = err
	} else {
		f.r, f.err = r, nil
	}
	if f.OnLoad != nil {
		f.OnLoad(r, err)
	}
	return f.r, f.err
}

// NeedsHeaders は、header の条件を使う規則があるなら true
// （呼ぶ側はそのときだけ全部のヘッダを取ればよい）。
func (r *Rules) NeedsHeaders() bool {
	if r == nil {
		return false
	}
	for _, ru := range r.list {
		for _, c := range append(append([]cond(nil), ru.cond...), ru.unless...) {
			if c.field == "header" {
				return true
			}
		}
	}
	return false
}
