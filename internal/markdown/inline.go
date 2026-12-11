package markdown

import (
	"strings"

	"github.com/blackbracken/markv/internal/htmlutil"
	"github.com/blackbracken/markv/internal/textdiff"
)

type mark struct {
	kind  string
	url   string
	title string
}

type token struct {
	t     string
	value string
	marks []mark
	url   string
	alt   string
	title string
	label string
}

type Variant int

const (
	VariantInline Variant = iota
	VariantOld
	VariantNew
)

func (v Variant) shows(t textdiff.ChangeType) bool {
	return !(t == textdiff.Ins && v == VariantOld) && !(t == textdiff.Del && v == VariantNew)
}

type Triple struct {
	Inline  string
	Old     string
	New     string
	Changed bool
}

func (t *Triple) add(o Triple) {
	t.Inline += o.Inline
	t.Old += o.Old
	t.New += o.New
	t.Changed = t.Changed || o.Changed
}

func (t Triple) wrap(open, close string) Triple {
	return Triple{Inline: open + t.Inline + close, Old: open + t.Old + close, New: open + t.New + close, Changed: t.Changed}
}

func markKey(m mark) string {
	if m.kind == "link" {
		return "link=" + m.url
	}
	return m.kind
}

func tokenSig(t token) string {
	keys := make([]string, len(t.marks))
	for k, m := range t.marks {
		keys[k] = markKey(m)
	}
	marks := strings.Join(keys, ">")
	switch t.t {
	case "text":
		return "t:" + t.value + "|" + marks
	case "break":
		return "br|" + marks
	case "image":
		return "img:" + t.url + ":" + t.alt + "|" + marks
	case "html":
		return "html:" + t.value + "|" + marks
	default:
		return "fn:" + t.label + "|" + marks
	}
}

func tokenText(t token) string {
	switch t.t {
	case "text", "html":
		return t.value
	case "break":
		return "\n"
	case "image":
		if t.alt == "" {
			return "[image]"
		}
		return t.alt
	default:
		return "[^" + t.label + "]"
	}
}

func withMark(marks []mark, m mark) []mark {
	return append(append(make([]mark, 0, len(marks)+1), marks...), m)
}

func flatten(nodes []*Inline, marks []mark, out []token) []token {
	pushText := func(value string, m []mark) {
		for _, segment := range textdiff.SegmentWords(value) {
			out = append(out, token{t: "text", value: segment, marks: m})
		}
	}
	for _, node := range nodes {
		switch node.Type {
		case "text":
			pushText(node.Value, marks)
		case "strong", "emphasis", "delete":
			out = flatten(node.Children, withMark(marks, mark{kind: node.Type}), out)
		case "code":
			pushText(node.Value, withMark(marks, mark{kind: "code"}))
		case "link":
			out = flatten(node.Children, withMark(marks, mark{kind: "link", url: node.URL, title: node.Title}), out)
		case "image":
			out = append(out, token{t: "image", url: node.URL, alt: node.Alt, title: node.Title, marks: marks})
		case "break":
			out = append(out, token{t: "break", marks: marks})
		case "html":
			out = append(out, token{t: "html", value: node.Value, marks: marks})
		case "footnoteRef":
			out = append(out, token{t: "fnref", label: node.Label, marks: marks})
		}
	}
	return out
}

func openTag(m mark) string {
	switch m.kind {
	case "strong":
		return "<strong>"
	case "emphasis":
		return "<em>"
	case "delete":
		return "<s>"
	case "code":
		return "<code>"
	default:
		title := ""
		if m.title != "" {
			title = ` title="` + htmlutil.EscapeHTML(m.title) + `"`
		}
		href, ok := htmlutil.SafeURL(m.url, false)
		if !ok {
			return "<a" + title + ">"
		}
		return `<a href="` + htmlutil.EscapeHTML(href) + `"` + title + ">"
	}
}

func closeTag(m mark) string {
	switch m.kind {
	case "strong":
		return "</strong>"
	case "emphasis":
		return "</em>"
	case "delete":
		return "</s>"
	case "code":
		return "</code>"
	default:
		return "</a>"
	}
}

func imageHTML(url, alt, title string) string {
	src, ok := htmlutil.SafeURL(url, true)
	if !ok {
		return htmlutil.EscapeHTML(alt)
	}
	titleAttr := ""
	if title != "" {
		titleAttr = ` title="` + htmlutil.EscapeHTML(title) + `"`
	}
	return `<img src="` + htmlutil.EscapeHTML(src) + `" alt="` + htmlutil.EscapeHTML(alt) + `"` + titleAttr + ">"
}

func rawHTML(value string) string {
	return `<code class="raw-html">` + htmlutil.EscapeHTML(value) + "</code>"
}

func footnoteRefHTML(label string) string {
	return `<sup class="fnref">[^` + htmlutil.EscapeHTML(label) + "]</sup>"
}

func tokenHTML(t token) string {
	switch t.t {
	case "text":
		return htmlutil.EscapeHTML(t.value)
	case "break":
		return "<br>"
	case "image":
		return imageHTML(t.url, t.alt, t.title)
	case "html":
		return rawHTML(t.value)
	default:
		return footnoteRefHTML(t.label)
	}
}

func renderTokens(tokens []token) string {
	var sb strings.Builder
	var stack []mark
	for _, t := range tokens {
		common := 0
		for common < len(stack) && common < len(t.marks) && markKey(stack[common]) == markKey(t.marks[common]) {
			common++
		}
		for k := len(stack) - 1; k >= common; k-- {
			sb.WriteString(closeTag(stack[k]))
		}
		for k := common; k < len(t.marks); k++ {
			sb.WriteString(openTag(t.marks[k]))
		}
		stack = t.marks
		sb.WriteString(tokenHTML(t))
	}
	for k := len(stack) - 1; k >= 0; k-- {
		sb.WriteString(closeTag(stack[k]))
	}
	return sb.String()
}

func renderOps(ops []textdiff.Op[token], variant Variant) string {
	var sb strings.Builder
	for _, op := range ops {
		if !variant.shows(op.Type) {
			continue
		}
		html := renderTokens(op.Items)
		switch op.Type {
		case textdiff.Del:
			html = `<del class="d">` + html + "</del>"
		case textdiff.Ins:
			html = `<ins class="a">` + html + "</ins>"
		}
		sb.WriteString(html)
	}
	return sb.String()
}

func RenderInline(nodes []*Inline) string {
	var sb strings.Builder
	for _, node := range nodes {
		switch node.Type {
		case "text":
			sb.WriteString(htmlutil.EscapeHTML(node.Value))
		case "strong", "emphasis", "delete":
			m := mark{kind: node.Type}
			sb.WriteString(openTag(m) + RenderInline(node.Children) + closeTag(m))
		case "code":
			m := mark{kind: "code"}
			sb.WriteString(openTag(m) + htmlutil.EscapeHTML(node.Value) + closeTag(m))
		case "link":
			m := mark{kind: "link", url: node.URL, title: node.Title}
			sb.WriteString(openTag(m) + RenderInline(node.Children) + closeTag(m))
		case "image":
			sb.WriteString(imageHTML(node.URL, node.Alt, node.Title))
		case "break":
			sb.WriteString("<br>")
		case "html":
			sb.WriteString(rawHTML(node.Value))
		case "footnoteRef":
			sb.WriteString(footnoteRefHTML(node.Label))
		}
	}
	return sb.String()
}

func inlineTriple(oldNodes, newNodes []*Inline) Triple {
	a := flatten(oldNodes, nil, nil)
	b := flatten(newNodes, nil, nil)
	ops := textdiff.DiffTokens(a, b, tokenSig, tokenText, true)
	return Triple{
		Inline:  renderOps(ops, VariantInline),
		Old:     renderOps(ops, VariantOld),
		New:     renderOps(ops, VariantNew),
		Changed: textdiff.HasChange(ops),
	}
}
