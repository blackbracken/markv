package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

type commentViolation struct {
	file string
	line int
	text string
}

func (v commentViolation) String() string {
	s := strings.ReplaceAll(v.text, "\n", `\n`)
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return fmt.Sprintf("%s:%d: disallowed comment: %s", v.file, v.line, s)
}

func TestNoNonSystemComments(t *testing.T) {
	var violations []commentViolation
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "dist", "node_modules", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".go" && ext != ".js" && ext != ".css" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		switch ext {
		case ".go":
			violations = append(violations, lintGoComments(path, src)...)
		case ".js":
			violations = append(violations, lintJSComments(path, src)...)
		case ".css":
			violations = append(violations, lintCSSComments(path, src)...)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v.String())
	}
}

func isAllowedGoComment(lit string) bool {
	return strings.HasPrefix(lit, "//go:") ||
		strings.HasPrefix(lit, "//line ") ||
		strings.HasPrefix(lit, "// +build ") ||
		strings.HasPrefix(lit, "//nolint") ||
		strings.HasPrefix(lit, "// nolint") ||
		strings.HasPrefix(lit, "//lint:")
}

func lintGoComments(path string, src []byte) []commentViolation {
	fset := token.NewFileSet()
	file := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)

	var out []commentViolation
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT && !isAllowedGoComment(lit) {
			out = append(out, commentViolation{
				file: path,
				line: file.Line(pos),
				text: lit,
			})
		}
	}
	return out
}

func lintCSSComments(path string, src []byte) []commentViolation {
	var out []commentViolation
	line := 1
	for i := 0; i < len(src); {
		switch src[i] {
		case '\n':
			line++
			i++
		case '\'', '"':
			quote := src[i]
			i++
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
		case '/':
			if i+1 < len(src) && src[i+1] == '*' {
				start := i
				startLine := line
				i += 2
				for i < len(src) {
					if src[i] == '\n' {
						line++
					}
					if src[i] == '*' && i+1 < len(src) && src[i+1] == '/' {
						i += 2
						break
					}
					i++
				}
				out = append(out, commentViolation{
					file: path,
					line: startLine,
					text: string(src[start:i]),
				})
				continue
			}
			i++
		default:
			i++
		}
	}
	return out
}

var jsRegexFollowsKeywords = map[string]bool{
	"await":      true,
	"case":       true,
	"delete":     true,
	"do":         true,
	"else":       true,
	"in":         true,
	"instanceof": true,
	"new":        true,
	"of":         true,
	"return":     true,
	"throw":      true,
	"typeof":     true,
	"void":       true,
	"yield":      true,
}

func isJSIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '$' || b >= 0x80
}

func isJSIdentPart(b byte) bool {
	return isJSIdentStart(b) || (b >= '0' && b <= '9')
}

func lintJSComments(path string, src []byte) []commentViolation {
	var out []commentViolation
	line := 1
	prevExprEnd := false
	prevDot := false
	var templateBraces []int

	scanTemplateChunk := func(i int) int {
		for i < len(src) {
			switch src[i] {
			case '\\':
				if i+1 < len(src) {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				i++
			case '\n':
				line++
				i++
			case '`':
				prevExprEnd = true
				prevDot = false
				return i + 1
			case '$':
				if i+1 < len(src) && src[i+1] == '{' {
					templateBraces = append(templateBraces, 0)
					prevExprEnd = false
					prevDot = false
					return i + 2
				}
				i++
			default:
				i++
			}
		}
		return i
	}

	for i := 0; i < len(src); {
		b := src[i]
		switch {
		case b == '\n':
			line++
			i++
		case b == ' ' || b == '\t' || b == '\r' || b == '\f' || b == '\v':
			i++
		case b == '\'' || b == '"':
			quote := b
			i++
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
			prevExprEnd = true
			prevDot = false
		case b == '`':
			i = scanTemplateChunk(i + 1)
		case b == '/' && i+1 < len(src) && src[i+1] == '/':
			start := i
			startLine := line
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			lit := string(src[start:i])
			if !isAllowedJSLineComment(lit) {
				out = append(out, commentViolation{file: path, line: startLine, text: lit})
			}
		case b == '/' && i+1 < len(src) && src[i+1] == '*':
			start := i
			startLine := line
			i += 2
			for i < len(src) {
				if src[i] == '\n' {
					line++
				}
				if src[i] == '*' && i+1 < len(src) && src[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			lit := string(src[start:i])
			if !isAllowedJSBlockComment(lit) {
				out = append(out, commentViolation{file: path, line: startLine, text: lit})
			}
		case b == '/' && !prevExprEnd:
			i++
			inClass := false
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if src[i] == '\n' {
					line++
					i++
					break
				}
				if src[i] == '[' {
					inClass = true
				} else if src[i] == ']' {
					inClass = false
				} else if src[i] == '/' && !inClass {
					i++
					for i < len(src) && isJSIdentStart(src[i]) {
						i++
					}
					break
				}
				i++
			}
			prevExprEnd = true
			prevDot = false
		case b == '{':
			if len(templateBraces) > 0 {
				templateBraces[len(templateBraces)-1]++
			}
			prevExprEnd = false
			prevDot = false
			i++
		case b == '}':
			if len(templateBraces) > 0 {
				top := len(templateBraces) - 1
				if templateBraces[top] == 0 {
					templateBraces = templateBraces[:top]
					i = scanTemplateChunk(i + 1)
					continue
				}
				templateBraces[top]--
			}
			prevExprEnd = false
			prevDot = false
			i++
		case (b == '+' && i+1 < len(src) && src[i+1] == '+') || (b == '-' && i+1 < len(src) && src[i+1] == '-'):
			prevExprEnd = true
			prevDot = false
			i += 2
		case b == ')' || b == ']':
			prevExprEnd = true
			prevDot = false
			i++
		case b == '.':
			prevExprEnd = false
			prevDot = true
			i++
		case b >= '0' && b <= '9':
			for i < len(src) && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			prevExprEnd = true
			prevDot = false
		case isJSIdentStart(b):
			start := i
			for i < len(src) && isJSIdentPart(src[i]) {
				i++
			}
			word := string(src[start:i])
			prevExprEnd = prevDot || !jsRegexFollowsKeywords[word]
			prevDot = false
		default:
			prevExprEnd = false
			prevDot = false
			i++
		}
	}
	return out
}

func isAllowedJSLineComment(lit string) bool {
	body := strings.TrimSpace(strings.TrimPrefix(lit, "//"))
	for _, prefix := range []string{"@ts-check", "@ts-nocheck", "@ts-ignore", "@ts-expect-error"} {
		if body == prefix {
			return true
		}
	}
	return false
}

func isAllowedJSBlockComment(lit string) bool {
	if !strings.HasPrefix(lit, "/**") || !strings.HasSuffix(lit, "*/") || len(lit) < 5 {
		return false
	}
	inner := lit[3 : len(lit)-2]
	rawLines := strings.Split(inner, "\n")

	var lines []string
	for _, rl := range rawLines {
		s := strings.TrimSpace(rl)
		if strings.HasPrefix(s, "*") {
			s = strings.TrimSpace(strings.TrimPrefix(s, "*"))
		}
		if s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) == 0 {
		return false
	}

	tagCount := 0
	pendingTag := ""
	braceDepth := 0

	for _, ln := range lines {
		if braceDepth > 0 {
			rest, ok := advanceJSDocBraces(ln, &braceDepth)
			if !ok {
				return false
			}
			if braceDepth == 0 {
				if !validateJSDocTail(pendingTag, rest) {
					return false
				}
				pendingTag = ""
			}
			continue
		}

		if !strings.HasPrefix(ln, "@") {
			return false
		}
		tag, after := splitJSDocTag(ln)
		tagCount++
		switch tag {
		case "@type", "@returns", "@return", "@satisfies", "@implements", "@extends", "@augments", "@typedef", "@param":
			if !strings.HasPrefix(after, "{") {
				return false
			}
			rest, ok := advanceJSDocBraces(after, &braceDepth)
			if !ok {
				return false
			}
			if braceDepth > 0 {
				pendingTag = tag
				continue
			}
			if !validateJSDocTail(tag, rest) {
				return false
			}
		case "@template":
			rest := after
			if strings.HasPrefix(rest, "{") {
				var ok bool
				rest, ok = advanceJSDocBraces(rest, &braceDepth)
				if !ok {
					return false
				}
				if braceDepth > 0 {
					pendingTag = tag
					continue
				}
			}
			if !validateJSDocTail(tag, rest) {
				return false
			}
		case "@callback":
			if !isSimpleIdentifier(after) {
				return false
			}
		default:
			return false
		}
	}

	return tagCount > 0 && braceDepth == 0
}

func splitJSDocTag(s string) (string, string) {
	i := 0
	for i < len(s) && !unicode.IsSpace(rune(s[i])) && s[i] != '{' {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func advanceJSDocBraces(s string, depth *int) (string, bool) {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '{':
			*depth++
		case '}':
			*depth--
			if *depth < 0 {
				return "", false
			}
			if *depth == 0 {
				return strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", quote == 0
}

func validateJSDocTail(tag, rest string) bool {
	switch tag {
	case "@type", "@returns", "@return", "@satisfies", "@implements", "@extends", "@augments":
		return rest == ""
	case "@typedef":
		return isSimpleIdentifier(rest)
	case "@param":
		return isParamName(rest)
	case "@template":
		if rest == "" {
			return false
		}
		for _, part := range strings.Split(rest, ",") {
			if !isSimpleIdentifier(strings.TrimSpace(part)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isSimpleIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' && r != '$' {
				return false
			}
		} else {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '$' {
				return false
			}
		}
	}
	return true
}

func isParamName(s string) bool {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !isSimpleIdentifier(part) {
			return false
		}
	}
	return true
}

func TestCommentLintRules(t *testing.T) {
	t.Run("go", func(t *testing.T) {
		okSrc := "package p\n\n//go:embed a.txt\nvar s = \"// not a comment /* nope */\"\n"
		if got := lintGoComments("ok.go", []byte(okSrc)); len(got) != 0 {
			t.Fatalf("unexpected violations: %v", got)
		}
		badSrc := "package p\n// human comment\nvar x = 1\n"
		if got := lintGoComments("bad.go", []byte(badSrc)); len(got) != 1 {
			t.Fatalf("expected 1 violation, got %v", got)
		}
	})

	t.Run("css", func(t *testing.T) {
		okSrc := `.a { content: "/* ok */"; }`
		if got := lintCSSComments("ok.css", []byte(okSrc)); len(got) != 0 {
			t.Fatalf("unexpected violations: %v", got)
		}
		badSrc := "/* header */\n.a { color: red; }\n"
		if got := lintCSSComments("bad.css", []byte(badSrc)); len(got) != 1 {
			t.Fatalf("expected 1 violation, got %v", got)
		}
	})

	t.Run("js", func(t *testing.T) {
		okSrc := `
// @ts-check
/**
 * @typedef {{
 *   a: 'x' | 'y',
 * }} Foo
 * @template T, U
 * @param {T[]} items
 * @param {U} [opt]
 * @returns {Foo | null}
 */
function f(items, opt) {
  const re = /[\\/:*?"<>|\s]+/g;
  const s = "// not comment /* nope */";
  const t = ` + "`" + `// in template ${1 / 2}` + "`" + `;
  const x = /** @type {number} */ (items.length / 2);
  return re.test(s + t) ? null : { a: 'x' };
}
`
		if got := lintJSComments("ok.js", []byte(okSrc)); len(got) != 0 {
			t.Fatalf("unexpected violations: %v", got)
		}

		badCases := []struct {
			name string
			src  string
		}{
			{"line comment", "const x = 1; // note\n"},
			{"block comment", "/* note */\nconst x = 1;\n"},
			{"jsdoc description only", "/** description */\nconst x = 1;\n"},
			{"jsdoc mixed description", "/**\n * desc\n * @returns {number}\n */\nfunction f() { return 1; }\n"},
			{"param with description", "/** @param {number} x the value */\nfunction f(x) { return x; }\n"},
			{"comment in template expr", "const s = `a ${/* bad */ 1}`;\n"},
			{"comment after regex", "const r = /a\\/b/; // bad\n"},
		}
		for _, tc := range badCases {
			if got := lintJSComments(tc.name+".js", []byte(tc.src)); len(got) != 1 {
				t.Errorf("%s: expected 1 violation, got %v", tc.name, got)
			}
		}
	})

	t.Run("assets trailing sentinel", func(t *testing.T) {
		for _, path := range []string{"assets/client.js", "assets/review.js"} {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			sentinel := append(src, []byte("\n// sentinel\n")...)
			got := lintJSComments(path, sentinel)
			if len(got) != 1 {
				t.Errorf("%s: expected 1 sentinel violation, got %v", path, got)
			}
		}
		cssSrc, err := os.ReadFile("assets/style.css")
		if err != nil {
			t.Fatal(err)
		}
		got := lintCSSComments("assets/style.css", append(cssSrc, []byte("\n/* sentinel */\n")...))
		if len(got) != 1 {
			t.Errorf("assets/style.css: expected 1 sentinel violation, got %v", got)
		}
	})
}
