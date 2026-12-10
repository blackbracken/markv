// Package markdown は、依存パッケージなしの Markdown パーサ（CommonMark / GFM の主要な記法に対応した簡易版）と、
// 2 つの版の差分の HTML 描画を扱う。ブロックごとに元の Markdown ソースを保持し、差分の対応付けに使う。
package markdown

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/blackbracken/markv/internal/jsstr"
)

// Inline はインライン要素。
type Inline struct {
	// text / strong / emphasis / delete / code / link / image / break / html / footnoteRef
	Type     string
	Value    string
	Children []*Inline
	URL      string
	Title    string
	Alt      string
	Label    string
}

// TableRow は表の 1 行。
type TableRow struct {
	Source string
	Raw    []string
	Cells  [][]*Inline
}

// Check はタスクリストのチェック状態。
type Check int

const (
	NoCheck Check = iota // タスクではない
	Unchecked
	Checked
)

// ListItem はリストの項目。
type ListItem struct {
	Source   string
	Checked  Check
	Children []*Block
}

// Block はブロック要素。Line・EndLine は元の Markdown ソースでの位置（1 始まり。EndLine はその行を含む）。
type Block struct {
	// heading / paragraph / code / thematicBreak / blockquote / list / table / html / footnote
	Type    string
	Source  string
	Line    int
	EndLine int

	Depth   int       // heading
	Raw     string    // heading, paragraph
	Inlines []*Inline // heading, paragraph

	Lang  string // code
	Value string // code, html

	Children []*Block // blockquote, footnote
	Label    string   // footnote

	Ordered bool // list
	Start   int
	Loose   bool
	Items   []*ListItem

	Align  []string // table（"left" / "center" / "right" / ""）
	Header *TableRow
	Rows   []*TableRow
}

// Definition は参照リンクの定義。
type Definition struct {
	URL   string
	Title string
}

// Doc は解釈した文書。
type Doc struct {
	Blocks []*Block
}

type ctx struct {
	definitions map[string]Definition
}

const (
	ws  = jsstr.SpaceClass
	dot = jsstr.Dot
)

var (
	reBlank        = regexp.MustCompile(`^[ \t]*$`)
	reAtx          = regexp.MustCompile(`^ {0,3}(#{1,6})((?:[ \t]` + dot + `*)?)$`)
	reAtxClose     = regexp.MustCompile(`(?:^|[ \t]+)#+[ \t]*$`)
	reQuote        = regexp.MustCompile(`^ {0,3}>`)
	reQuoteStrip   = regexp.MustCompile(`^ {0,3}> ?`)
	reFence        = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})(" + dot + "*)$")
	reBullet       = regexp.MustCompile(`^( {0,3})([-+*])(?:([ \t]+)(` + dot + `*)|[ \t]*)$`)
	reOrdered      = regexp.MustCompile(`^( {0,3})(\d{1,9})([.)])(?:([ \t]+)(` + dot + `*)|[ \t]*)$`)
	reSetext       = regexp.MustCompile(`^ {0,3}(=+|-+)[ \t]*$`)
	reFootnote     = regexp.MustCompile(`^ {0,3}\[\^([^\]` + ws + `]+)\]:[ \t]?(` + dot + `*)$`)
	reDefinition   = regexp.MustCompile(`^ {0,3}\[((?:[^\]\\]|\\` + dot + `)+)\]:[ \t]*<?([^` + ws + `>]+)>?(?:[ \t]+(?:"([^"]*)"|'([^']*)'|\(([^)]*)\)))?[ \t]*$`)
	reDelimRow     = regexp.MustCompile(`^ {0,3}\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	reIndentedCode = regexp.MustCompile(`^ {4}`)
	reHTMLComment  = regexp.MustCompile(`^ {0,3}<!--`)
	reHTMLTag      = regexp.MustCompile(`^ {0,3}</?([a-zA-Z][\w-]*)(?:[` + ws + `/>]|$)`)
	reHTMLLine     = regexp.MustCompile(`^ {0,3}</?[a-zA-Z][\w-]*(?:[` + ws + `][^<>]*)?/?>[ \t]*$`)
	reTask         = regexp.MustCompile(`^\[([ xX])\](?:[ \t]+|$)`)
	reLeadBlank    = regexp.MustCompile(`^[ \t]+`)
	reTrailBlank   = regexp.MustCompile(`[ \t]+$`)
	reSpaces       = regexp.MustCompile(`[` + ws + `]+`)
	reFrontmatter  = regexp.MustCompile(`^---\n((?s:.)*?)\n---(?:\n|$)`)
	reBackticks    = regexp.MustCompile("`+")
)

var blockTags = func() map[string]bool {
	tags := map[string]bool{}
	for _, t := range strings.Fields(
		"address article aside blockquote body center details dialog dd div dl dt fieldset figcaption figure footer form " +
			"h1 h2 h3 h4 h5 h6 header hr html iframe legend li main menu nav ol p pre script section style summary " +
			"table tbody td tfoot th thead tr ul") {
		tags[t] = true
	}
	return tags
}()

func isBlank(line string) bool { return reBlank.MatchString(line) }

// normalizeLabel は参照リンクのラベルを比較用に正規化する。
func normalizeLabel(label string) string {
	return strings.ToLower(reSpaces.ReplaceAllString(jsstr.Trim(label), " "))
}

// expandTabs は行頭の空白に含まれるタブを 4 桁区切りのスペースに展開する。
func expandTabs(line string) string {
	lead := reLeadBlank.FindString(line)
	if !strings.Contains(lead, "\t") {
		return line
	}
	col := 0
	var sb strings.Builder
	for _, ch := range lead {
		width := 1
		if ch == '\t' {
			width = 4 - col%4
		}
		sb.WriteString(strings.Repeat(" ", width))
		col += width
	}
	return sb.String() + line[len(lead):]
}

func indentOf(line string) int {
	n := 0
	for n < len(line) && line[n] == ' ' {
		n++
	}
	return n
}

func stripIndent(line string, n int) string { return line[min(n, indentOf(line)):] }

// isHr は区切り線（--- / *** / ___）の行かどうかを返す。
func isHr(line string) bool {
	rest := line[min(3, indentOf(line)):]
	if rest == "" || (rest[0] != '-' && rest[0] != '*' && rest[0] != '_') {
		return false
	}
	marker := rest[0]
	count := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case marker:
			count++
		case ' ', '\t':
		default:
			return false
		}
	}
	return count >= 3
}

// frontmatterToCodeBlock は先頭の YAML フロントマターを yaml コードブロックに置き換え、本文と同じように差分を取れるようにする。
func frontmatterToCodeBlock(source string) string {
	m := reFrontmatter.FindStringSubmatchIndex(source)
	if m == nil {
		return source
	}
	body := source[m[2]:m[3]]
	longest := 0
	for _, run := range reBackticks.FindAllString(body, -1) {
		longest = max(longest, len(run))
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "yaml frontmatter\n" + body + "\n" + fence + "\n" + source[m[1]:]
}

// -----------------------------------------------------------------------------
// ブロック

type marker struct {
	indent  int
	ordered bool
	bullet  string
	delim   string
	start   int
	// 項目の内容が始まる桁（続きの行はこれ以上インデントされていれば項目に含まれる）
	width   int
	content string
}

// group は正規表現の n 番目のグループ。一致していなければ ok は false。
func group(s string, m []int, n int) (string, bool) {
	if m[2*n] < 0 {
		return "", false
	}
	return s[m[2*n]:m[2*n+1]], true
}

func listMarker(line string) *marker {
	if isHr(line) {
		return nil
	}
	spacing := func(m []int, n int) int {
		ws, ok := group(line, m, n)
		if !ok || len(ws) > 4 {
			return 1
		}
		return len(ws)
	}
	if m := reBullet.FindStringSubmatchIndex(line); m != nil {
		indent, _ := group(line, m, 1)
		bullet, _ := group(line, m, 2)
		content, _ := group(line, m, 4)
		return &marker{indent: len(indent), bullet: bullet, start: 1, width: len(indent) + 1 + spacing(m, 3), content: content}
	}
	if m := reOrdered.FindStringSubmatchIndex(line); m != nil {
		indent, _ := group(line, m, 1)
		digits, _ := group(line, m, 2)
		delim, _ := group(line, m, 3)
		content, _ := group(line, m, 5)
		start, _ := strconv.Atoi(digits)
		return &marker{
			indent: len(indent), ordered: true, delim: delim, start: start,
			width: len(indent) + len(digits) + 1 + spacing(m, 4), content: content,
		}
	}
	return nil
}

func sameList(a, b *marker) bool {
	if a.ordered != b.ordered {
		return false
	}
	if a.ordered {
		return a.delim == b.delim
	}
	return a.bullet == b.bullet
}

// fenceStart は、コードブロックの開きの行なら正規表現の一致（インデント・記号・情報文字列）を返す。
// ` の開きの情報文字列に ` を含む行は開きとみなさない。
func fenceStart(line string) []string {
	m := reFence.FindStringSubmatch(line)
	if m == nil || (m[2][0] == '`' && strings.Contains(m[3], "`")) {
		return nil
	}
	return m
}

func isFenceStart(line string) bool { return fenceStart(line) != nil }

func isHTMLStart(line string, inParagraph bool) bool {
	if reHTMLComment.MatchString(line) {
		return true
	}
	if m := reHTMLTag.FindStringSubmatch(line); m != nil && blockTags[strings.ToLower(m[1])] {
		return true
	}
	// 1 行がタグだけの行（段落を中断はしない）
	return !inParagraph && reHTMLLine.MatchString(line)
}

// startsBlock は、段落を中断して新しいブロックを始める行かどうかを返す。
func startsBlock(line string) bool {
	if reAtx.MatchString(line) || isHr(line) || reQuote.MatchString(line) || isFenceStart(line) || isHTMLStart(line, true) {
		return true
	}
	m := listMarker(line)
	return m != nil && jsstr.Trim(m.content) != "" && (!m.ordered || m.start == 1)
}

type parser func(lines []string, i int, c *ctx, nos []int) (block *Block, next int, ok bool)

func parseFence(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	m := fenceStart(lines[i])
	if m == nil {
		return nil, 0, false
	}
	indent := len(m[1])
	fence := m[2]
	lang := jsstr.Trim(m[3])
	if k := strings.IndexFunc(lang, jsstr.IsSpace); k >= 0 {
		lang = lang[:k]
	}
	j := i + 1
	var body []string
	for j < len(lines) && !isFenceClose(lines[j], fence[0], len(fence)) {
		body = append(body, stripIndent(lines[j], indent))
		j++
	}
	next := j
	if j < len(lines) {
		next = j + 1
	}
	return &Block{Type: "code", Lang: lang, Value: strings.Join(body, "\n"), Source: strings.Join(lines[i:next], "\n")}, next, true
}

// isFenceClose は、コードブロックを閉じる行（3 つまでのインデント、開きと同じ記号が開きの長さ以上、末尾の空白）かどうかを返す。
func isFenceClose(line string, ch byte, length int) bool {
	k := indentOf(line)
	if k > 3 {
		return false
	}
	run := 0
	for k < len(line) && line[k] == ch {
		run++
		k++
	}
	if run < length {
		return false
	}
	for ; k < len(line); k++ {
		if line[k] != ' ' && line[k] != '\t' {
			return false
		}
	}
	return true
}

func parseAtx(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	m := reAtx.FindStringSubmatch(lines[i])
	if m == nil {
		return nil, 0, false
	}
	raw := jsstr.Trim(m[2])
	if loc := reAtxClose.FindStringIndex(raw); loc != nil {
		raw = raw[:loc[0]] + raw[loc[1]:]
	}
	return &Block{Type: "heading", Depth: len(m[1]), Raw: jsstr.Trim(raw), Source: lines[i]}, i + 1, true
}

func parseHr(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	if !isHr(lines[i]) {
		return nil, 0, false
	}
	return &Block{Type: "thematicBreak", Source: lines[i]}, i + 1, true
}

func parseQuote(lines []string, i int, c *ctx, nos []int) (*Block, int, bool) {
	if !reQuote.MatchString(lines[i]) {
		return nil, 0, false
	}
	var inner []string
	j := i
	for j < len(lines) {
		line := lines[j]
		if reQuote.MatchString(line) {
			inner = append(inner, reQuoteStrip.ReplaceAllLiteralString(line, ""))
		} else if !isBlank(line) && len(inner) > 0 && !isBlank(inner[len(inner)-1]) && !startsBlock(line) {
			inner = append(inner, line) // 怠惰な継続行
		} else {
			break
		}
		j++
	}
	return &Block{
		Type:     "blockquote",
		Children: parseBlocks(inner, c, sliceInts(nos, i, j)),
		Source:   strings.Join(lines[i:j], "\n"),
	}, j, true
}

func splitRow(line string) []string {
	s := jsstr.Trim(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var current strings.Builder
	for k := 0; k < len(s); k++ {
		ch := s[k]
		switch {
		case ch == '\\' && k+1 < len(s) && s[k+1] == '|':
			current.WriteByte('|')
			k++
		case ch == '|':
			cells = append(cells, jsstr.Trim(current.String()))
			current.Reset()
		default:
			current.WriteByte(ch)
		}
	}
	return append(cells, jsstr.Trim(current.String()))
}

func parseTable(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	head := lines[i]
	if !strings.Contains(head, "|") || i+1 >= len(lines) || !reDelimRow.MatchString(lines[i+1]) {
		return nil, 0, false
	}
	headerCells := splitRow(head)
	delimCells := splitRow(lines[i+1])
	if len(headerCells) != len(delimCells) {
		return nil, 0, false
	}
	width := len(headerCells)
	align := make([]string, width)
	for k, cell := range delimCells {
		left := strings.HasPrefix(cell, ":")
		right := strings.HasSuffix(cell, ":")
		switch {
		case left && right:
			align[k] = "center"
		case right:
			align[k] = "right"
		case left:
			align[k] = "left"
		}
	}
	fit := func(cells []string) []string {
		out := make([]string, width)
		copy(out, cells)
		return out
	}
	var rows []*TableRow
	j := i + 2
	for j < len(lines) && !isBlank(lines[j]) && !startsBlock(lines[j]) {
		rows = append(rows, &TableRow{Source: lines[j], Raw: fit(splitRow(lines[j]))})
		j++
	}
	return &Block{
		Type:   "table",
		Align:  align,
		Header: &TableRow{Source: head, Raw: headerCells},
		Rows:   rows,
		Source: strings.Join(lines[i:j], "\n"),
	}, j, true
}

// hasLooseBlank は、項目内の空行が「項目直下のブロックの間」にあるか（あればゆるいリスト）を返す。
func hasLooseBlank(itemLines []string) bool {
	inFence := false
	for k, line := range itemLines {
		if isFenceStart(line) && indentOf(line) == 0 {
			inFence = !inFence
		}
		if inFence || !isBlank(line) {
			continue
		}
		prev, hasPrev := "", false
		for p := k - 1; p >= 0; p-- {
			if !isBlank(itemLines[p]) {
				prev, hasPrev = itemLines[p], true
				break
			}
		}
		next, hasNext := "", false
		for n := k + 1; n < len(itemLines); n++ {
			if !isBlank(itemLines[n]) {
				next, hasNext = itemLines[n], true
				break
			}
		}
		if hasPrev && hasNext && indentOf(next) == 0 && indentOf(prev) == 0 {
			return true
		}
	}
	return false
}

func parseList(lines []string, i int, c *ctx, nos []int) (*Block, int, bool) {
	first := listMarker(lines[i])
	if first == nil {
		return nil, 0, false
	}
	var items []*ListItem
	loose := false
	j := i
	end := i
	for {
		mk := listMarker(lines[j])
		itemStart := j
		itemLines := []string{mk.content}
		j++
		for j < len(lines) {
			line := lines[j]
			if isBlank(line) {
				itemLines = append(itemLines, "")
			} else if indentOf(line) >= mk.width {
				itemLines = append(itemLines, line[mk.width:])
			} else if listMarker(line) != nil {
				break
			} else if !isBlank(lines[j-1]) && !isBlank(itemLines[len(itemLines)-1]) && !startsBlock(line) {
				itemLines = append(itemLines, jsstr.Trim(line)) // 怠惰な継続行
			} else {
				break
			}
			j++
		}
		trailing := 0
		for len(itemLines) > 1 && isBlank(itemLines[len(itemLines)-1]) {
			itemLines = itemLines[:len(itemLines)-1]
			trailing++
		}
		end = j - trailing

		checked := NoCheck
		if m := reTask.FindStringSubmatch(itemLines[0]); m != nil {
			checked = Unchecked
			if m[1] != " " {
				checked = Checked
			}
			itemLines[0] = itemLines[0][len(m[0]):]
		}
		if hasLooseBlank(itemLines) {
			loose = true
		}
		itemNos := sliceInts(nos, itemStart, itemStart+len(itemLines))
		items = append(items, &ListItem{
			Checked:  checked,
			Children: parseBlocks(itemLines, c, itemNos),
			Source:   strings.Join(lines[itemStart:end], "\n"),
		})

		var nextMarker *marker
		if j < len(lines) {
			nextMarker = listMarker(lines[j])
		}
		if nextMarker == nil || !sameList(first, nextMarker) || nextMarker.indent >= mk.width {
			break
		}
		if trailing > 0 {
			loose = true // 項目の間に空行がある
		}
	}
	return &Block{
		Type:    "list",
		Ordered: first.ordered,
		Start:   first.start,
		Loose:   loose,
		Items:   items,
		Source:  strings.Join(lines[i:end], "\n"),
	}, j, true
}

func parseHTML(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	if !isHTMLStart(lines[i], false) {
		return nil, 0, false
	}
	j := i
	if reHTMLComment.MatchString(lines[i]) {
		for j < len(lines) && !strings.Contains(lines[j], "-->") {
			j++
		}
		j = min(j+1, len(lines))
	} else {
		for j < len(lines) && !isBlank(lines[j]) {
			j++
		}
	}
	value := strings.Join(lines[i:j], "\n")
	return &Block{Type: "html", Value: value, Source: value}, j, true
}

func parseIndentedCode(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	if !reIndentedCode.MatchString(lines[i]) {
		return nil, 0, false
	}
	j := i
	for j < len(lines) && (reIndentedCode.MatchString(lines[j]) || isBlank(lines[j])) {
		j++
	}
	for j > i && isBlank(lines[j-1]) {
		j--
	}
	body := make([]string, 0, j-i)
	for _, line := range lines[i:j] {
		body = append(body, line[min(4, len(line)):])
	}
	return &Block{Type: "code", Value: strings.Join(body, "\n"), Source: strings.Join(lines[i:j], "\n")}, j, true
}

func parseFootnote(lines []string, i int, c *ctx, nos []int) (*Block, int, bool) {
	m := reFootnote.FindStringSubmatch(lines[i])
	if m == nil {
		return nil, 0, false
	}
	inner := []string{m[2]}
	j := i + 1
	for j < len(lines) {
		line := lines[j]
		if isBlank(line) {
			k := j
			for k < len(lines) && isBlank(lines[k]) {
				k++
			}
			if k >= len(lines) || indentOf(lines[k]) < 4 {
				break
			}
			for j < k {
				inner = append(inner, "")
				j++
			}
			continue
		}
		if indentOf(line) >= 4 {
			inner = append(inner, line[4:])
		} else if !startsBlock(line) && !reFootnote.MatchString(line) && !isBlank(inner[len(inner)-1]) {
			inner = append(inner, jsstr.Trim(line))
		} else {
			break
		}
		j++
	}
	return &Block{
		Type:     "footnote",
		Label:    m[1],
		Children: parseBlocks(inner, c, sliceInts(nos, i, i+len(inner))),
		Source:   strings.Join(lines[i:j], "\n"),
	}, j, true
}

func parseDefinition(lines []string, i int, c *ctx, _ []int) (*Block, int, bool) {
	line := lines[i]
	m := reDefinition.FindStringSubmatchIndex(line)
	if m == nil {
		return nil, 0, false
	}
	rawLabel, _ := group(line, m, 1)
	if strings.HasPrefix(rawLabel, "^") {
		return nil, 0, false
	}
	label := normalizeLabel(rawLabel)
	if _, exists := c.definitions[label]; !exists {
		url, _ := group(line, m, 2)
		title := ""
		for n := 3; n <= 5; n++ {
			if t, ok := group(line, m, n); ok {
				title = t
				break
			}
		}
		c.definitions[label] = Definition{URL: url, Title: title}
	}
	return nil, i + 1, true
}

func parseParagraph(lines []string, i int, _ *ctx, _ []int) (*Block, int, bool) {
	j := i + 1
	for j < len(lines) {
		line := lines[j]
		if isBlank(line) {
			break
		}
		if m := reSetext.FindStringSubmatch(line); m != nil {
			parts := make([]string, 0, j-i)
			for _, l := range lines[i:j] {
				parts = append(parts, jsstr.Trim(l))
			}
			depth := 2
			if m[1][0] == '=' {
				depth = 1
			}
			return &Block{Type: "heading", Depth: depth, Raw: strings.Join(parts, "\n"), Source: strings.Join(lines[i:j+1], "\n")}, j + 1, true
		}
		if startsBlock(line) {
			break
		}
		j++
	}
	parts := make([]string, 0, j-i)
	for _, l := range lines[i:j] {
		parts = append(parts, reLeadBlank.ReplaceAllLiteralString(l, ""))
	}
	raw := reTrailBlank.ReplaceAllLiteralString(strings.Join(parts, "\n"), "")
	return &Block{Type: "paragraph", Raw: raw, Source: strings.Join(lines[i:j], "\n")}, j, true
}

// parsers は、行の先頭から順に試すブロックの解釈（入れ子のブロックを解釈するときに parseBlocks から再帰するので init で設定する）
var parsers []parser

func init() {
	parsers = []parser{
		parseFence, parseAtx, parseHr, parseQuote, parseTable, parseList, parseHTML,
		parseIndentedCode, parseFootnote, parseDefinition, parseParagraph,
	}
}

// sliceInts は JavaScript の Array.prototype.slice と同じく、範囲外を切り詰めて部分列を返す。
func sliceInts(s []int, from, to int) []int {
	from = min(max(from, 0), len(s))
	to = min(max(to, from), len(s))
	return s[from:to]
}

// parseBlocks はブロックの列を解釈する。nos は各行の元のソースでの行番号
// （引用やリスト項目の中身を解釈するときは外側から引き継ぐ。nil なら 1 から順に振る）。
func parseBlocks(lines []string, c *ctx, nos []int) []*Block {
	if nos == nil {
		nos = make([]int, len(lines))
		for k := range nos {
			nos[k] = k + 1
		}
	}
	lineNo := func(k int) int {
		if k < len(nos) {
			return nos[k]
		}
		return k + 1
	}
	var blocks []*Block
	i := 0
	for i < len(lines) {
		if isBlank(lines[i]) {
			i++
			continue
		}
		for _, parse := range parsers {
			block, next, ok := parse(lines, i, c, nos)
			if !ok {
				continue
			}
			if block != nil {
				last := next - 1
				for last > i && isBlank(lines[last]) {
					last--
				}
				block.Line = lineNo(i)
				block.EndLine = lineNo(last)
				blocks = append(blocks, block)
			}
			i = next
			break
		}
	}
	return blocks
}

// -----------------------------------------------------------------------------
// インライン

var namedEntities = map[string]string{
	"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'", "nbsp": "\u00a0", "copy": "©", "reg": "®",
	"trade": "™", "hellip": "…", "mdash": "—", "ndash": "–", "times": "×", "larr": "←", "rarr": "→",
	"uarr": "↑", "darr": "↓",
}

var reEntity = regexp.MustCompile(`&(#\d{1,7}|#[xX][0-9a-fA-F]{1,6}|[a-zA-Z][a-zA-Z0-9]{1,31});`)

// decodeEntities は文字参照を文字に戻す。数値参照で表したサロゲートペアも、JavaScript と同じく 1 文字にまとめる。
func decodeEntities(text string) string {
	matches := reEntity.FindAllStringSubmatchIndex(text, -1)
	if matches == nil {
		return text
	}
	var units []uint16
	last := 0
	for _, m := range matches {
		units = append(units, utf16.Encode([]rune(text[last:m[0]]))...)
		last = m[1]
		whole := text[m[0]:m[1]]
		body := text[m[2]:m[3]]
		if body[0] == '#' {
			var code int64
			if body[1] == 'x' || body[1] == 'X' {
				code, _ = strconv.ParseInt(body[2:], 16, 64)
			} else {
				code, _ = strconv.ParseInt(body[1:], 10, 64)
			}
			if code > 0 && code <= 0x10ffff {
				if code >= 0x10000 {
					hi, lo := utf16.EncodeRune(rune(code))
					units = append(units, uint16(hi), uint16(lo))
				} else {
					units = append(units, uint16(code))
				}
				continue
			}
			units = append(units, utf16.Encode([]rune(whole))...)
			continue
		}
		if value, ok := namedEntities[body]; ok {
			units = append(units, utf16.Encode([]rune(value))...)
		} else {
			units = append(units, utf16.Encode([]rune(whole))...)
		}
	}
	units = append(units, utf16.Encode([]rune(text[last:]))...)
	return string(utf16.Decode(units))
}

func pushText(out []*Inline, value string) []*Inline {
	if value == "" {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Type == "text" {
		out[n-1].Value += value
		return out
	}
	return append(out, &Inline{Type: "text", Value: value})
}

func backtickRun(src string, k int) int {
	n := 0
	for k+n < len(src) && src[k+n] == '`' {
		n++
	}
	return n
}

// findCodeClose は、開きバッククォート列に対応する閉じ列の位置を返す。なければ -1。
func findCodeClose(src string, from, length int) int {
	for k := from; k < len(src); {
		if src[k] != '`' {
			k++
			continue
		}
		run := backtickRun(src, k)
		if run == length {
			return k
		}
		k += run
	}
	return -1
}

// findBracketClose は、[ に対応する ] の位置（入れ子・エスケープ・コードを考慮）を返す。なければ -1。
func findBracketClose(src string, open int) int {
	depth := 0
	for k := open; k < len(src); k++ {
		switch src[k] {
		case '\\':
			k++
		case '`':
			run := backtickRun(src, k)
			if close := findCodeClose(src, k+run, run); close == -1 {
				k = k + run - 1
			} else {
				k = close + run - 1
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

type linkTarget struct {
	label string
	url   string
	title string
	end   int
}

func byteAt(s string, i int) byte {
	if i >= 0 && i < len(s) {
		return s[i]
	}
	return 0
}

// parseLinkTarget は [text](url "title")・[text][ref]・[text] の形を解釈する。
func parseLinkTarget(src string, open int, defs map[string]Definition) *linkTarget {
	close := findBracketClose(src, open)
	if close == -1 {
		return nil
	}
	label := src[open+1 : close]
	k := close + 1
	skipBlank := func() {
		for byteAt(src, k) == ' ' || byteAt(src, k) == '\n' {
			k++
		}
	}
	if byteAt(src, k) == '(' {
		k++
		skipBlank()
		var url strings.Builder
		if byteAt(src, k) == '<' {
			end := strings.IndexByte(src[k:], '>')
			if end == -1 {
				return nil
			}
			url.WriteString(src[k+1 : k+end])
			k += end + 1
		} else {
			depth := 0
			for k < len(src) {
				r, size := decodeRune(src, k)
				if r == '\\' && k+1 < len(src) {
					next, nextSize := decodeRune(src, k+1)
					url.WriteRune(next)
					k += 1 + nextSize
					continue
				}
				if jsstr.IsSpace(r) {
					break
				}
				if r == '(' {
					depth++
				}
				if r == ')' {
					if depth == 0 {
						break
					}
					depth--
				}
				url.WriteString(src[k : k+size])
				k += size
			}
		}
		skipBlank()
		title := ""
		if q := byteAt(src, k); q == '"' || q == '\'' || q == '(' {
			closer := q
			if q == '(' {
				closer = ')'
			}
			end := strings.IndexByte(src[k+1:], closer)
			if end == -1 {
				return nil
			}
			title = src[k+1 : k+1+end]
			k += end + 2
			skipBlank()
		}
		if byteAt(src, k) != ')' {
			return nil
		}
		return &linkTarget{label: label, url: decodeEntities(url.String()), title: decodeEntities(title), end: k + 1}
	}
	ref := label
	end := close + 1
	if byteAt(src, k) == '[' {
		if refClose := strings.IndexByte(src[k:], ']'); refClose != -1 {
			inner := src[k+1 : k+refClose]
			if jsstr.Trim(inner) != "" {
				ref = inner
			}
			end = k + refClose + 1
		}
	}
	def, ok := defs[normalizeLabel(ref)]
	if !ok {
		return nil
	}
	return &linkTarget{label: label, url: def.URL, title: def.Title, end: end}
}

func decodeRune(s string, i int) (rune, int) {
	if i >= len(s) {
		return 0, 0
	}
	return utf8.DecodeRuneInString(s[i:])
}

// isPunctEscape は、\ でエスケープできる ASCII の記号かどうかを返す。
func isPunctEscape(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// isWordChar は文字・数字かどうかを返す。JavaScript では UTF-16 の符号単位で判定していたため、
// BMP の外の文字（サロゲートペア）は文字とみなさない。
func isWordChar(r rune, ok bool) bool {
	return ok && r < 0x10000 && (unicode.IsLetter(r) || unicode.IsNumber(r))
}

// isSpaceRune は、文字が空白か（範囲外で文字がなければ空白とみなす）を返す。
func isSpaceRune(r rune, ok bool) bool { return !ok || jsstr.IsSpace(r) }

// findEmphasisClose は強調の閉じ区切りを探す。同じ長さの区切りを優先し、なければより長い区切りの末尾を使う。
func findEmphasisClose(src string, from int, ch byte, length int) int {
	fallback := -1
	for k := from; k < len(src); k++ {
		c := src[k]
		if c == '\\' {
			k++
			continue
		}
		if c == '`' {
			run := backtickRun(src, k)
			if close := findCodeClose(src, k+run, run); close == -1 {
				k = k + run - 1
			} else {
				k = close + run - 1
			}
			continue
		}
		if c != ch {
			continue
		}
		run := 1
		for byteAt(src, k+run) == ch {
			run++
		}
		rightFlanking := k > from && !isSpaceRune(jsstr.RuneBefore(src, k))
		intraword := ch == '_' && isWordChar(jsstr.RuneAt(src, k+run))
		if rightFlanking && !intraword {
			if run == length {
				return k
			}
			if run > length && fallback == -1 {
				fallback = k + run - length
			}
		}
		k += run - 1
	}
	return fallback
}

var (
	reFootnoteRef = regexp.MustCompile(`^\[\^([^\]` + ws + `]+)\]`)
	reAutoURL     = regexp.MustCompile(`^<((?:[hH][tT][tT][pP][sS]?|[mM][aA][iI][lL][tT][oO]):[^` + ws + `<>]+)>`)
	reAutoEmail   = regexp.MustCompile(`^<([^` + ws + `<>@]+@[^` + ws + `<>@]+\.[^` + ws + `<>@]+)>`)
	reBr          = regexp.MustCompile(`^<[bB][rR][` + ws + `]*/?>`)
	reInlineTag   = regexp.MustCompile(`^(?:</?[a-zA-Z][\w-]*(?:[` + ws + `][^<>]*)?/?>|<!--(?s:.)*?-->)`)
	reBareURL     = regexp.MustCompile(`^(?:https?://|www\.)[^` + ws + `<>]*[^` + ws + `<>?!.,:;*_~)'"、。）」]`)
	reHardBreak   = regexp.MustCompile(` {2,}$`)
	reTrailSpaces = regexp.MustCompile(` +$`)
)

// canStartBareURL は、URL の自動リンクを始められる直前の文字かどうかを返す。
func canStartBareURL(src string, i int) bool {
	r, ok := jsstr.RuneBefore(src, i)
	if !ok {
		return true
	}
	switch r {
	case '*', '_', '~', '(', '（', '「':
		return true
	}
	return jsstr.IsSpace(r)
}

// ParseInline はインライン記法を解釈する。
func ParseInline(src string, defs map[string]Definition) []*Inline {
	var out []*Inline
	var text strings.Builder
	flush := func() {
		out = pushText(out, decodeEntities(text.String()))
		text.Reset()
	}
	i := 0
	for i < len(src) {
		ch := src[i]
		rest := src[i:]

		if ch == '\\' {
			if i+1 < len(src) && src[i+1] == '\n' {
				flush()
				out = append(out, &Inline{Type: "break"})
				i += 2
				continue
			}
			if i+1 < len(src) && isPunctEscape(src[i+1]) {
				if src[i+1] == '&' {
					text.WriteString("&amp;")
				} else {
					text.WriteByte(src[i+1])
				}
				i += 2
				continue
			}
		}

		if ch == '`' {
			run := backtickRun(src, i)
			if close := findCodeClose(src, i+run, run); close != -1 {
				flush()
				value := strings.ReplaceAll(src[i+run:close], "\n", " ")
				if len(value) > 2 && strings.HasPrefix(value, " ") && strings.HasSuffix(value, " ") && jsstr.Trim(value) != "" {
					value = value[1 : len(value)-1]
				}
				out = append(out, &Inline{Type: "code", Value: value})
				i = close + run
				continue
			}
			text.WriteString(strings.Repeat("`", run))
			i += run
			continue
		}

		if ch == '!' && byteAt(src, i+1) == '[' {
			if target := parseLinkTarget(src, i+1, defs); target != nil {
				flush()
				out = append(out, &Inline{Type: "image", URL: target.url, Title: target.title, Alt: PlainText(ParseInline(target.label, defs))})
				i = target.end
				continue
			}
		}

		if ch == '[' {
			if m := reFootnoteRef.FindStringSubmatch(rest); m != nil && !strings.HasPrefix(rest, m[0]+":") {
				flush()
				out = append(out, &Inline{Type: "footnoteRef", Label: m[1]})
				i += len(m[0])
				continue
			}
			if target := parseLinkTarget(src, i, defs); target != nil {
				flush()
				out = append(out, &Inline{Type: "link", URL: target.url, Title: target.title, Children: ParseInline(target.label, defs)})
				i = target.end
				continue
			}
		}

		if ch == '<' {
			auto := reAutoURL.FindStringSubmatch(rest)
			if auto == nil {
				auto = reAutoEmail.FindStringSubmatch(rest)
			}
			if auto != nil {
				flush()
				url := auto[1]
				if !strings.Contains(url, ":") {
					url = "mailto:" + url
				}
				out = append(out, &Inline{Type: "link", URL: url, Children: []*Inline{{Type: "text", Value: auto[1]}}})
				i += len(auto[0])
				continue
			}
			if br := reBr.FindString(rest); br != "" {
				flush()
				out = append(out, &Inline{Type: "break"})
				i += len(br)
				continue
			}
			if tag := reInlineTag.FindString(rest); tag != "" {
				flush()
				out = append(out, &Inline{Type: "html", Value: tag})
				i += len(tag)
				continue
			}
		}

		if (ch == 'h' || ch == 'w') && canStartBareURL(src, i) {
			if url := reBareURL.FindString(rest); url != "" {
				flush()
				href := url
				if strings.HasPrefix(url, "www.") {
					href = "http://" + url
				}
				out = append(out, &Inline{Type: "link", URL: href, Children: []*Inline{{Type: "text", Value: url}}})
				i += len(url)
				continue
			}
		}

		if ch == '*' || ch == '_' || (ch == '~' && byteAt(src, i+1) == '~') {
			run := 1
			for byteAt(src, i+run) == ch {
				run++
			}
			leftFlanking := !isSpaceRune(jsstr.RuneAt(src, i+run))
			intraword := ch == '_' && isWordChar(jsstr.RuneBefore(src, i))
			if leftFlanking && !intraword {
				var lengths []int
				if ch == '~' {
					lengths = []int{2}
				} else {
					for _, n := range []int{min(run, 3), 2, 1} {
						if n <= run && !slices.Contains(lengths, n) {
							lengths = append(lengths, n)
						}
					}
				}
				matched := false
				for _, length := range lengths {
					close := findEmphasisClose(src, i+length, ch, length)
					if close == -1 {
						continue
					}
					flush()
					children := ParseInline(src[i+length:close], defs)
					var node *Inline
					switch {
					case ch == '~':
						node = &Inline{Type: "delete", Children: children}
					case length == 3:
						node = &Inline{Type: "strong", Children: []*Inline{{Type: "emphasis", Children: children}}}
					case length == 2:
						node = &Inline{Type: "strong", Children: children}
					default:
						node = &Inline{Type: "emphasis", Children: children}
					}
					// 開き区切りのうち使わなかった分は文字として残す
					text.WriteString(strings.Repeat(string(ch), run-length))
					if run-length > 0 {
						flush()
					}
					out = append(out, node)
					i = close + length
					matched = true
					break
				}
				if matched {
					continue
				}
			}
			text.WriteString(strings.Repeat(string(ch), run))
			i += run
			continue
		}

		if ch == '\n' {
			if current := text.String(); reHardBreak.MatchString(current) {
				text.Reset()
				text.WriteString(reTrailSpaces.ReplaceAllLiteralString(current, ""))
				flush()
				out = append(out, &Inline{Type: "break"})
			} else {
				text.WriteByte('\n')
			}
			i++
			continue
		}

		text.WriteByte(ch)
		i++
	}
	flush()
	return out
}

// PlainText はインライン要素の表示テキストを返す。
func PlainText(nodes []*Inline) string {
	var sb strings.Builder
	for _, node := range nodes {
		switch node.Type {
		case "text", "code":
			sb.WriteString(node.Value)
		case "image":
			sb.WriteString(node.Alt)
		case "break":
			sb.WriteString("\n")
		case "html":
		case "footnoteRef":
			sb.WriteString("[^" + node.Label + "]")
		default:
			sb.WriteString(PlainText(node.Children))
		}
	}
	return sb.String()
}

func resolveInlines(blocks []*Block, defs map[string]Definition) {
	for _, block := range blocks {
		switch block.Type {
		case "heading", "paragraph":
			block.Inlines = ParseInline(block.Raw, defs)
		case "blockquote", "footnote":
			resolveInlines(block.Children, defs)
		case "list":
			for _, item := range block.Items {
				resolveInlines(item.Children, defs)
			}
		case "table":
			for _, row := range append([]*TableRow{block.Header}, block.Rows...) {
				row.Cells = make([][]*Inline, len(row.Raw))
				for k, cell := range row.Raw {
					row.Cells[k] = ParseInline(cell, defs)
				}
			}
		}
	}
}

var reNewlines = regexp.MustCompile(`\r\n?`)

// NormalizeNewlines は改行を \n にそろえる。
func NormalizeNewlines(text string) string { return reNewlines.ReplaceAllLiteralString(text, "\n") }

// Parse は Markdown を解釈する。
func Parse(text string) *Doc {
	source := frontmatterToCodeBlock(NormalizeNewlines(text))
	lines := strings.Split(source, "\n")
	for k, line := range lines {
		lines[k] = expandTabs(line)
	}
	c := &ctx{definitions: map[string]Definition{}}
	blocks := parseBlocks(lines, c, nil)
	// 参照リンクの定義は文書の後ろにあることが多いので、ブロックを読み終えてからインラインを解釈する
	resolveInlines(blocks, c.definitions)
	return &Doc{Blocks: blocks}
}
