package ui

import (
	"sort"
	"strings"
	"sync/atomic"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

// SortMailboxes はメールボックスを窓に並べる順にする：INBOX・下書き・送信済み・アーカイブ・迷惑・ごみ箱、
// その後は名前順（子は最上位の親の順位に従う）。メールボックスの窓と移動先の選択で共通。
func SortMailboxes(out []mailcore.Mailbox) {
	rank := func(mb mailcore.Mailbox) int {
		switch mb.Use {
		case mailcore.UseInbox:
			return 0
		case mailcore.UseDrafts:
			return 1
		case mailcore.UseSent:
			return 2
		case mailcore.UseArchive:
			return 3
		case mailcore.UseJunk:
			return 4
		case mailcore.UseTrash:
			return 5
		}
		return 10
	}
	top := func(mb mailcore.Mailbox) mailcore.Mailbox {
		for _, x := range out {
			if len(x.Path) == 1 && len(mb.Path) > 0 && x.Path[0] == mb.Path[0] {
				return x
			}
		}
		return mb
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(top(out[i])), rank(top(out[j]))
		if ri != rj {
			return ri < rj
		}
		return lessPath(out[i].Path, out[j].Path)
	})
}

func lessPath(a, b []string) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if strings.EqualFold(a[i], "INBOX") {
				return true
			}
			if strings.EqualFold(b[i], "INBOX") {
				return false
			}
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// HasChildAfter は、並べた boxes の i 番目のすぐ後に子があるなら true。
func HasChildAfter(boxes []mailcore.Mailbox, i int) bool {
	if i+1 >= len(boxes) {
		return false
	}
	a, b := boxes[i].Path, boxes[i+1].Path
	if len(b) <= len(a) {
		return false
	}
	for k := range a {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

// MatchMailbox はメールボックスの窓の絞り込みと同じ一致：パス（「親/子」）に filter を含む
// （大文字小文字を区別しない）。
func MatchMailbox(mb mailcore.Mailbox, filter string) bool {
	f := strings.ToLower(filter)
	return strings.Contains(strings.ToLower(strings.Join(mb.Path, "/")), f) ||
		strings.Contains(strings.ToLower(MailboxPath(mb)), f)
}

// SpecialNames なら、役割のあるメールボックス（受信箱・下書き・送信済み・ゴミ箱・迷惑メール・アーカイブ）を
// 画面の言語の名前で出す（accounts.toml の [ui] special_names。既定 true）。サーバーの名前は絞り込みでも使える。
var SpecialNames atomic.Bool

func init() { SpecialNames.Store(true) }

// MailboxLabel はメールボックスの窓などに出す名前（役割があれば画面の言語の名前、無ければサーバーの名前）。
func MailboxLabel(mb mailcore.Mailbox) string {
	if SpecialNames.Load() && mb.Use != mailcore.UseNone {
		if s := i18n.T("folder." + strings.TrimPrefix(strings.ToLower(string(mb.Use)), "\\")); !strings.HasPrefix(s, "folder.") {
			return s
		}
	}
	return mb.Name()
}

// MailboxPath は階層をつないだ名前（最後だけ MailboxLabel）。
func MailboxPath(mb mailcore.Mailbox) string {
	if len(mb.Path) == 0 {
		return ""
	}
	return strings.Join(append(append([]string(nil), mb.Path[:len(mb.Path)-1]...), MailboxLabel(mb)), "/")
}

// 本文の窓の上限（[ui] body_limit・html_limit・raw_limit）。gemail が設定を読むたびに入れる。
var bodyLimit, htmlLimit, rawLimit atomic.Int64

func init() { SetLimits(1<<20, 2<<20, 1<<20) }

// SetLimits は本文・HTML・原文の上限を決める。
func SetLimits(body, html, raw int64) {
	bodyLimit.Store(body)
	htmlLimit.Store(html)
	rawLimit.Store(raw)
}

// Limits は本文・HTML・原文の上限。
func Limits() (body, html, raw int64) { return bodyLimit.Load(), htmlLimit.Load(), rawLimit.Load() }
