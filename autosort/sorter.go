package autosort

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/junk"
	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/rules"
	"github.com/ge-editor/gemailclient/spam"
)

// Options は Sorter の設定。
type Options struct {
	Core mailcore.Core
	// Rules は今の規則（呼ぶたびにファイルが変わったか見る rules.Source.Get など）。
	Rules func() *rules.Rules
	// Spam は手元の迷惑メールのフィルタ（nil なら使わない）。規則が行き先を決めなかった新着に当てる。
	Spam *spam.Filter
	// Accounts は新着に規則を当てるアカウント（gemail では外部 IMAP のもの。Provider のアカウントは
	// Provider が POP3 で取り込むときに当てる）。
	Accounts []mailcore.AccountID
	// Skip が true を返した新着には当てない（undo.History.Returned：元に戻したメールをまた動かさない）。
	// nil なら全部に当てる。
	Skip func(mailcore.Summary) bool
	// StateDir は状態ディレクトリ（<StateDir>/<アカウント>/autosort.json に印を置く）。
	StateDir string
	Logger   *log.Logger
	// OnApply は振り分けたとき（1 通以上）に呼ばれる（エコー行に出すなど。どのゴルーチンからも呼ばれる）。
	OnApply func(account mailcore.AccountID, p Plan, r Result)
	// MaxCatchUp は 1 回に見る新しいメールの上限（既定 1000）。
	MaxCatchUp int
}

// Sorter は新着に規則を当てる。
type Sorter struct {
	opt    Options
	cancel context.CancelFunc
	wg     sync.WaitGroup
	kick   map[mailcore.AccountID]chan struct{}
}

// Start は Sorter を動かす。Close で止める。
func Start(opt Options) *Sorter {
	if opt.Logger == nil {
		opt.Logger = log.New(os.Stderr, "autosort: ", log.LstdFlags)
	}
	if opt.MaxCatchUp <= 0 {
		opt.MaxCatchUp = 1000
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sorter{opt: opt, cancel: cancel, kick: map[mailcore.AccountID]chan struct{}{}}
	if len(opt.Accounts) == 0 {
		return s
	}
	events, stop := opt.Core.Subscribe(mailcore.EventFilter{Accounts: opt.Accounts})
	for _, a := range opt.Accounts {
		ch := make(chan struct{}, 1)
		ch <- struct{}{} // 起動したとき：止まっていた間の分
		s.kick[a] = ch
		s.wg.Add(1)
		go s.loop(ctx, a, ch)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				switch ev.Kind {
				case mailcore.EventMessagesAdded, mailcore.EventResync, mailcore.EventAccountState:
					s.Kick(ev.Account)
				}
			}
		}
	}()
	return s
}

// Kick はアカウントの新着を調べる（たまっていれば 1 回にまとめる）。
func (s *Sorter) Kick(a mailcore.AccountID) {
	if ch := s.kick[a]; ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Close は止めて、動いている振り分けが終わるのを待つ。
func (s *Sorter) Close() {
	if s == nil {
		return
	}
	s.cancel()
	s.wg.Wait()
}

func (s *Sorter) loop(ctx context.Context, a mailcore.AccountID, kick <-chan struct{}) {
	defer s.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-kick:
		}
		if err := s.catchUp(ctx, a); err != nil && ctx.Err() == nil {
			k := mailcore.KindOf(err)
			if k != mailcore.KindUnavailable && k != mailcore.KindAuth {
				s.opt.Logger.Printf("%s: autosort: %v", a, err)
			}
		}
	}
}

// mark はどこまで当てたかの印：当てた中で一番新しい到着時刻と、その時刻のメールの ID。
type mark struct {
	Date time.Time            `json:"date"`
	IDs  []mailcore.MessageID `json:"ids"`
}

func (s *Sorter) markPath(a mailcore.AccountID) string {
	return filepath.Join(s.opt.StateDir, string(a), "autosort.json")
}

func (s *Sorter) loadMark(a mailcore.AccountID) (*mark, error) {
	b, err := os.ReadFile(s.markPath(a))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m mark
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, nil // 壊れている：初めてと同じに扱う（今あるものには当てない）
	}
	return &m, nil
}

func (s *Sorter) saveMark(a mailcore.AccountID, m mark) error {
	p := s.markPath(a)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	b, _ := json.Marshal(m)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// catchUp は INBOX の、印より新しいメールに規則を当てる。
func (s *Sorter) catchUp(ctx context.Context, a mailcore.AccountID) error {
	inbox, err := s.opt.Core.SpecialMailbox(ctx, a, mailcore.UseInbox)
	if err != nil {
		return err
	}
	m, err := s.loadMark(a)
	if err != nil {
		return err
	}
	if m == nil {
		// 初めて：今あるメールには当てず、印だけ置く
		page, err := s.opt.Core.List(ctx, inbox, mailcore.ListQuery{Sort: mailcore.SortArrival, Descending: true, Limit: 50})
		if err != nil {
			return err
		}
		return s.saveMark(a, newMark(mark{}, page.Items))
	}
	known := map[mailcore.MessageID]bool{}
	for _, id := range m.IDs {
		known[id] = true
	}
	var fresh []mailcore.Summary // 新しい順
	for off := 0; len(fresh) < s.opt.MaxCatchUp; off += 100 {
		page, err := s.opt.Core.List(ctx, inbox, mailcore.ListQuery{Sort: mailcore.SortArrival, Descending: true, Offset: off, Limit: 100})
		if err != nil {
			return err
		}
		stop := len(page.Items) == 0
		for _, it := range page.Items {
			if known[it.ID] || it.InternalDate.Before(m.Date) {
				stop = true
				break
			}
			fresh = append(fresh, it)
		}
		if stop || off+len(page.Items) >= page.Total {
			break
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	// 古い順に当てる
	for i, j := 0, len(fresh)-1; i < j; i, j = i+1, j-1 {
		fresh[i], fresh[j] = fresh[j], fresh[i]
	}
	todo := fresh
	if s.opt.Skip != nil {
		todo = slices.DeleteFunc(slices.Clone(fresh), s.opt.Skip)
	}
	var r *rules.Rules
	if s.opt.Rules != nil {
		r = s.opt.Rules()
	}
	var judge func(context.Context, *boxes, mailcore.Summary, *rules.Actions)
	if s.opt.Spam.Enabled() {
		judge = s.judge
	}
	plan, err := makePlan(ctx, s.opt.Core, r, a, todo, judge)
	if err != nil {
		return err
	}
	if len(plan.Items) > 0 {
		res := Apply(ctx, s.opt.Core, plan)
		for _, it := range plan.Items {
			s.opt.Logger.Printf("%s: autosort %v: %q → %s", a, it.Actions.Matched, it.Subject, Describe(it.Actions))
		}
		if res.Err != nil {
			s.opt.Logger.Printf("%s: autosort: %d failed: %v", a, res.Failed, res.Err)
		}
		if s.opt.OnApply != nil && worthTelling(plan) {
			s.opt.OnApply(a, plan, res)
		}
	}
	return s.saveMark(a, newMark(*m, fresh))
}

// judge は迷惑メールのフィルタを当て、動作に印と移動を足す。読めない・判定できないときは受信箱に残す。
func (s *Sorter) judge(ctx context.Context, b *boxes, m mailcore.Summary, a *rules.Actions) {
	if m.Has(mailcore.KeywordNotJunk) || m.Has(mailcore.KeywordJunk) {
		return // 利用者（かほかの端末）がもう答えを出している
	}
	rep, err := s.opt.Spam.ExplainMessage(ctx, s.opt.Core, m.ID)
	if err != nil {
		if ctx.Err() == nil {
			s.opt.Logger.Printf("%s: %q: %v", b.account, m.Envelope.Subject, err)
		}
		return
	}
	s.opt.Logger.Printf("%s: %q: %v", b.account, m.Envelope.Subject, rep.Verdict)
	if k := rep.Keyword(); k != "" {
		a.Keywords = append(a.Keywords, string(k))
		a.Matched = append(a.Matched, spamMatched)
	}
	if rep.Move {
		a.Move = junk.MailboxName
		if p := b.junkPath(ctx); len(p) > 0 {
			a.Move = strings.Join(p, "/")
		}
	}
}

// spamMatched はフィルタの付けた動作を、合った規則の名前の列で見分ける名前。
const spamMatched = "(spam filter)"

// worthTelling は、振り分けたことを画面に出すか。フィルタが印を付けただけなら、一覧の印で分かるので出さない。
func worthTelling(p Plan) bool {
	for _, it := range p.Items {
		if it.Actions.Move != "" || len(it.Actions.Matched) != 1 || it.Actions.Matched[0] != spamMatched {
			return true
		}
	}
	return false
}

// newMark は印を進める：items の中で一番新しい到着時刻と、その時刻のメール（前の印と同じ時刻なら前の ID も）。
func newMark(old mark, items []mailcore.Summary) mark {
	m := old
	for _, it := range items {
		switch {
		case it.InternalDate.After(m.Date):
			m.Date, m.IDs = it.InternalDate, []mailcore.MessageID{it.ID}
		case it.InternalDate.Equal(m.Date):
			m.IDs = append(m.IDs, it.ID)
		}
	}
	if len(m.IDs) > 200 {
		m.IDs = m.IDs[len(m.IDs)-200:]
	}
	return m
}

// Describe は動作を「行き先 +seen +flagged +$kw」のように書く（ログ用）。
func Describe(a rules.Actions) string {
	s := a.Move
	add := func(x string) {
		if s != "" {
			s += " "
		}
		s += x
	}
	if a.Seen != nil {
		if *a.Seen {
			add("+seen")
		} else {
			add("-seen")
		}
	}
	if a.Flagged != nil {
		if *a.Flagged {
			add("+flagged")
		} else {
			add("-flagged")
		}
	}
	for _, k := range a.Keywords {
		add("+" + k)
	}
	return s
}
