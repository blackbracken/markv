package markdown

import (
	"slices"
	"strconv"
	"strings"

	"github.com/blackbracken/markv/internal/htmlutil"
	"github.com/blackbracken/markv/internal/textdiff"
)

// LineRange は元の Markdown ソースでの行範囲（1 始まり、両端を含む）。
type LineRange [2]int

// Row はトップレベルのブロック 1 つ分の描画結果（HTML）。
type Row struct {
	Status Status
	// 「変更箇所のみ表示」でも文脈として残す見出し行か
	Heading bool
	Inline  string
	Old     string
	New     string
	// 変更前のソースでの行範囲（変更前に存在しないブロックは nil）
	OldLines *LineRange
	// 変更後のソースでの行範囲（変更後に存在しないブロックは nil）
	NewLines *LineRange
}

// MermaidEntry は Mermaid の図の変更前・変更後のソース（存在しない側は nil）。
type MermaidEntry struct {
	Before *string
	After  *string
}

// DocumentDiff は文書の差分の描画結果。
type DocumentDiff struct {
	Rows    []Row
	Mermaid []MermaidEntry
}

func kindOf(b *Block) string {
	switch b.Type {
	case "code":
		if b.Lang == "mermaid" {
			return "mermaid"
		}
		return "code"
	case "list":
		return listTag(b)
	}
	return b.Type
}

func thresholdOf(kind string) float64 {
	switch kind {
	case "mermaid":
		return 0 // 同じ位置の図同士は常に対にしてダイアグラム差分を見せる
	case "table", "ol", "ul":
		return 0.2
	}
	return 0.3
}

func alignAttr(aligns []string, i int) string {
	if i < len(aligns) && aligns[i] != "" {
		return ` style="text-align:` + aligns[i] + `"`
	}
	return ""
}

func wrapBlock(className, html string) string {
	return `<div class="blk ` + className + `">` + html + "</div>"
}

func checkbox(c Check) string {
	if c == Checked {
		return `<input type="checkbox" disabled checked> `
	}
	return `<input type="checkbox" disabled> `
}

func liOpen(classes []string) string {
	if len(classes) > 0 {
		return `<li class="` + strings.Join(classes, " ") + `">`
	}
	return "<li>"
}

func listTag(list *Block) string {
	if list.Ordered {
		return "ol"
	}
	return "ul"
}

func hasTasks(items []*ListItem) bool {
	return slices.ContainsFunc(items, func(item *ListItem) bool { return item.Checked != NoCheck })
}

func listOpen(list *Block, tasks bool) string {
	start := ""
	if list.Ordered && list.Start != 1 {
		start = ` start="` + strconv.Itoa(list.Start) + `"`
	}
	cls := ""
	if tasks {
		cls = ` class="contains-task-list"`
	}
	return "<" + listTag(list) + start + cls + ">"
}

func listClose(list *Block) string { return "</" + listTag(list) + ">" }

func tableHTML(head, body string) string {
	if body == "" {
		return "<table><thead>" + head + "</thead></table>"
	}
	return "<table><thead>" + head + "</thead><tbody>" + body + "</tbody></table>"
}

func codeHTML(lang, inner string) string {
	cls := ""
	if lang != "" {
		cls = ` class="language-` + htmlutil.EscapeHTML(lang) + `"`
	}
	return "<pre><code" + cls + ">" + inner + "</code></pre>"
}

func footnoteHTML(label, inner string) string {
	return `<div class="footnote-def"><sup>[^` + htmlutil.EscapeHTML(label) + "]</sup> " + inner + "</div>"
}

// mermaidSlot は、ブラウザ側で Mermaid の図を描画する場所。
func mermaidSlot(index int, side string) string {
	return `<div class="mm-slot" data-mm="` + strconv.Itoa(index) + `" data-side="` + side + `"></div>`
}

func ptr(s string) *string { return &s }

// renderer は描画中に現れた Mermaid の図を集める。
type renderer struct {
	mermaid []MermaidEntry
}

func (r *renderer) register(before, after *string) int {
	r.mermaid = append(r.mermaid, MermaidEntry{Before: before, After: after})
	return len(r.mermaid) - 1
}

// -----------------------------------------------------------------------------
// 差分のないブロックの描画

// plain は差分のないブロックを描画する。status（StatusEqual / StatusAdded / StatusRemoved）は
// ブロックがどちらの版にあるかで、Mermaid の図を変更前・変更後のどちらとして登録するかに使う。
func (r *renderer) plain(b *Block, status Status, tight bool) string {
	switch b.Type {
	case "heading":
		depth := strconv.Itoa(b.Depth)
		return "<h" + depth + ">" + RenderInline(b.Inlines) + "</h" + depth + ">"
	case "paragraph":
		if tight {
			return RenderInline(b.Inlines)
		}
		return "<p>" + RenderInline(b.Inlines) + "</p>"
	case "code":
		if b.Lang == "mermaid" {
			var before, after *string
			if status != StatusAdded {
				before = ptr(b.Value)
			}
			if status != StatusRemoved {
				after = ptr(b.Value)
			}
			return mermaidSlot(r.register(before, after), "inline")
		}
		return codeHTML(b.Lang, htmlutil.EscapeHTML(b.Value))
	case "thematicBreak":
		return "<hr>"
	case "blockquote":
		return "<blockquote>" + r.plainBlocks(b.Children, status) + "</blockquote>"
	case "list":
		var sb strings.Builder
		for _, item := range b.Items {
			sb.WriteString(r.plainItem(item, b, status, nil))
		}
		return listOpen(b, hasTasks(b.Items)) + sb.String() + listClose(b)
	case "table":
		var body strings.Builder
		for _, row := range b.Rows {
			body.WriteString(plainRow(row, b.Align, "td", ""))
		}
		return tableHTML(plainRow(b.Header, b.Align, "th", ""), body.String())
	case "html":
		return `<pre class="raw-html"><code>` + htmlutil.EscapeHTML(b.Value) + "</code></pre>"
	default: // footnote
		return footnoteHTML(b.Label, r.plainBlocks(b.Children, status))
	}
}

func (r *renderer) plainBlocks(blocks []*Block, status Status) string {
	var sb strings.Builder
	for _, c := range blocks {
		sb.WriteString(r.plain(c, status, false))
	}
	return sb.String()
}

func (r *renderer) plainItem(item *ListItem, list *Block, status Status, extraClasses []string) string {
	var classes []string
	box := ""
	if item.Checked != NoCheck {
		classes = append(classes, "task-list-item")
		box = checkbox(item.Checked)
	}
	classes = append(classes, extraClasses...)
	var body strings.Builder
	for _, c := range item.Children {
		body.WriteString(r.plain(c, status, !list.Loose))
	}
	return liOpen(classes) + box + body.String() + "</li>"
}

func plainRow(row *TableRow, aligns []string, tag, className string) string {
	var sb strings.Builder
	if className != "" {
		sb.WriteString(`<tr class="` + className + `">`)
	} else {
		sb.WriteString("<tr>")
	}
	for i, cell := range row.Cells {
		sb.WriteString("<" + tag + alignAttr(aligns, i) + ">" + RenderInline(cell) + "</" + tag + ">")
	}
	sb.WriteString("</tr>")
	return sb.String()
}

// -----------------------------------------------------------------------------
// ブロック列の対応付け

func (r *renderer) alignBlocks(olds, news []*Block) []aligned[*Block] {
	opts := bySource(func(b *Block) string { return b.Source })
	opts.kind = kindOf
	opts.threshold = thresholdOf
	return align(olds, news, opts)
}

func lineRange(b *Block) *LineRange {
	if b == nil {
		return nil
	}
	return &LineRange{b.Line, b.EndLine}
}

func (r *renderer) renderRow(a aligned[*Block], tight bool) Row {
	base := a.new
	if base == nil {
		base = a.old
	}
	row := Row{Status: a.status, Heading: base.Type == "heading", OldLines: lineRange(a.old), NewLines: lineRange(a.new)}
	switch a.status {
	case StatusEqual:
		html := r.plain(a.new, StatusEqual, tight)
		row.Inline, row.Old, row.New = html, html, html
	case StatusAdded:
		html := r.plain(a.new, StatusAdded, tight)
		row.Inline, row.New = html, html
	case StatusRemoved:
		html := r.plain(a.old, StatusRemoved, tight)
		row.Inline, row.Old = html, html
	default:
		if t := r.modified(a.old, a.new, tight); t.Changed {
			row.Inline, row.Old, row.New = t.Inline, t.Old, t.New
		} else {
			// ソースは違うが描画結果に差がない（書式の書き方だけ変わったなど）
			html := r.plain(a.new, StatusEqual, tight)
			row.Status, row.Inline, row.Old, row.New = StatusEqual, html, html, html
		}
	}
	return row
}

// blockList はネストしたブロック列（引用やリスト項目の中身）の差分を描画する。
func (r *renderer) blockList(olds, news []*Block, tight bool) Triple {
	var out Triple
	for _, a := range r.alignBlocks(olds, news) {
		row := r.renderRow(a, tight)
		switch row.Status {
		case StatusAdded:
			row.Inline, row.New = wrapBlock("blk-added", row.Inline), wrapBlock("blk-added", row.New)
		case StatusRemoved:
			row.Inline, row.Old = wrapBlock("blk-removed", row.Inline), wrapBlock("blk-removed", row.Old)
		}
		out.add(Triple{Inline: row.Inline, Old: row.Old, New: row.New, Changed: row.Status != StatusEqual})
	}
	return out
}

// -----------------------------------------------------------------------------
// 変更されたブロックの描画

func (r *renderer) modified(o, n *Block, tight bool) Triple {
	switch {
	case o.Type == "paragraph" && n.Type == "paragraph":
		t := inlineTriple(o.Inlines, n.Inlines)
		if tight {
			return t
		}
		return t.wrap("<p>", "</p>")
	case o.Type == "heading" && n.Type == "heading":
		t := inlineTriple(o.Inlines, n.Inlines)
		od, nd := strconv.Itoa(o.Depth), strconv.Itoa(n.Depth)
		return Triple{
			Inline:  "<h" + nd + ">" + t.Inline + "</h" + nd + ">",
			Old:     "<h" + od + ">" + t.Old + "</h" + od + ">",
			New:     "<h" + nd + ">" + t.New + "</h" + nd + ">",
			Changed: t.Changed || o.Depth != n.Depth,
		}
	case o.Type == "code" && n.Type == "code":
		if o.Lang == "mermaid" && n.Lang == "mermaid" {
			index := r.register(ptr(o.Value), ptr(n.Value))
			return Triple{
				Inline:  mermaidSlot(index, "inline"),
				Old:     mermaidSlot(index, "before"),
				New:     mermaidSlot(index, "after"),
				Changed: o.Value != n.Value,
			}
		}
		return codeTriple(o, n)
	case o.Type == "list" && n.Type == "list":
		return r.listTriple(o, n)
	case o.Type == "blockquote" && n.Type == "blockquote":
		return r.blockList(o.Children, n.Children, false).wrap("<blockquote>", "</blockquote>")
	case o.Type == "table" && n.Type == "table":
		if t, ok := r.tableTriple(o, n); ok {
			return t
		}
	case o.Type == "footnote" && n.Type == "footnote":
		t := r.blockList(o.Children, n.Children, false)
		return Triple{
			Inline:  footnoteHTML(n.Label, t.Inline),
			Old:     footnoteHTML(n.Label, t.Old),
			New:     footnoteHTML(n.Label, t.New),
			Changed: t.Changed || o.Label != n.Label,
		}
	}
	// 対応付けられないほど違うブロックは「削除＋追加」として並べる
	oldHTML := wrapBlock("blk-removed", r.plain(o, StatusRemoved, false))
	newHTML := wrapBlock("blk-added", r.plain(n, StatusAdded, false))
	return Triple{Inline: oldHTML + newHTML, Old: oldHTML, New: newHTML, Changed: true}
}

func codeTriple(o, n *Block) Triple {
	ops := textdiff.DiffTokens(strings.Split(o.Value, "\n"), strings.Split(n.Value, "\n"), textdiff.Identity, textdiff.Identity, false)
	lang := n.Lang
	if lang == "" {
		lang = o.Lang
	}
	render := func(variant Variant) string {
		var sb strings.Builder
		for _, op := range ops {
			if !variant.shows(op.Type) {
				continue
			}
			cls := "ln"
			if op.Type == textdiff.Del {
				cls = "ln ln-del"
			} else if op.Type == textdiff.Ins {
				cls = "ln ln-ins"
			}
			for _, line := range op.Items {
				text := " "
				if line != "" {
					text = htmlutil.EscapeHTML(line)
				}
				sb.WriteString(`<span class="` + cls + `">` + text + "</span>")
			}
		}
		return codeHTML(lang, sb.String())
	}
	return Triple{
		Inline:  render(VariantInline),
		Old:     render(VariantOld),
		New:     render(VariantNew),
		Changed: o.Lang != n.Lang || textdiff.HasChange(ops),
	}
}

func (r *renderer) listTriple(o, n *Block) Triple {
	var out Triple
	for _, a := range align(o.Items, n.Items, bySource(func(item *ListItem) string { return item.Source })) {
		if a.status == StatusModified {
			if t := r.itemTriple(a.old, a.new, o, n); t.Changed {
				out.add(t)
				continue
			}
		}
		switch a.status {
		case StatusEqual, StatusModified:
			li := r.plainItem(a.new, n, StatusEqual, nil)
			out.add(Triple{Inline: li, Old: li, New: li})
		case StatusAdded:
			li := r.plainItem(a.new, n, StatusAdded, []string{"li-added"})
			out.add(Triple{Inline: li, New: li, Changed: true})
		default:
			li := r.plainItem(a.old, o, StatusRemoved, []string{"li-removed"})
			out.add(Triple{Inline: li, Old: li, Changed: true})
		}
	}
	tasks := hasTasks(o.Items) || hasTasks(n.Items)
	return Triple{
		Inline:  listOpen(n, tasks) + out.Inline + listClose(n),
		Old:     listOpen(o, tasks) + out.Old + listClose(o),
		New:     listOpen(n, tasks) + out.New + listClose(n),
		Changed: out.Changed,
	}
}

func (r *renderer) itemTriple(oi, ni *ListItem, oList, nList *Block) Triple {
	t := r.blockList(oi.Children, ni.Children, !oList.Loose && !nList.Loose)
	isTask := oi.Checked != NoCheck || ni.Checked != NoCheck
	checkChanged := oi.Checked != ni.Checked
	classes := []string{"li-modified"}
	if isTask {
		classes = []string{"task-list-item", "li-modified"}
	}
	prefix := func(variant Variant) string {
		switch {
		case !isTask:
			return ""
		case variant == VariantOld:
			return checkbox(oi.Checked)
		case variant == VariantNew || !checkChanged:
			return checkbox(ni.Checked)
		}
		return `<del class="d">` + checkbox(oi.Checked) + `</del><ins class="a">` + checkbox(ni.Checked) + "</ins>"
	}
	li := func(variant Variant, body string) string { return liOpen(classes) + prefix(variant) + body + "</li>" }
	return Triple{
		Inline:  li(VariantInline, t.Inline),
		Old:     li(VariantOld, t.Old),
		New:     li(VariantNew, t.New),
		Changed: t.Changed || checkChanged,
	}
}

func (r *renderer) tableTriple(o, n *Block) (Triple, bool) {
	if len(o.Header.Cells) != len(n.Header.Cells) {
		return Triple{}, false
	}
	placeholder := `<tr class="tr-placeholder">` + strings.Repeat("<td></td>", len(n.Header.Cells)) + "</tr>"

	// pair は対応付けた行の組を、変更があればセル単位の差分として描画する。
	pair := func(or, nr *TableRow, tag string) Triple {
		cells := make([]Triple, len(nr.Cells))
		changed := false
		for i, cell := range nr.Cells {
			var oldCell []*Inline
			if i < len(or.Cells) {
				oldCell = or.Cells[i]
			}
			cells[i] = inlineTriple(oldCell, cell)
			changed = changed || cells[i].Changed
		}
		if !changed {
			tr := plainRow(nr, n.Align, tag, "")
			return Triple{Inline: tr, Old: tr, New: tr}
		}
		out := Triple{Inline: "<tr>", Old: "<tr>", New: "<tr>", Changed: true}
		for i, t := range cells {
			out.add(t.wrap("<"+tag+alignAttr(n.Align, i)+">", "</"+tag+">"))
		}
		out.add(Triple{Inline: "</tr>", Old: "</tr>", New: "</tr>"})
		return out
	}

	head := pair(o.Header, n.Header, "th")
	body := Triple{Changed: head.Changed}
	for _, a := range align(o.Rows, n.Rows, bySource(func(row *TableRow) string { return row.Source })) {
		switch a.status {
		case StatusEqual, StatusModified:
			body.add(pair(a.old, a.new, "td"))
		case StatusAdded:
			tr := plainRow(a.new, n.Align, "td", "tr-added")
			body.add(Triple{Inline: tr, Old: placeholder, New: tr, Changed: true})
		default:
			tr := plainRow(a.old, o.Align, "td", "tr-removed")
			body.add(Triple{Inline: tr, Old: tr, New: placeholder, Changed: true})
		}
	}
	return Triple{
		Inline:  tableHTML(head.Inline, body.Inline),
		Old:     tableHTML(head.Old, body.Old),
		New:     tableHTML(head.New, body.New),
		Changed: body.Changed,
	}, true
}

// DiffDocuments は 2 つの版の差分を描画する。
func DiffDocuments(oldDoc, newDoc *Doc) DocumentDiff {
	r := &renderer{}
	var rows []Row
	for _, a := range r.alignBlocks(oldDoc.Blocks, newDoc.Blocks) {
		rows = append(rows, r.renderRow(a, false))
	}
	return DocumentDiff{Rows: rows, Mermaid: r.mermaid}
}

// RenderDocument は 1 つの版を差分なしで描画する（すべての行が変更なしになる）。
func RenderDocument(doc *Doc) DocumentDiff {
	r := &renderer{}
	var rows []Row
	for _, b := range doc.Blocks {
		rows = append(rows, r.renderRow(aligned[*Block]{status: StatusEqual, old: b, new: b}, false))
	}
	return DocumentDiff{Rows: rows, Mermaid: r.mermaid}
}
