package maildir

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	gomaildir "github.com/emersion/go-maildir"
)

// Maildir のフラグ（ファイル名の ":2," の後ろの大文字）。go-maildir の定数と同じ値。
const (
	FlagDraft   = byte(gomaildir.FlagDraft)   // 'D' \Draft
	FlagFlagged = byte(gomaildir.FlagFlagged) // 'F' \Flagged
	FlagPassed  = byte(gomaildir.FlagPassed)  // 'P' 転送済み（Dovecot は IMAP のフラグに対応させない）
	FlagReplied = byte(gomaildir.FlagReplied) // 'R' \Answered
	FlagSeen    = byte(gomaildir.FlagSeen)    // 'S' \Seen
	FlagTrashed = byte(gomaildir.FlagTrashed) // 'T' \Deleted
)

// systemFlags は IMAP のシステムフラグと Maildir の文字の対応（Dovecot と同じ）。
var systemFlags = map[string]byte{
	`\Draft`:    FlagDraft,
	`\Flagged`:  FlagFlagged,
	`\Answered`: FlagReplied,
	`\Seen`:     FlagSeen,
	`\Deleted`:  FlagTrashed,
}

// SystemFlagLetter は IMAP のシステムフラグ（大文字小文字は区別しない）の Maildir の文字を返す。
func SystemFlagLetter(flag string) (byte, bool) {
	for k, v := range systemFlags {
		if strings.EqualFold(k, flag) {
			return v, true
		}
	}
	return 0, false
}

// SystemFlagName は Maildir の文字に対応する IMAP のシステムフラグを返す（P などは無い）。
func SystemFlagName(letter byte) (string, bool) {
	for k, v := range systemFlags {
		if v == letter {
			return k, true
		}
	}
	return "", false
}

const infoSep = ":2,"

// Filename は Maildir のファイル名を分解したもの。
//
//	1797505828.M934211P21444.host1,S=255,W=265:2,STa
//	└──────────── Base ──────────────────────┘    └ Info（フラグ＋キーワード）
//	└────── Unique ─────────────┘
//
// Base は dovecot-uidlist の行の名前と一致する（go-maildir の Message.Key() とも同じ）。
type Filename struct {
	Base    string
	Info    string // ":2," の後ろ。HasInfo が false なら空
	HasInfo bool   // ":2," がある（new/ のファイルには無いのが普通）
}

// ParseFilename はファイル名（パスではなく名前）を分解する。
// ":2," 以外の情報部（":1,…" など）を持つ名前は、全体を Base として扱う（Dovecot と同じく情報部なし）。
func ParseFilename(name string) Filename {
	if i := strings.LastIndex(name, infoSep); i >= 0 {
		return Filename{Base: name[:i], Info: name[i+len(infoSep):], HasInfo: true}
	}
	return Filename{Base: name}
}

// String はファイル名に戻す。
func (f Filename) String() string {
	if !f.HasInfo {
		return f.Base
	}
	return f.Base + infoSep + f.Info
}

// Unique は Base の最初の "," より前（一意名）。
func (f Filename) Unique() string {
	u, _, _ := strings.Cut(f.Base, ",")
	return u
}

// field は Base の ",X=値" を探す。
func (f Filename) field(key byte) (int64, bool) {
	parts := strings.Split(f.Base, ",")
	for _, p := range parts[1:] {
		if len(p) > 2 && p[0] == key && p[1] == '=' {
			n, err := strconv.ParseInt(p[2:], 10, 64)
			if err == nil && n >= 0 {
				return n, true
			}
		}
	}
	return 0, false
}

// Size は ",S=" の値（ファイルの実サイズ）。無ければ false。
func (f Filename) Size() (int64, bool) { return f.field('S') }

// VirtualSize は ",W=" の値（改行を CRLF にしたサイズ = IMAP の RFC822.SIZE）。無ければ false。
func (f Filename) VirtualSize() (int64, bool) { return f.field('W') }

// Flags は Info の大文字（Maildir のフラグ）を返す。
func (f Filename) Flags() string {
	var b []byte
	for i := 0; i < len(f.Info); i++ {
		if c := f.Info[i]; c >= 'A' && c <= 'Z' {
			b = append(b, c)
		}
	}
	return string(b)
}

// KeywordLetters は Info の小文字（キーワードの文字 a〜z）を返す。
func (f Filename) KeywordLetters() string {
	var b []byte
	for i := 0; i < len(f.Info); i++ {
		if c := f.Info[i]; c >= 'a' && c <= 'z' {
			b = append(b, c)
		}
	}
	return string(b)
}

// Has は Info に文字 c があるか。
func (f Filename) Has(c byte) bool { return strings.IndexByte(f.Info, c) >= 0 }

// WithInfo は Info を letters（フラグとキーワードの文字）に置き換えたファイル名を返す。
// 文字は Dovecot と同じく、重複を除いて ASCII 順（大文字が先）に並べる。
func (f Filename) WithInfo(letters string) Filename {
	return Filename{Base: f.Base, Info: normalizeInfo(letters), HasInfo: true}
}

func normalizeInfo(letters string) string {
	b := []byte(letters)
	sort.Slice(b, func(i, j int) bool { return b[i] < b[j] })
	out := b[:0]
	for i, c := range b {
		if (c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') && (i == 0 || c != b[i-1]) {
			out = append(out, c)
		}
	}
	return string(out)
}

var deliveryCounter atomic.Uint32

// NewBase は Dovecot と同じ形の Base を作る:
//
//	<秒>.M<マイクロ秒>P<PID>[Q<連番>].<ホスト名>,S=<size>,W=<vsize>
//
// size・vsize が負なら付けない。ホスト名の "/" と ":" は Dovecot と同じく \057・\072 にする。
func NewBase(now time.Time, size, vsize int64) string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "localhost"
	}
	host = strings.ReplaceAll(host, "/", `\057`)
	host = strings.ReplaceAll(host, ":", `\072`)
	unique := fmt.Sprintf("%d.M%dP%d", now.Unix(), now.Nanosecond()/1000, os.Getpid())
	if n := deliveryCounter.Add(1); n > 1 {
		// 同じプロセスが同じマイクロ秒に複数作っても衝突しないように（Dovecot の Q と同じ考え）
		unique += fmt.Sprintf("Q%d", n)
	}
	b := unique + "." + host
	if size >= 0 {
		b += fmt.Sprintf(",S=%d", size)
	}
	if vsize >= 0 {
		b += fmt.Sprintf(",W=%d", vsize)
	}
	return b
}
