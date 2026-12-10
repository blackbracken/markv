// Package textdiff は、系列の差分（Myers のアルゴリズム）と、単語やトークンの列の差分を扱う。
package textdiff

// ChangeType は差分の種類。
type ChangeType int

const (
	Eq ChangeType = iota
	Del
	Ins
)

// Change は、同じ種類の変更が count 個続くことを表す。
type Change struct {
	Type  ChangeType
	Count int
}

// maxEditDistance は差分の計算量の上限。超えたら「全部削除して全部追加」に縮退する。
const maxEditDistance = 4000

func push(out []Change, t ChangeType, count int) []Change {
	if count <= 0 {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Type == t {
		out[n-1].Count += count
		return out
	}
	return append(out, Change{Type: t, Count: count})
}

// DiffSeq は Myers の O(ND) アルゴリズムによる系列の差分を返す。
// 要素は文字列として比較する（呼び出し側で比較用のキーに変換して渡す）。
func DiffSeq(a, b []string) []Change {
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	var out []Change
	out = push(out, Eq, start)
	for _, c := range myers(a[start:endA], b[start:endB]) {
		out = push(out, c.Type, c.Count)
	}
	out = push(out, Eq, len(a)-endA)
	return out
}

func myers(a, b []string) []Change {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 {
		return []Change{{Ins, m}}
	}
	if m == 0 {
		return []Change{{Del, n}}
	}

	max := n + m
	offset := max + 1
	v := make([]int32, 2*max+3)
	// trace[d] は d 回目の探索を始める前の v（k = -d-1 .. d+1 の範囲だけ保存する）
	var trace [][]int32
	found := -1
	limit := min(max, maxEditDistance)
	for d := 0; d <= limit; d++ {
		trace = append(trace, append([]int32(nil), v[offset-d-1:offset+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[offset+k-1] < v[offset+k+1]) {
				x = int(v[offset+k+1])
			} else {
				x = int(v[offset+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[offset+k] = int32(x)
			if x >= n && y >= m {
				found = d
				break
			}
		}
		if found != -1 {
			break
		}
	}
	if found == -1 {
		return []Change{{Del, n}, {Ins, m}}
	}

	// 終点から逆向きにたどって編集列を復元する
	var reversed []ChangeType
	x, y := n, m
	for d := found; d >= 0; d-- {
		snapshot := trace[d]
		at := func(k int) int { return int(snapshot[k+d+1]) }
		k := x - y
		var prevK int
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := 0
		if d != 0 {
			prevX = at(prevK)
		}
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			reversed = append(reversed, Eq)
			x--
			y--
		}
		if d > 0 {
			if x == prevX {
				reversed = append(reversed, Ins)
			} else {
				reversed = append(reversed, Del)
			}
			x = prevX
			y = prevY
		}
	}
	var out []Change
	for i := len(reversed) - 1; i >= 0; i-- {
		out = push(out, reversed[i], 1)
	}
	return out
}
