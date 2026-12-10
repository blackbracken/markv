// Package htmlutil は、HTML に安全に値を埋め込むための関数をまとめる。
package htmlutil

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/blackbracken/markv/internal/jsstr"
)

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

// EscapeHTML は HTML の特殊文字をエスケープする。
func EscapeHTML(value string) string { return escaper.Replace(value) }

var (
	controlChars = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	spaces       = regexp.MustCompile(`[` + jsstr.SpaceClass + `]`)
	schemeRe     = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*):`)
)

// SafeURL はリンクや画像の URL を検査する。許可しないスキーム（javascript: など）なら ok は false。
// ブラウザは URL 中のタブや改行を無視するので、それらを除いてから判定する。
func SafeURL(url string, image bool) (string, bool) {
	cleaned := jsstr.Trim(controlChars.ReplaceAllString(url, ""))
	scheme := schemeRe.FindStringSubmatch(spaces.ReplaceAllString(cleaned, ""))
	encoded := spaces.ReplaceAllString(cleaned, "%20")
	if scheme == nil {
		return encoded, true // 相対パスやページ内リンク
	}
	switch strings.ToLower(scheme[1]) {
	case "http", "https":
		return encoded, true
	case "mailto":
		if !image {
			return encoded, true
		}
	}
	return "", false
}

// JSONForScript は <script type="application/json"> に安全に埋め込める JSON 文字列を返す。
func JSONForScript(value any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	// U+2028 と U+2029 は encoding/json が常にエスケープする
	return strings.ReplaceAll(strings.TrimSuffix(buf.String(), "\n"), "<", `\u003c`), nil
}

var scriptClose = regexp.MustCompile(`</[sS][cC][rR][iI][pP][tT]`)

// ScriptSafe は、インライン <script> に埋め込む JavaScript が途中でタグを閉じないようにする。
func ScriptSafe(js string) string {
	return scriptClose.ReplaceAllLiteralString(js, `<\/script`)
}
