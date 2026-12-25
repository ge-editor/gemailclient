package imapprovider

import (
	"mime"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-message/charset"

	"github.com/ge-editor/gemailclient/mailcore/subject"
)

// ---- SORT（RFC 5256）----
//
// 並べるための値はキャッシュ（cache.go）から取る。ARRIVAL は受信日時（INTERNALDATE）、DATE は Date
// ヘッダ（無い・読めなければ受信日時）、FROM・TO・CC は最初のアドレスの addr-mailbox（@ の前）、
// SUBJECT は基本の件名（Re: などの接頭辞と頭の [タグ] を除き、encoded-word を解いて小文字にした
// もの。mailcore/subject.Base）、SIZE は RFC822.SIZE。比べて同じなら通し番号の小さい順（RFC 5256）。

var subjectDecoder = &mime.WordDecoder{CharsetReader: charset.Reader}

// sortItem は並べる 1 通。
type sortItem struct {
	m      *message
	seqNum uint32
	num    uint32 // 返す番号（通し番号か UID）
	keys   []any  // 並べる値（time.Time・string・int64）
}

func (s *session) Sort(kind imapserver.NumKind, criteria *imap.SearchCriteria, sortCriteria []imapserver.SortCriterion) ([]uint32, error) {
	v := s.view
	mb := v.mb
	mb.mu.Lock()
	defer mb.mu.Unlock()
	v.staticCriteria(criteria)
	var items []*sortItem
	for i, m := range mb.msgs {
		seqNum := v.tracker.EncodeSeqNum(uint32(i + 1))
		if !(&searchCtx{mb: mb, m: m}).match(seqNum, criteria) {
			continue
		}
		it := &sortItem{m: m, seqNum: seqNum, num: uint32(m.uid)}
		if kind == imapserver.NumKindSeq {
			if seqNum == 0 {
				continue
			}
			it.num = seqNum
		}
		for _, c := range sortCriteria {
			it.keys = append(it.keys, mb.sortKeyLocked(m, c.Key))
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(a, b int) bool {
		x, y := items[a], items[b]
		for k, c := range sortCriteria {
			r := compareKey(x.keys[k], y.keys[k])
			if c.Reverse {
				r = -r
			}
			if r != 0 {
				return r < 0
			}
		}
		return x.seqNum < y.seqNum
	})
	out := make([]uint32, len(items))
	for i, it := range items {
		out[i] = it.num
	}
	return out, nil
}

// sortKeyLocked は m の並べる値。
func (mb *mailbox) sortKeyLocked(m *message, key imapserver.SortKey) any {
	switch key {
	case imapserver.SortKeyArrival:
		return mb.dateLocked(m).UTC()
	case imapserver.SortKeySize:
		return mb.sizeLocked(m)
	}
	info, err := mb.infoLocked(m)
	if err != nil || info.Env == nil {
		if key == imapserver.SortKeyDate {
			return mb.dateLocked(m).UTC()
		}
		return ""
	}
	env := info.Env
	switch key {
	case imapserver.SortKeyDate:
		if env.Date.IsZero() {
			return info.date().UTC()
		}
		return env.Date.UTC()
	case imapserver.SortKeyFrom:
		return firstMailbox(env.From)
	case imapserver.SortKeyTo:
		return firstMailbox(env.To)
	case imapserver.SortKeyCc:
		return firstMailbox(env.Cc)
	case imapserver.SortKeySubject:
		s := env.Subject
		if d, err := subjectDecoder.DecodeHeader(s); err == nil {
			s = d
		}
		return subject.Base(s)
	}
	return ""
}

func firstMailbox(l []imap.Address) string {
	if len(l) == 0 {
		return ""
	}
	return strings.ToLower(l[0].Mailbox)
}

func compareKey(a, b any) int {
	switch a := a.(type) {
	case time.Time:
		return a.Compare(b.(time.Time))
	case int64:
		switch bb := b.(int64); {
		case a < bb:
			return -1
		case a > bb:
			return 1
		}
		return 0
	case string:
		return strings.Compare(a, b.(string))
	}
	return 0
}
