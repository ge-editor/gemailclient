package i18n

import (
	"strconv"
	"time"
	"unicode/utf8"
)

// ShortDate は一覧の日付：今日なら時刻、今年なら月日と時刻、それより前なら年月日（ローカル時刻）。
//
//	ja: 15:04 / 01/02 15:04 / 2006/01/02
//	en: 15:04 / Jan 02 15:04 / 2006-01-02
func ShortDate(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t, now = t.Local(), now.Local()
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return t.Format(lookup("date.today"))
	case t.Year() == now.Year():
		return t.Format(lookup("date.thisyear"))
	}
	return t.Format(lookup("date.older"))
}

// ShortDateWidth は ShortDate の最も長い形の桁数（一覧の日付の列の幅）。
func ShortDateWidth() int {
	sample := time.Date(2006, 12, 28, 23, 59, 0, 0, time.UTC)
	w := 0
	for _, id := range []string{"date.today", "date.thisyear", "date.older"} {
		w = max(w, utf8.RuneCountInString(sample.Format(lookup(id))))
	}
	return w
}

// LongDate は本文の Date：年月日・曜日・時刻（ローカル時刻）に、元の時差を「(+0900)」のように添える
// （どの時間帯で書かれたかが分かるように）。
//
//	ja: 2026/12/21（月）15:04 (+0900)
//	en: Mon, 2026-12-21 15:04 (+0900)
func LongDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	l := t.Local()
	s := T("date.long", "date", l.Format(lookup("date.long.date")), "weekday", Weekday(l.Weekday()), "time", l.Format("15:04"))
	return s + " (" + t.Format("-0700") + ")"
}

// MediumDate は引用・転送の見出しの日時（曜日なし、ローカル時刻）。
//
//	ja: 2006/01/02 15:04
//	en: 2006-01-02 15:04
func MediumDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format(lookup("date.medium"))
}

// Weekday は曜日の短い名前（ja: 月、en: Mon）。
func Weekday(d time.Weekday) string { return lookup("weekday." + strconv.Itoa(int(d))) }

// Count は件数（ja: 3 件、en: 3 messages。1 なら en は 1 message）。
func Count(n int) string { return Tn("count.messages", n) }

// Size は大きさを短く表す（1.2K、3.4M。言語によらない）。
func Size(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1000:
		return strconv.FormatInt(n, 10) + "B"
	case n < 1000*1000:
		return fmt1(float64(n)/1024) + "K"
	case n < 1000*1000*1000:
		return fmt1(float64(n)/1024/1024) + "M"
	}
	return fmt1(float64(n)/1024/1024/1024) + "G"
}

func fmt1(f float64) string {
	if f >= 10 {
		return strconv.FormatInt(int64(f+0.5), 10)
	}
	t := int64(f*10 + 0.5)
	return strconv.FormatInt(t/10, 10) + "." + strconv.FormatInt(t%10, 10)
}
