package textdiff

import (
	"reflect"
	"testing"
)

func TestSegmentWords(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		// 漢字・ひらがな・カタカナは 1 文字ずつ
		{"今日は晴れです。", []string{"今", "日", "は", "晴", "れ", "で", "す", "。"}},
		{"サーバー", []string{"サ", "ー", "バ", "ー"}},
		// それ以外は Unicode の単語境界の規則（ICU と同じ結果）
		{"foo:bar e.g. don't 3.14 1,000 a_b", []string{"foo:bar", " ", "e.g", ".", " ", "don't", " ", "3.14", " ", "1,000", " ", "a_b"}},
		{"API連携 第3章", []string{"API", "連", "携", " ", "第", "3", "章"}},
		{"Ｗｅｂ１２３", []string{"Ｗｅｂ１２３"}},
		{"한국어copy 한국어", []string{"한국어", "copy", " ", "한국어"}},
		{"👍🏽 👨‍👩‍👧 🇯🇵🇺🇸 a  b\t\tc", []string{"👍🏽", " ", "👨‍👩‍👧", " ", "🇯🇵", "🇺🇸", " ", "a", "  ", "b", "\t", "\t", "c"}},
		{"a\r\nb", []string{"a", "\r\n", "b"}},
		{"", nil},
	}
	for _, c := range cases {
		if got := SegmentWords(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SegmentWords(%q)\n got: %q\nwant: %q", c.in, got, c.want)
		}
	}
}

func TestDiffTokensCleanup(t *testing.T) {
	// 変更に挟まれた短い一致は変更側に吸収される
	ops := DiffTokens(SegmentWords("変更前と変更後"), SegmentWords("旧版と新版"), Identity, Identity, true)
	if len(ops) != 2 || ops[0].Type != Del || ops[1].Type != Ins {
		t.Fatalf("unexpected ops: %#v", ops)
	}
}

func TestDiffSeqFallsBackWhenTooLarge(t *testing.T) {
	a := make([]string, 5000)
	b := make([]string, 5000)
	for i := range a {
		a[i] = "a" + string(rune('0'+i%10)) + string(rune(i))
		b[i] = "b" + string(rune(i))
	}
	got := DiffSeq(a, b)
	want := []Change{{Del, 5000}, {Ins, 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
