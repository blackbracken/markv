package textdiff

import (
	"slices"
	"strings"

	"github.com/blackbracken/markv/internal/jsstr"
)

type Op[T any] struct {
	Type  ChangeType
	Items []T
}

func coalesce[T any](ops []Op[T]) []Op[T] {
	var out []Op[T]
	var del, ins []T
	flush := func() {
		if len(del) > 0 {
			out = append(out, Op[T]{Del, del})
		}
		if len(ins) > 0 {
			out = append(out, Op[T]{Ins, ins})
		}
		del, ins = nil, nil
	}
	for _, op := range ops {
		if len(op.Items) == 0 {
			continue
		}
		switch op.Type {
		case Del:
			del = append(del, op.Items...)
		case Ins:
			ins = append(ins, op.Items...)
		default:
			flush()
			if n := len(out); n > 0 && out[n-1].Type == Eq {
				out[n-1].Items = append(out[n-1].Items, op.Items...)
			} else {
				out = append(out, Op[T]{Eq, append([]T(nil), op.Items...)})
			}
		}
	}
	flush()
	return out
}

func changeLength[T any](ops []Op[T], from, step int, text func(T) string) int {
	total := 0
	for i := from; i >= 0 && i < len(ops); i += step {
		op := ops[i]
		if op.Type == Eq {
			break
		}
		for _, item := range op.Items {
			total += jsstr.UTF16Len(text(item))
		}
	}
	return total
}

func cleanup[T any](input []Op[T], text func(T) string) []Op[T] {
	ops := coalesce(input)
	for changed := true; changed; {
		changed = false
		for i := 1; i < len(ops)-1; i++ {
			op := ops[i]
			if op.Type != Eq {
				continue
			}
			before := changeLength(ops, i-1, -1, text)
			after := changeLength(ops, i+1, 1, text)
			if before == 0 || after == 0 {
				continue
			}
			var sb strings.Builder
			for _, item := range op.Items {
				sb.WriteString(text(item))
			}
			eqText := sb.String()
			eqLen := jsstr.UTF16Len(eqText)
			blank := jsstr.Trim(eqText) == ""
			if blank || eqLen <= 2 || (eqLen <= 4 && eqLen*2 <= min(before, after)) {
				next := make([]Op[T], 0, len(ops)+1)
				next = append(next, ops[:i]...)
				next = append(next, Op[T]{Del, op.Items}, Op[T]{Ins, op.Items})
				next = append(next, ops[i+1:]...)
				ops = coalesce(next)
				changed = true
				break
			}
		}
	}
	return ops
}

func DiffTokens[T any](a, b []T, sig, text func(T) string, doCleanup bool) []Op[T] {
	keysA := make([]string, len(a))
	for i, t := range a {
		keysA[i] = sig(t)
	}
	keysB := make([]string, len(b))
	for i, t := range b {
		keysB[i] = sig(t)
	}
	var ops []Op[T]
	ai, bi := 0, 0
	for _, c := range DiffSeq(keysA, keysB) {
		n := c.Count
		switch c.Type {
		case Ins:
			ops = append(ops, Op[T]{Ins, b[bi : bi+n]})
			bi += n
		case Del:
			ops = append(ops, Op[T]{Del, a[ai : ai+n]})
			ai += n
		default:
			ops = append(ops, Op[T]{Eq, b[bi : bi+n]})
			ai += n
			bi += n
		}
	}
	if !doCleanup {
		return coalesce(ops)
	}
	return cleanup(ops, text)
}

func HasChange[T any](ops []Op[T]) bool {
	return slices.ContainsFunc(ops, func(op Op[T]) bool { return op.Type != Eq })
}

func SimilarityOfOps[T any](ops []Op[T], text func(T) string) float64 {
	eq, total := 0, 0
	for _, op := range ops {
		n := 0
		for _, item := range op.Items {
			n += jsstr.UTF16Len(text(item))
		}
		if op.Type == Eq {
			eq += n * 2
			total += n * 2
		} else {
			total += n
		}
	}
	if total == 0 {
		return 1
	}
	return float64(eq) / float64(total)
}

func Identity(s string) string { return s }

func TextSimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	return SimilarityOfOps(DiffTokens(SegmentWords(a), SegmentWords(b), Identity, Identity, false), Identity)
}
