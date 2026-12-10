// Package sourcediff は、Markdown ソースの左右並びの差分と、行番号つきのソース表示の HTML を作る。
package sourcediff

import (
	"strconv"
	"strings"

	"github.com/blackbracken/markv/internal/htmlutil"
	"github.com/blackbracken/markv/internal/markdown"
	"github.com/blackbracken/markv/internal/textdiff"
)

// Unlimited は、変更のない区間を折りたたまないときの context の値。
const Unlimited = -1

type line struct {
	no   int
	text string
}

type diffRow struct {
	eq    bool
	old   *line
	new   *line
	first bool
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(markdown.NormalizeNewlines(text), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// intraLine は行内の単語単位の差分をハイライトする。似ていなければ ok は false。
func intraLine(oldText, newText string) (oldHTML, newHTML string, ok bool) {
	ops := textdiff.DiffTokens(textdiff.SegmentWords(oldText), textdiff.SegmentWords(newText), textdiff.Identity, textdiff.Identity, true)
	if textdiff.SimilarityOfOps(ops, textdiff.Identity) < 0.3 {
		return "", "", false
	}
	render := func(keep textdiff.ChangeType, cls string) string {
		var sb strings.Builder
		for _, op := range ops {
			if op.Type != textdiff.Eq && op.Type != keep {
				continue
			}
			value := htmlutil.EscapeHTML(strings.Join(op.Items, ""))
			if op.Type == textdiff.Eq {
				sb.WriteString(value)
			} else {
				sb.WriteString(`<span class="` + cls + `">` + value + "</span>")
			}
		}
		return sb.String()
	}
	return render(textdiff.Del, "w-del"), render(textdiff.Ins, "w-ins"), true
}

func buildRows(ops []textdiff.Op[string]) []diffRow {
	var rows []diffRow
	oldNo, newNo := 1, 1
	for i := 0; i < len(ops); i++ {
		op := ops[i]
		if op.Type == textdiff.Eq {
			for _, text := range op.Items {
				rows = append(rows, diffRow{eq: true, old: &line{oldNo, text}, new: &line{newNo, text}})
				oldNo++
				newNo++
			}
			continue
		}
		// 削除と追加の塊を左右に並べる
		var del, ins []string
		if op.Type == textdiff.Del {
			del = op.Items
			if i+1 < len(ops) && ops[i+1].Type == textdiff.Ins {
				ins = ops[i+1].Items
				i++
			}
		} else {
			ins = op.Items
		}
		for k := 0; k < max(len(del), len(ins)); k++ {
			row := diffRow{first: k == 0}
			if k < len(del) {
				row.old = &line{oldNo, del[k]}
				oldNo++
			}
			if k < len(ins) {
				row.new = &line{newNo, ins[k]}
				newNo++
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func lineNo(l *line) string {
	if l == nil {
		return ""
	}
	return strconv.Itoa(l.no)
}

func renderRow(row diffRow) string {
	if row.eq {
		value := htmlutil.EscapeHTML(row.old.text)
		return `<tr><td class="no">` + lineNo(row.old) + `</td><td class="code">` + value +
			`</td><td class="no">` + lineNo(row.new) + `</td><td class="code">` + value + "</td></tr>"
	}
	oldHTML, newHTML := "", ""
	if row.old != nil {
		oldHTML = htmlutil.EscapeHTML(row.old.text)
	}
	if row.new != nil {
		newHTML = htmlutil.EscapeHTML(row.new.text)
	}
	if row.old != nil && row.new != nil {
		if o, n, ok := intraLine(row.old.text, row.new.text); ok {
			oldHTML, newHTML = o, n
		}
	}
	oldCls, newCls := "code empty", "code empty"
	if row.old != nil {
		oldCls = "code del"
	}
	if row.new != nil {
		newCls = "code ins"
	}
	trCls := ""
	if row.first {
		trCls = ` class="hunk-start"`
	}
	return `<tr` + trCls + `><td class="no">` + lineNo(row.old) + `</td><td class="` + oldCls + `">` + oldHTML + "</td>" +
		`<td class="no">` + lineNo(row.new) + `</td><td class="` + newCls + `">` + newHTML + "</td></tr>"
}

func renderRows(rows []diffRow) string {
	var sb strings.Builder
	for _, row := range rows {
		sb.WriteString(renderRow(row))
	}
	return sb.String()
}

// ViewHTML は 1 つの版のソースを行番号つきで表示する（HTML の table。行番号は 1 列目）。
func ViewHTML(text string) string {
	lines := splitLines(text)
	if len(lines) == 0 {
		return `<p class="no-diff">内容がありません。</p>`
	}
	var sb strings.Builder
	for i, l := range lines {
		sb.WriteString(`<tr><td class="no">` + strconv.Itoa(i+1) + `</td><td class="code">` + htmlutil.EscapeHTML(l) + "</td></tr>")
	}
	return `<table class="sd sd-single"><colgroup><col class="c-no"><col class="c-code"></colgroup><tbody>` + sb.String() + "</tbody></table>"
}

// DiffHTML は左右並びのソース差分（HTML の table）を作る。
// context は変更の前後に表示する変更なし行の数（Unlimited なら折りたたまない）。
func DiffHTML(oldText, newText string, context int) string {
	ops := textdiff.DiffTokens(splitLines(oldText), splitLines(newText), textdiff.Identity, textdiff.Identity, false)
	if !textdiff.HasChange(ops) {
		return `<p class="no-diff">ソースに差分はありません。</p>`
	}
	rows := buildRows(ops)

	var parts []string
	for i := 0; i < len(rows); {
		start := i
		if !rows[i].eq {
			for i < len(rows) && !rows[i].eq {
				i++
			}
			parts = append(parts, "<tbody>"+renderRows(rows[start:i])+"</tbody>")
			continue
		}
		for i < len(rows) && rows[i].eq {
			i++
		}
		run := rows[start:i]
		// 先頭と末尾の変更なし区間は、変更の側だけに文脈を残す
		head, tail := context, context
		if start == 0 {
			head = 0
		}
		if i == len(rows) {
			tail = 0
		}
		if head == Unlimited || tail == Unlimited || len(run) <= head+tail+2 {
			parts = append(parts, "<tbody>"+renderRows(run)+"</tbody>")
			continue
		}
		hidden := run[head : len(run)-tail]
		parts = append(parts,
			"<tbody>"+renderRows(run[:head])+"</tbody>",
			`<tbody class="fold-ctl"><tr><td colspan="4"><button type="button" class="fold-btn">`+
				"⋯ 変更のない "+strconv.Itoa(len(hidden))+" 行を表示</button></td></tr></tbody>",
			`<tbody class="fold" hidden>`+renderRows(hidden)+"</tbody>",
			"<tbody>"+renderRows(run[len(run)-tail:])+"</tbody>",
		)
	}
	return `<table class="sd"><colgroup><col class="c-no"><col class="c-code"><col class="c-no"><col class="c-code"></colgroup>` +
		strings.Join(parts, "") + "</table>"
}
