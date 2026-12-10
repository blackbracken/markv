package textdiff

import "unicode"

// SegmentWords は文章を単語単位に分割する。
//
// Unicode の単語境界の規則（UAX #29）に、ICU と同じ調整（ハングルの音節の扱い）を加えたもの。
// 日本語は空白で区切られず、辞書なしでは単語に区切れないため、漢字・ひらがな・カタカナは 1 文字ずつにする。
// 1 文字ずつにしても、差分の後処理（cleanup）が変更に挟まれた短い一致を変更側に吸収するので、
// 細切れの表示にはならず、変わった文字だけが強調される。
func SegmentWords(text string) []string {
	if text == "" {
		return nil
	}
	units := wordUnits(text)
	var out []string
	start := 0
	for i := 1; i < len(units); i++ {
		if isWordBoundary(units, i) {
			out = append(out, text[units[start].start:units[i].start])
			start = i
		}
	}
	return append(out, text[units[start].start:])
}

type wbClass int

const (
	wbOther wbClass = iota
	wbCR
	wbLF
	wbNewline
	wbExtend
	wbZWJ
	wbRegionalIndicator
	wbFormat
	wbHebrewLetter
	wbALetter
	wbSingleQuote
	wbDoubleQuote
	wbMidNumLet
	wbMidLetter
	wbMidNum
	wbNumeric
	wbExtendNumLet
	wbWSegSpace
	// ハングルの音節。連続はまとめるが、ほかの文字とはつなげない（ICU と同じ）
	wbHangulSyllable
)

// unit は、基底の文字と、それに続く結合文字など（Extend / Format / ZWJ）をまとめたもの（WB4）
type unit struct {
	start int
	class wbClass
	// 基底の文字の直後に結合文字などが続いているか
	extended bool
	// 最後の文字が ZWJ か（WB3c）
	endsWithZWJ bool
	// 基底の文字が絵文字か（WB3c）
	pictographic bool
}

func wordUnits(text string) []unit {
	var units []unit
	for i, r := range text {
		c := wordBreakClass(r)
		if n := len(units); n > 0 && (c == wbExtend || c == wbFormat || c == wbZWJ) {
			last := &units[n-1]
			if last.class != wbCR && last.class != wbLF && last.class != wbNewline {
				last.extended = true
				last.endsWithZWJ = c == wbZWJ
				continue
			}
		}
		units = append(units, unit{start: i, class: c, endsWithZWJ: c == wbZWJ, pictographic: isExtendedPictographic(r)})
	}
	return units
}

func isAHLetter(c wbClass) bool { return c == wbALetter || c == wbHebrewLetter }

func isMidLetterQ(c wbClass) bool { return c == wbMidLetter || c == wbMidNumLet || c == wbSingleQuote }

func isMidNumQ(c wbClass) bool { return c == wbMidNum || c == wbMidNumLet || c == wbSingleQuote }

// isWordBoundary は units[i] の直前で区切るかどうかを返す。
func isWordBoundary(units []unit, i int) bool {
	prev, cur := units[i-1], units[i]
	a, b := prev.class, cur.class
	at := func(k int) wbClass {
		if k < 0 || k >= len(units) {
			return -1
		}
		return units[k].class
	}

	// WB3〜WB3b: 改行
	if a == wbCR && b == wbLF && !prev.extended {
		return false
	}
	if a == wbCR || a == wbLF || a == wbNewline || b == wbCR || b == wbLF || b == wbNewline {
		return true
	}
	// WB3c: ZWJ の後の絵文字
	if prev.endsWithZWJ && cur.pictographic {
		return false
	}
	// WB3d: 空白の連続
	if a == wbWSegSpace && b == wbWSegSpace && !prev.extended {
		return false
	}
	if a == wbHangulSyllable && b == wbHangulSyllable && !prev.extended {
		return false
	}
	// WB5〜WB7c: 文字の連続
	if isAHLetter(a) && isAHLetter(b) {
		return false
	}
	if isAHLetter(a) && isMidLetterQ(b) && isAHLetter(at(i+1)) {
		return false
	}
	if isMidLetterQ(a) && isAHLetter(b) && isAHLetter(at(i-2)) {
		return false
	}
	if a == wbHebrewLetter && b == wbSingleQuote {
		return false
	}
	if a == wbHebrewLetter && b == wbDoubleQuote && at(i+1) == wbHebrewLetter {
		return false
	}
	if a == wbDoubleQuote && b == wbHebrewLetter && at(i-2) == wbHebrewLetter {
		return false
	}
	// WB8〜WB12: 数字
	if (a == wbNumeric || isAHLetter(a)) && b == wbNumeric {
		return false
	}
	if a == wbNumeric && isAHLetter(b) {
		return false
	}
	if a == wbNumeric && isMidNumQ(b) && at(i+1) == wbNumeric {
		return false
	}
	if isMidNumQ(a) && b == wbNumeric && at(i-2) == wbNumeric {
		return false
	}
	// WB13a・WB13b: 連結子（_ など）。カタカナは 1 文字ずつにするので、WB13 とカタカナとの連結は適用しない
	if (isAHLetter(a) || a == wbNumeric || a == wbExtendNumLet) && b == wbExtendNumLet {
		return false
	}
	if a == wbExtendNumLet && (isAHLetter(b) || b == wbNumeric) {
		return false
	}
	// WB15・WB16: 国旗（地域指示子は 2 つずつ組にする）
	if a == wbRegionalIndicator && b == wbRegionalIndicator {
		count := 0
		for k := i - 1; k >= 0 && units[k].class == wbRegionalIndicator; k-- {
			count++
		}
		return count%2 == 0
	}
	return true
}

func wordBreakClass(r rune) wbClass {
	switch r {
	case '\r':
		return wbCR
	case '\n':
		return wbLF
	case '\v', '\f', 0x85, 0x2028, 0x2029:
		return wbNewline
	case 0x200d:
		return wbZWJ
	case '\'':
		return wbSingleQuote
	case '"':
		return wbDoubleQuote
	case '.', 0x2018, 0x2019, 0x2024, 0xfe52, 0xff07, 0xff0e:
		return wbMidNumLet
	case ':', 0xb7, 0x387, 0x55f, 0x5f4, 0x2027, 0xfe13, 0xfe55, 0xff1a:
		return wbMidLetter
	case ',', ';', 0x37e, 0x589, 0x60c, 0x60d, 0x66c, 0x7f8, 0x2044, 0xfe10, 0xfe14, 0xfe50, 0xfe54, 0xff0c, 0xff1b:
		return wbMidNum
	case 0x202f:
		return wbExtendNumLet
	case ' ', 0x1680, 0x2008, 0x2009, 0x200a, 0x205f, 0x3000:
		return wbWSegSpace
	case 0x200c, 0xff9e, 0xff9f:
		return wbExtend
	case 0x66b:
		return wbNumeric
	case 0x3031, 0x3032, 0x3033, 0x3034, 0x3035, 0x309b, 0x309c, 0x30a0, 0x30fc, 0xff70:
		return wbOther // 長音符などのカタカナの一部
	}
	switch {
	case r >= 0x2000 && r <= 0x2006:
		return wbWSegSpace
	case r >= 0xac00 && r <= 0xd7a3:
		return wbHangulSyllable
	case r >= 0x1f1e6 && r <= 0x1f1ff:
		return wbRegionalIndicator
	case r >= 0x1f3fb && r <= 0x1f3ff, r >= 0xe0020 && r <= 0xe007f:
		return wbExtend
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc):
		return wbExtend
	case r == 0x200b:
		return wbOther
	case unicode.Is(unicode.Cf, r):
		return wbFormat
	case unicode.Is(unicode.Pc, r):
		return wbExtendNumLet
	case unicode.Is(unicode.Han, r), unicode.Is(unicode.Ideographic, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r), isComplexContext(r):
		// 辞書なしでは単語に区切れないので、1 文字ずつにする
		return wbOther
	case unicode.Is(unicode.Hebrew, r) && unicode.IsLetter(r):
		return wbHebrewLetter
	case unicode.Is(unicode.Nd, r):
		return wbNumeric
	case unicode.IsLetter(r), unicode.Is(unicode.Nl, r), r >= 0x24b6 && r <= 0x24e9:
		return wbALetter
	}
	return wbOther
}

// isComplexContext は、タイ語など単語の区切りに辞書が必要な文字かどうかを返す。
func isComplexContext(r rune) bool {
	return unicode.In(r, unicode.Thai, unicode.Lao, unicode.Myanmar, unicode.Khmer, unicode.Tai_Le, unicode.New_Tai_Lue, unicode.Tai_Tham, unicode.Tai_Viet)
}

// isExtendedPictographic は絵文字（Extended_Pictographic）かどうかを返す。
func isExtendedPictographic(r rune) bool {
	for _, rg := range pictographicRanges {
		if r < rg[0] {
			return false
		}
		if r <= rg[1] {
			return true
		}
	}
	return false
}

// pictographicRanges は Unicode の emoji-data.txt の Extended_Pictographic（昇順）
var pictographicRanges = [][2]rune{
	{0x00a9, 0x00a9}, {0x00ae, 0x00ae}, {0x203c, 0x203c}, {0x2049, 0x2049}, {0x2122, 0x2122}, {0x2139, 0x2139},
	{0x2194, 0x2199}, {0x21a9, 0x21aa}, {0x231a, 0x231b}, {0x2328, 0x2328}, {0x2388, 0x2388}, {0x23cf, 0x23cf},
	{0x23e9, 0x23f3}, {0x23f8, 0x23fa}, {0x24c2, 0x24c2}, {0x25aa, 0x25ab}, {0x25b6, 0x25b6}, {0x25c0, 0x25c0},
	{0x25fb, 0x25fe}, {0x2600, 0x2605}, {0x2607, 0x2612}, {0x2614, 0x2685}, {0x2690, 0x2705}, {0x2708, 0x2712},
	{0x2714, 0x2714}, {0x2716, 0x2716}, {0x271d, 0x271d}, {0x2721, 0x2721}, {0x2728, 0x2728}, {0x2733, 0x2734},
	{0x2744, 0x2744}, {0x2747, 0x2747}, {0x274c, 0x274c}, {0x274e, 0x274e}, {0x2753, 0x2755}, {0x2757, 0x2757},
	{0x2763, 0x2767}, {0x2795, 0x2797}, {0x27a1, 0x27a1}, {0x27b0, 0x27b0}, {0x27bf, 0x27bf}, {0x2934, 0x2935},
	{0x2b05, 0x2b07}, {0x2b1b, 0x2b1c}, {0x2b50, 0x2b50}, {0x2b55, 0x2b55}, {0x3030, 0x3030}, {0x303d, 0x303d},
	{0x3297, 0x3297}, {0x3299, 0x3299}, {0x1f000, 0x1f0ff}, {0x1f10d, 0x1f10f}, {0x1f12f, 0x1f12f},
	{0x1f16c, 0x1f171}, {0x1f17e, 0x1f17f}, {0x1f18e, 0x1f18e}, {0x1f191, 0x1f19a}, {0x1f1ad, 0x1f1e5},
	{0x1f201, 0x1f20f}, {0x1f21a, 0x1f21a}, {0x1f22f, 0x1f22f}, {0x1f232, 0x1f23a}, {0x1f23c, 0x1f23f},
	{0x1f249, 0x1f3fa}, {0x1f400, 0x1f53d}, {0x1f546, 0x1f64f}, {0x1f680, 0x1f6ff}, {0x1f774, 0x1f77f},
	{0x1f7d5, 0x1f7ff}, {0x1f80c, 0x1f80f}, {0x1f848, 0x1f84f}, {0x1f85a, 0x1f85f}, {0x1f888, 0x1f88f},
	{0x1f8ae, 0x1f8ff}, {0x1f90c, 0x1f93a}, {0x1f93c, 0x1f945}, {0x1f947, 0x1faff}, {0x1fc00, 0x1fffd},
}
