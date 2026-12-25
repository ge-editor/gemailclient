package spam

import (
	"math"
	"sort"
)

// 最初の値は bogofilter の既定値（bogofilter.cf の robs・robx・min_dev）。
const (
	robS       = 0.0178 // 学習の少ない語を robX に寄せる強さ
	robX       = 0.52   // 初めて見る語の確率
	minDev     = 0.375  // 0.5 からこれだけ離れた語だけを使う
	maxClues   = 150    // 点数に使う語の上限
	spamCutoff = 0.99
	hamCutoff  = 0.45
)

// count はその語を含む学習したメールの数。
type count struct{ spam, ham int }

// Clue は判定に使った語。
type Clue struct {
	Token string
	P     float64 // 迷惑メールらしさ（0〜1）
	Spam  int     // 迷惑として学んだメールのうち、この語のある数
	Ham   int     // 正常として学んだメールのうち、この語のある数
}

// prob は語の確率（Robinson の f(w)）。
func prob(c count, total count) float64 {
	n := float64(c.spam + c.ham)
	var b, g float64
	if total.spam > 0 {
		b = float64(c.spam) / float64(total.spam)
	}
	if total.ham > 0 {
		g = float64(c.ham) / float64(total.ham)
	}
	if n == 0 || b+g == 0 {
		return robX
	}
	return (robS*robX + n*b/(b+g)) / (robS + n)
}

// score は語の確率を Fisher の方法で 1 つの点数にする。1 に近いほど迷惑メール、手がかりが無ければ 0.5。
// 使った語も、効いた順に返す。
func score(tokens []string, counts map[string]count, total count) (float64, []Clue) {
	var clues []Clue
	for _, t := range tokens {
		c, ok := counts[t]
		if !ok {
			continue // 初めて見る語（robX）は 0.5 に近いので使わない
		}
		if p := prob(c, total); math.Abs(p-0.5) >= minDev {
			clues = append(clues, Clue{Token: t, P: p, Spam: c.spam, Ham: c.ham})
		}
	}
	sort.Slice(clues, func(i, j int) bool {
		a, b := math.Abs(clues[i].P-0.5), math.Abs(clues[j].P-0.5)
		if a != b {
			return a > b
		}
		return clues[i].Token < clues[j].Token
	})
	if len(clues) > maxClues {
		clues = clues[:maxClues]
	}
	if len(clues) == 0 {
		return 0.5, nil
	}
	var lnP, lnQ float64
	for _, c := range clues {
		lnP += math.Log(c.P)
		lnQ += math.Log(1 - c.P)
	}
	k := len(clues)
	return (1 + chi2Q(-2*lnP, k) - chi2Q(-2*lnQ, k)) / 2, clues
}

// chi2Q は自由度 2k のカイ二乗分布の上側確率。
func chi2Q(x float64, k int) float64 {
	m := x / 2
	// 項を対数で持つ：m が大きいと exp(-m) が 0 になってしまう
	lt := -m
	sum := math.Exp(lt)
	for i := 1; i < k; i++ {
		lt += math.Log(m / float64(i))
		sum += math.Exp(lt)
	}
	return math.Min(sum, 1)
}
