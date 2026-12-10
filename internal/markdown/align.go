package markdown

import (
	"github.com/blackbracken/markv/internal/jsstr"
	"github.com/blackbracken/markv/internal/textdiff"
)

// Status は対応付けの結果（行の状態）。値は HTML のクラス名にも使う。
type Status string

const (
	StatusEqual    Status = "equal"
	StatusAdded    Status = "added"
	StatusRemoved  Status = "removed"
	StatusModified Status = "modified"
)

// aligned は対応付けた 1 組。変更前・変更後のどちらかがない場合は、その側はゼロ値になる。
type aligned[T any] struct {
	status Status
	old    T
	new    T
}

type alignOptions[T any] struct {
	// 完全一致の判定に使うキー
	key func(T) string
	// 「変更」として対にできる種類（段落同士、表同士など）
	kind func(T) string
	// 0〜1 の類似度
	similarity func(a, b T) float64
	// この類似度以上なら「変更」として対にする
	threshold func(kind string) float64
}

// bySource は、元の Markdown ソースで対応付ける設定（種類の区別なし、類似度 0.3 以上を「変更」とする）。
func bySource[T any](source func(T) string) alignOptions[T] {
	key := func(item T) string { return jsstr.Trim(source(item)) }
	return alignOptions[T]{
		key:        key,
		kind:       func(T) string { return "" },
		similarity: func(a, b T) float64 { return textdiff.TextSimilarity(key(a), key(b)) },
		threshold:  func(string) float64 { return 0.3 },
	}
}

// maxComparisons は類似度を計算する組み合わせ数の上限（巨大な書き換えで遅くならないようにする）。
const maxComparisons = 4000

// align は 2 つの列を対応付ける。
// 完全一致は LCS で揃え、間に挟まれた削除・追加のうち種類が同じで似ているものを「変更」として対にする。
func align[T any](olds, news []T, opts alignOptions[T]) []aligned[T] {
	keysOld := make([]string, len(olds))
	for i, item := range olds {
		keysOld[i] = opts.key(item)
	}
	keysNew := make([]string, len(news))
	for i, item := range news {
		keysNew[i] = opts.key(item)
	}
	var result []aligned[T]
	oi, ni := 0, 0
	var removed, added []T
	flush := func() {
		if len(removed) > 0 || len(added) > 0 {
			result = append(result, pairUp(removed, added, opts)...)
		}
		removed, added = nil, nil
	}
	for _, c := range textdiff.DiffSeq(keysOld, keysNew) {
		switch c.Type {
		case textdiff.Del:
			removed = append(removed, olds[oi:oi+c.Count]...)
			oi += c.Count
		case textdiff.Ins:
			added = append(added, news[ni:ni+c.Count]...)
			ni += c.Count
		default:
			flush()
			for k := 0; k < c.Count; k++ {
				result = append(result, aligned[T]{status: StatusEqual, old: olds[oi+k], new: news[ni+k]})
			}
			oi += c.Count
			ni += c.Count
		}
	}
	flush()
	return result
}

func pairUp[T any](removed, added []T, opts alignOptions[T]) []aligned[T] {
	var out []aligned[T]
	window := len(added)
	if len(removed)*len(added) > maxComparisons {
		window = 8
	}
	j := 0
	for _, r := range removed {
		kind := opts.kind(r)
		threshold := opts.threshold(kind)
		match := -1
		for k := j; k < min(len(added), j+window); k++ {
			candidate := added[k]
			if opts.kind(candidate) != kind {
				continue
			}
			if threshold <= 0 || opts.similarity(r, candidate) >= threshold {
				match = k
				break
			}
		}
		if match == -1 {
			out = append(out, aligned[T]{status: StatusRemoved, old: r})
			continue
		}
		for ; j < match; j++ {
			out = append(out, aligned[T]{status: StatusAdded, new: added[j]})
		}
		out = append(out, aligned[T]{status: StatusModified, old: r, new: added[match]})
		j = match + 1
	}
	for ; j < len(added); j++ {
		out = append(out, aligned[T]{status: StatusAdded, new: added[j]})
	}
	return out
}
