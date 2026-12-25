package imapprovider

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// sortMails は SORT を試すメール（UID 1〜7）。
var sortMails = []struct{ from, to, subject, date, pad string }{
	{"Bob@example.com", "z@example.com", "Re: banana", "Thu, 17 Dec 2026 10:00:00 +0900", "xx"},                     // 1
	{"alice@example.com", "y@example.com", "apple", "Thu, 17 Dec 2026 00:30:00 +0000", ""},                          // 2：UTC では 1 と同じ 9:30 の後
	{"carol@example.com", "x@example.com", "[ml:12] Fwd: cherry", "Wed, 16 Dec 2026 23:00:00 -0500", "xxxxxx"},      // 3
	{"alice@example.com", "w@example.com", "=?UTF-8?B?RndkOiBBcHBsZQ==?=", "", "x"},                                 // 4：Date 無し（受信日時）
	{"dave@example.com", "", "Re: Re: date", "Thu, 17 Dec 2026 10:00:00 +0900", "xxxxxxxxxx"},                       // 5：1 と同じ日時
	{"=?UTF-8?B?5aSq6YOO?= <taro@example.jp>", "v@example.com", "durian", "Fri, 18 Dec 2026 09:00:00 +0900", "xxx"}, // 6
	{"", "u@example.com", "eggplant", "garbage date", "xxxxxxxx"},                                                   // 7：読めない Date
}

func sortMail(i int) string {
	m := sortMails[i]
	var b strings.Builder
	if m.from != "" {
		fmt.Fprintf(&b, "From: %s\r\n", m.from)
	}
	if m.to != "" {
		fmt.Fprintf(&b, "To: %s\r\n", m.to)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", m.subject)
	if m.date != "" {
		fmt.Fprintf(&b, "Date: %s\r\n", m.date)
	}
	fmt.Fprintf(&b, "Message-ID: <s%d@example.com>\r\n\r\nbody %s\r\n", i+1, m.pad)
	return b.String()
}

func appendSortMails(t *testing.T, c *imapclient.Client) {
	t.Helper()
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	for i := range sortMails {
		body := sortMail(i)
		// 受信日時は 7, 6, 5, ... の順に古くする（ARRIVAL と UID の順を違えるため）。4 だけ一番古い
		d := base.Add(-time.Duration(i) * time.Hour)
		if i == 3 {
			d = base.Add(-48 * time.Hour)
		}
		cmd := c.Append("INBOX", int64(len(body)), &imap.AppendOptions{Time: d})
		cmd.Write([]byte(body))
		cmd.Close()
		if _, err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
}

var sortCases = []struct {
	name string
	crit []imapclient.SortCriterion
}{
	{"ARRIVAL", []imapclient.SortCriterion{{Key: imapclient.SortKeyArrival}}},
	{"REVERSE ARRIVAL", []imapclient.SortCriterion{{Key: imapclient.SortKeyArrival, Reverse: true}}},
	{"DATE", []imapclient.SortCriterion{{Key: imapclient.SortKeyDate}}},
	{"REVERSE DATE", []imapclient.SortCriterion{{Key: imapclient.SortKeyDate, Reverse: true}}},
	{"FROM", []imapclient.SortCriterion{{Key: imapclient.SortKeyFrom}}},
	{"TO", []imapclient.SortCriterion{{Key: imapclient.SortKeyTo}}},
	{"SUBJECT", []imapclient.SortCriterion{{Key: imapclient.SortKeySubject}}},
	{"SIZE", []imapclient.SortCriterion{{Key: imapclient.SortKeySize}}},
	{"REVERSE SIZE", []imapclient.SortCriterion{{Key: imapclient.SortKeySize, Reverse: true}}},
	{"FROM DATE", []imapclient.SortCriterion{{Key: imapclient.SortKeyFrom}, {Key: imapclient.SortKeyDate, Reverse: true}}},
}

func runSorts(t *testing.T, c *imapclient.Client) map[string][]uint32 {
	t.Helper()
	out := map[string][]uint32{}
	for _, sc := range sortCases {
		nums, err := c.UIDSort(&imapclient.SortOptions{SearchCriteria: &imap.SearchCriteria{}, SortCriteria: sc.crit}).Wait()
		if err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		out[sc.name] = nums
	}
	// 検索の条件つき・通し番号
	nums, err := c.Sort(&imapclient.SortOptions{SearchCriteria: &imap.SearchCriteria{Larger: 100},
		SortCriteria: []imapclient.SortCriterion{{Key: imapclient.SortKeySubject, Reverse: true}}}).Wait()
	if err != nil {
		t.Fatal(err)
	}
	out["seq LARGER 100 REVERSE SUBJECT"] = nums
	return out
}

func TestSort(t *testing.T) {
	ts := startProvider(t, "", time.Hour)
	c := dial(t, ts.addr, nil)
	if !c.Caps().Has(imap.CapSort) {
		t.Fatal("SORT not advertised")
	}
	appendSortMails(t, c)
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	got := runSorts(t, c)
	want := map[string][]uint32{
		// 受信日時：4 が一番古く、あとは 7, 6, 5, 3, 2, 1
		"ARRIVAL":         {4, 7, 6, 5, 3, 2, 1},
		"REVERSE ARRIVAL": {1, 2, 3, 5, 6, 7, 4},
		// UTC：2=12/17 00:30、1・5=01:00、3=04:00、4（Date 無し：受信日時）・6=12/18 00:00、
		// 7（読めない Date：受信日時）=12/19 18:00。同じ値（1 と 5、4 と 6）は通し番号の小さい順
		"DATE":         {2, 1, 5, 3, 4, 6, 7},
		"REVERSE DATE": {7, 4, 6, 3, 1, 5, 2},
		// addr-mailbox：（無し）, alice, alice, bob, carol, dave, taro
		"FROM": {7, 2, 4, 1, 3, 5, 6},
		"TO":   {5, 7, 6, 4, 3, 2, 1},
		// 基本の件名：apple(2), apple(4, Fwd: を除く), banana, cherry([ml:12] Fwd: を除く), date, durian, eggplant
		"SUBJECT":      {2, 4, 1, 3, 5, 6, 7},
		"SIZE":         nil, // 下で確かめる
		"REVERSE SIZE": nil,
		"FROM DATE":    {7, 4, 2, 1, 3, 5, 6},
	}
	for name, w := range want {
		if w != nil && !reflect.DeepEqual(got[name], w) {
			t.Errorf("%s: got %v, want %v", name, got[name], w)
		}
	}
	// SIZE はメールの大きさの順
	msgs, _ := c.Fetch(imap.UIDSetNum(1, 2, 3, 4, 5, 6, 7), &imap.FetchOptions{UID: true, RFC822Size: true}).Collect()
	size := map[uint32]int64{}
	for _, m := range msgs {
		size[uint32(m.UID)] = m.RFC822Size
	}
	for i := 1; i < len(got["SIZE"]); i++ {
		if size[got["SIZE"][i-1]] > size[got["SIZE"][i]] {
			t.Errorf("SIZE order %v (%v)", got["SIZE"], size)
		}
	}
	t.Logf("%v", got)
}
