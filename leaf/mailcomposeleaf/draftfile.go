package mailcomposeleaf

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/compose"
)

// 下書きのファイル（compose/<名前>.eml）は RFC 822 風のテキスト：ヘッダ、空行、本文。
//
//	From: 山田 太郎 <me@example.jp>
//	To: 佐藤 <sato@example.jp>, kato@example.jp
//	Cc:
//	Bcc:
//	Subject: 見積もりの件
//	Attach: /home/me/doc/見積書.pdf
//
//	本文
//
// ヘッダの名前は大文字・小文字を区別しない。空白で始まる行は前のヘッダの続き。
// Attach は 1 行に 1 つ（行を消せば外れる）。Reply-To・Importance（high・normal・low）・
// Disposition-Notification-To（開封通知の送り先）も書ける。返信元・
// In-Reply-To・References・保存した下書きの ID などは、本文を汚さないよう同じ名前の
// .json（meta）に持つ。

// meta は下書きのテキストに書かないもの。
type meta struct {
	Account         mailcore.AccountID `json:"account"`
	Kind            mailcore.DraftKind `json:"kind"`
	InReplyTo       mailcore.MessageID `json:"inReplyTo,omitempty"`
	InReplyToHeader string             `json:"inReplyToHeader,omitempty"`
	References      []string           `json:"references,omitempty"`
	// Draft は Drafts メールボックスに保存した版（次に保存・送信するときに消す）。
	Draft mailcore.MessageID `json:"draft,omitempty"`
	// Attachments は名前・種類を覚えておく添付（転送で書き出したものなど）。Path で引く。
	Attachments []mailcore.DraftAttachment `json:"attachments,omitempty"`
	// Auto は自動で入れたもの（auto.go）。Drafts から開いた下書きには無い。
	Auto *autoState `json:"auto,omitempty"`
}

func metaOf(d mailcore.Draft) meta {
	return meta{Account: d.Account, Kind: d.Kind, InReplyTo: d.InReplyTo, InReplyToHeader: d.InReplyToHeader,
		References: d.References, Attachments: d.Attachments}
}

func (m meta) base() mailcore.Draft {
	return mailcore.Draft{Account: m.Account, Kind: m.Kind, InReplyTo: m.InReplyTo,
		InReplyToHeader: m.InReplyToHeader, References: m.References}
}

func metaPath(eml string) string { return strings.TrimSuffix(eml, filepath.Ext(eml)) + ".json" }

func readMeta(eml string) (meta, error) {
	var m meta
	b, err := os.ReadFile(metaPath(eml))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

// formatDraft は Draft を下書きのテキストにする。
func formatDraft(d mailcore.Draft) string {
	var b strings.Builder
	h := func(name, v string) { fmt.Fprintf(&b, "%s: %s\n", name, v) }
	h("From", compose.FormatAddress(d.From))
	h("To", compose.FormatAddresses(d.To))
	h("Cc", compose.FormatAddresses(d.Cc))
	h("Bcc", compose.FormatAddresses(d.Bcc))
	if len(d.ReplyTo) > 0 {
		h("Reply-To", compose.FormatAddresses(d.ReplyTo))
	}
	h("Subject", d.Subject)
	if d.Importance != mailcore.ImportanceNone {
		h("Importance", string(d.Importance))
	}
	if d.ReceiptTo.Address != "" {
		h("Disposition-Notification-To", compose.FormatAddress(d.ReceiptTo))
	}
	for _, a := range d.Attachments {
		if a.Path != "" {
			h("Attach", a.Path)
		}
	}
	b.WriteString("\n")
	b.WriteString(strings.TrimRight(d.Body, "\n"))
	b.WriteString("\n")
	return b.String()
}

// headerError は下書きのテキストの誤り。Line は 0 から数えた行。
type headerError struct {
	Line int
	Msg  string
}

func (e *headerError) Error() string { return e.Msg }

// headerNames は書けるヘッダ（表示用の綴り）。
var headerNames = map[string]string{"from": "From", "to": "To", "cc": "Cc", "bcc": "Bcc",
	"reply-to": "Reply-To", "subject": "Subject", "attach": "Attach",
	"importance": "Importance", "disposition-notification-to": "Disposition-Notification-To"}

// onceHeaders は 1 つしか書けないヘッダ。
var onceHeaders = map[string]bool{"from": true, "subject": true, "importance": true, "disposition-notification-to": true}

// header は 1 つのヘッダ（続きの行を含む）。
type header struct {
	name  string // 小文字
	value string
	line  int
}

// splitDraft はヘッダと本文に分ける。bodyLine は本文の最初の行（空行の次）。
func splitDraft(text string) (hs []header, body string, bodyLine int, herr *headerError) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			return hs, strings.Join(lines[i+1:], "\n"), i + 1, nil
		}
		if ln[0] == ' ' || ln[0] == '\t' {
			if len(hs) == 0 {
				return nil, "", 0, &headerError{i, i18n.T("compose.err.firstline")}
			}
			hs[len(hs)-1].value += " " + strings.TrimSpace(ln)
			continue
		}
		name, value, ok := strings.Cut(ln, ":")
		if !ok || strings.TrimSpace(name) == "" || strings.ContainsAny(strings.TrimSpace(name), " \t") {
			return nil, "", 0, &headerError{i, i18n.T("compose.err.notheader")}
		}
		hs = append(hs, header{strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(value), i})
	}
	return hs, "", len(lines), nil
}

// parseDraft は下書きのテキストを Draft にする。strict（送信）なら宛先と差出人の形も確かめる。
// accounts は差出人のアドレスからアカウントを決めるのに使う（合うものが無ければ m のまま）。
func parseDraft(text string, m meta, accounts []mailcore.Account, strict bool) (mailcore.Draft, *headerError) {
	d := m.base()
	hs, body, _, herr := splitDraft(text)
	if herr != nil {
		return d, herr
	}
	seen := map[string]int{}
	fromLine := -1
	for _, h := range hs {
		disp, ok := headerNames[h.name]
		if !ok {
			return d, &headerError{h.line, i18n.T("compose.err.unknownheader", "name", h.name)}
		}
		if onceHeaders[h.name] && seen[h.name] > 0 {
			return d, &headerError{h.line, i18n.T("compose.err.twice", "header", disp)}
		}
		seen[h.name]++
		switch h.name {
		case "from":
			fromLine = h.line
			as := compose.ParseAddresses(h.value)
			if len(as) > 1 {
				return d, &headerError{h.line, i18n.T("compose.err.onefrom")}
			}
			if len(as) == 1 {
				d.From = as[0]
			}
		case "to", "cc", "bcc", "reply-to":
			as := compose.ParseAddresses(h.value)
			if strict {
				for _, a := range as {
					if !validAddress(a.Address) {
						return d, &headerError{h.line, i18n.T("compose.err.badaddress", "header", disp, "address", a.Address)}
					}
				}
			}
			switch h.name {
			case "to":
				d.To = append(d.To, as...)
			case "cc":
				d.Cc = append(d.Cc, as...)
			case "bcc":
				d.Bcc = append(d.Bcc, as...)
			default:
				d.ReplyTo = append(d.ReplyTo, as...)
			}
		case "subject":
			d.Subject = h.value
		case "importance":
			v, ok := mailcore.ParseImportance(h.value)
			if !ok {
				return d, &headerError{h.line, i18n.T("compose.err.importance", "value", h.value)}
			}
			d.Importance = v
		case "disposition-notification-to":
			as := compose.ParseAddresses(h.value)
			if len(as) > 1 {
				return d, &headerError{h.line, i18n.T("compose.err.onereceipt")}
			}
			if len(as) == 1 {
				if strict && !validAddress(as[0].Address) {
					return d, &headerError{h.line, i18n.T("compose.err.badaddress", "header", disp, "address", as[0].Address)}
				}
				d.ReceiptTo = as[0]
			}
		case "attach":
			if h.value == "" {
				continue
			}
			path, err := ui.LocalPath(h.value) // パスか file:// の URL
			if err != nil {
				return d, &headerError{h.line, err.Error()}
			}
			st, err := os.Stat(path)
			if err != nil {
				return d, &headerError{h.line, i18n.T("compose.attach.missing", "path", h.value)}
			}
			if st.IsDir() {
				return d, &headerError{h.line, i18n.T("compose.attach.dir", "path", h.value)}
			}
			abs, _ := filepath.Abs(path)
			a := mailcore.DraftAttachment{Path: abs, Name: filepath.Base(abs)}
			for _, k := range m.Attachments {
				if k.Path == abs {
					a.Name, a.ContentType = k.Name, k.ContentType
				}
			}
			d.Attachments = append(d.Attachments, a)
		}
	}
	if strict && !validAddress(d.From.Address) {
		line := fromLine
		if line < 0 {
			line = 0
		}
		return d, &headerError{line, i18n.T("compose.err.badfrom")}
	}
	if a, ok := compose.AccountByAddress(accounts, d.From.Address, m.Account); ok {
		d.Account = a.ID
	}
	d.Body = strings.TrimRight(body, "\n")
	return d, nil
}

// headerLine は name（小文字）のヘッダの行。無ければヘッダの終わり（空行）の行。
func headerLine(text, name string) int {
	hs, _, bodyLine, _ := splitDraft(text)
	for _, h := range hs {
		if h.name == name {
			return h.line
		}
	}
	return max(0, bodyLine-1)
}

func validAddress(s string) bool {
	at := strings.LastIndexByte(s, '@')
	return at > 0 && at < len(s)-1 && !strings.ContainsAny(s, " \t<>,;\"")
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
