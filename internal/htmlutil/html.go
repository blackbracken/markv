package htmlutil

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/blackbracken/markv/internal/jsstr"
)

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

func EscapeHTML(value string) string { return escaper.Replace(value) }

var (
	controlChars = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	spaces       = regexp.MustCompile(`[` + jsstr.SpaceClass + `]`)
	schemeRe     = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*):`)
)

func SafeURL(url string, image bool) (string, bool) {
	cleaned := jsstr.Trim(controlChars.ReplaceAllString(url, ""))
	scheme := schemeRe.FindStringSubmatch(spaces.ReplaceAllString(cleaned, ""))
	encoded := spaces.ReplaceAllString(cleaned, "%20")
	if scheme == nil {
		return encoded, true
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

func JSONForScript(value any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	return strings.ReplaceAll(strings.TrimSuffix(buf.String(), "\n"), "<", `\u003c`), nil
}

var scriptClose = regexp.MustCompile(`</[sS][cC][rR][iI][pP][tT]`)

func ScriptSafe(js string) string {
	return scriptClose.ReplaceAllLiteralString(js, `<\/script`)
}
