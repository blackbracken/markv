package markdown

import (
	"github.com/blackbracken/markv/internal/jsstr"
	"github.com/blackbracken/markv/internal/textdiff"
)

type Status string

const (
	StatusEqual    Status = "equal"
	StatusAdded    Status = "added"
	StatusRemoved  Status = "removed"
	StatusModified Status = "modified"
)

type aligned[T any] struct {
	status Status
	old    T
	new    T
}

type alignOptions[T any] struct {
	key        func(T) string
	kind       func(T) string
	similarity func(a, b T) float64
	threshold  func(kind string) float64
}

func bySource[T any](source func(T) string) alignOptions[T] {
	key := func(item T) string { return jsstr.Trim(source(item)) }
	return alignOptions[T]{
		key:        key,
		kind:       func(T) string { return "" },
		similarity: func(a, b T) float64 { return textdiff.TextSimilarity(key(a), key(b)) },
		threshold:  func(string) float64 { return 0.3 },
	}
}

const maxComparisons = 4000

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
