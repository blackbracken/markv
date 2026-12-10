// Package jsstr は、JavaScript と同じ結果になる文字列処理（空白の判定、長さ、UTF-8 の復号）をまとめる。
// 出力する HTML を以前の実装と同じにするため、JavaScript の仕様に合わせている。
package jsstr

import (
	"strings"
	"unicode/utf8"
)

// SpaceClass は、正規表現の文字クラスの中に書く JavaScript の \s と同じ文字の集合。
const SpaceClass = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

// Dot は、JavaScript の正規表現の .（s フラグなし）と同じく、改行類以外の 1 文字に一致する。
const Dot = `[^\n\r\x{2028}\x{2029}]`

// IsSpace は、JavaScript の \s と String.prototype.trim が空白とみなす文字かどうかを返す。
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// Trim は String.prototype.trim と同じ。
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// UTF16Len は JavaScript の String.prototype.length（UTF-16 の符号単位の数）を返す。
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// RuneBefore は s[:i] の最後の文字を返す。なければ ok は false。
func RuneBefore(s string, i int) (rune, bool) {
	if i <= 0 {
		return 0, false
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return r, true
}

// RuneAt は s[i:] の最初の文字を返す。なければ ok は false。
func RuneAt(s string, i int) (rune, bool) {
	if i >= len(s) {
		return 0, false
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r, true
}

// DecodeUTF8 はバイト列を UTF-8 として復号する。不正なバイト列は WHATWG の規則で U+FFFD に置き換える
// （Node.js がファイルやコマンドの出力を文字列にするときと同じ）。
func DecodeUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			sb.WriteByte(c)
			i++
			continue
		}
		need := 0
		lower, upper := byte(0x80), byte(0xbf)
		switch {
		case c >= 0xc2 && c <= 0xdf:
			need = 1
		case c >= 0xe0 && c <= 0xef:
			need = 2
			if c == 0xe0 {
				lower = 0xa0
			} else if c == 0xed {
				upper = 0x9f
			}
		case c >= 0xf0 && c <= 0xf4:
			need = 3
			if c == 0xf0 {
				lower = 0x90
			} else if c == 0xf4 {
				upper = 0x8f
			}
		default:
			sb.WriteRune(utf8.RuneError)
			i++
			continue
		}
		j := i + 1
		ok := true
		for k := 0; k < need; k++ {
			lo, hi := byte(0x80), byte(0xbf)
			if k == 0 {
				lo, hi = lower, upper
			}
			if j >= len(b) || b[j] < lo || b[j] > hi {
				ok = false
				break
			}
			j++
		}
		if ok {
			sb.Write(b[i:j])
		} else {
			// 不正なバイトは読み直す（WHATWG の Encoding Standard と同じ）
			sb.WriteRune(utf8.RuneError)
		}
		i = j
	}
	return sb.String()
}
