package markdown

import (
	"regexp"
	"strings"
	"testing"
)

func diff(oldText, newText string) DocumentDiff { return DiffDocuments(Parse(oldText), Parse(newText)) }

func statuses(rows []Row) []Status {
	out := make([]Status, len(rows))
	for i, r := range rows {
		out[i] = r.Status
	}
	return out
}

func assertMatch(t *testing.T, s, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(s) {
		t.Errorf("%q does not match %s", s, pattern)
	}
}

func assertNoMatch(t *testing.T, s, pattern string) {
	t.Helper()
	if regexp.MustCompile(pattern).MatchString(s) {
		t.Errorf("%q unexpectedly matches %s", s, pattern)
	}
}

// eventAttr は、実際に解釈される HTML 属性としてイベントハンドラが入っているかを調べる
const eventAttr = `(?i)<[^>]*\son\w+\s*=`

func TestParagraphWordDiff(t *testing.T) {
	rows := diff("今日は晴れです。\n", "今日は雨です。\n").Rows
	assertEqual(t, len(rows), 1)
	assertEqual(t, rows[0].Status, StatusModified)
	assertEqual(t, rows[0].Inline, `<p>今日は<del class="d">晴れ</del><ins class="a">雨</ins>です。</p>`)
	assertEqual(t, rows[0].Old, `<p>今日は<del class="d">晴れ</del>です。</p>`)
	assertEqual(t, rows[0].New, `<p>今日は<ins class="a">雨</ins>です。</p>`)
}

func TestJapaneseChangedCharactersOnly(t *testing.T) {
	rows := diff("設計書を更新しました。\n\nキャッシュサーバーを追加する。\n", "設定書を更新しました。\n\nキャッシュサーバを追加する。\n").Rows
	assertEqual(t, rows[0].Inline, `<p>設<del class="d">計</del><ins class="a">定</ins>書を更新しました。</p>`)
	assertEqual(t, rows[1].Inline, `<p>キャッシュサーバ<del class="d">ー</del>を追加する。</p>`)
}

func TestDiffKeepsFormatting(t *testing.T) {
	rows := diff("これは **重要な** 文です。\n", "これは **とても重要な** 文です。\n").Rows
	assertEqual(t, rows[0].Inline, `<p>これは <ins class="a"><strong>とても</strong></ins><strong>重要な</strong> 文です。</p>`)
}

func TestInsertedBlockDoesNotModifyNeighbors(t *testing.T) {
	rows := diff("# 見出し\n\n段落A\n\n段落C\n", "# 見出し\n\n段落A\n\n段落B\n\n段落C\n").Rows
	assertEqual(t, statuses(rows), []Status{StatusEqual, StatusEqual, StatusAdded, StatusEqual})
	assertEqual(t, rows[0].Heading, true)
	assertEqual(t, rows[2].Old, "")
}

func TestListItemDiff(t *testing.T) {
	rows := diff("- りんご\n- みかん\n", "- りんご\n- みかん（愛媛）\n- ぶどう\n").Rows
	assertEqual(t, len(rows), 1)
	assertEqual(t, rows[0].Status, StatusModified)
	assertEqual(t, rows[0].Inline, `<ul><li>りんご</li><li class="li-modified">みかん<ins class="a">（愛媛）</ins></li><li class="li-added">ぶどう</li></ul>`)
	assertNoMatch(t, rows[0].Old, "ぶどう")
}

func TestNestedListDiff(t *testing.T) {
	rows := diff("- 親\n  - 子A\n  - 子B\n", "- 親\n  - 子A\n  - 子C\n").Rows
	assertMatch(t, rows[0].Inline, `<li class="li-modified">子<del class="d">B</del><ins class="a">C</ins></li>`)
}

func TestTaskCheckChange(t *testing.T) {
	rows := diff("- [ ] 設計\n- [ ] 実装\n", "- [x] 設計\n- [ ] 実装\n").Rows
	assertEqual(t, rows[0].Status, StatusModified)
	assertMatch(t, rows[0].New, `<input type="checkbox" disabled checked> 設計`)
	assertMatch(t, rows[0].Inline, `<del class="d"><input type="checkbox" disabled> </del><ins class="a"><input type="checkbox" disabled checked> </ins>`)
}

func TestTableDiff(t *testing.T) {
	before := "| 名前 | 値 |\n| --- | ---: |\n| A | 1 |\n| B | 2 |\n"
	after := "| 名前 | 値 |\n| --- | ---: |\n| A | 10 |\n| B | 2 |\n| C | 3 |\n"
	rows := diff(before, after).Rows
	assertEqual(t, rows[0].Status, StatusModified)
	assertMatch(t, rows[0].Inline, `<td style="text-align:right"><del class="d">1</del><ins class="a">10</ins></td>`)
	assertMatch(t, rows[0].Inline, `<tr class="tr-added">`)
	assertMatch(t, rows[0].Old, `<tr class="tr-placeholder">`)
}

func TestCodeBlockLineDiff(t *testing.T) {
	rows := diff("```js\nconst a = 1;\nconst b = 2;\n```\n", "```js\nconst a = 1;\nconst b = 3;\n```\n").Rows
	assertMatch(t, rows[0].Inline, `<span class="ln ln-del">const b = 2;</span><span class="ln ln-ins">const b = 3;</span>`)
}

func str(s string) *string { return &s }

func TestMermaidPair(t *testing.T) {
	d := diff("```mermaid\nflowchart TD\n  A --> B\n```\n", "```mermaid\nflowchart TD\n  A --> B\n  B --> C\n```\n")
	assertEqual(t, d.Rows[0].Status, StatusModified)
	assertEqual(t, d.Mermaid, []MermaidEntry{{Before: str("flowchart TD\n  A --> B"), After: str("flowchart TD\n  A --> B\n  B --> C")}})
	assertEqual(t, d.Rows[0].Inline, `<div class="mm-slot" data-mm="0" data-side="inline"></div>`)
	assertMatch(t, d.Rows[0].Old, `data-side="before"`)
	assertMatch(t, d.Rows[0].New, `data-side="after"`)
}

func TestAddedMermaidHasNoBefore(t *testing.T) {
	d := diff("本文\n", "本文\n\n```mermaid\nflowchart TD\n  A --> B\n```\n")
	assertEqual(t, d.Mermaid, []MermaidEntry{{Before: nil, After: str("flowchart TD\n  A --> B")}})
}

func TestSameRenderingIsEqual(t *testing.T) {
	assertEqual(t, diff("*強調*\n", "_強調_\n").Rows[0].Status, StatusEqual)
}

func allHTML(rows []Row) string {
	var parts []string
	for _, r := range rows {
		parts = append(parts, r.Inline+r.Old+r.New)
	}
	return strings.Join(parts, "\n")
}

func TestSanitizesRawHTMLAndURLs(t *testing.T) {
	evil := strings.Join([]string{
		"<script>alert(1)</script>",
		"",
		"[link](javascript:alert(1)) [tab](java\tscript:alert(1)) ![img](javascript:alert(1))",
		"",
		`<img src="x" onerror="alert(1)">`,
		"",
		`<div onclick="alert(1)" class="mm-slot">x</div>`,
		"",
		`説明 <span onmouseover="alert(1)">x</span> と <a href="javascript:alert(1)">a</a>`,
	}, "\n")
	html := allHTML(diff("", evil).Rows)
	assertNoMatch(t, html, `(?i)<script`)
	assertNoMatch(t, html, `(?i)href="[^"]*script:`)
	assertNoMatch(t, html, `(?i)src="[^"]*script:`)
	assertNoMatch(t, html, eventAttr)
	assertNoMatch(t, html, `<div[^>]*mm-slot[^>]*>x`)
}

func TestSanitizesRawHTMLInModifiedParagraph(t *testing.T) {
	assertNoMatch(t, allHTML(diff("説明 <b>旧</b>\n", "説明 <img src=x onerror=alert(1)>\n").Rows), eventAttr)
}

func TestFrontmatterIsYamlCode(t *testing.T) {
	rows := diff("---\ntitle: 旧\n---\n\n本文\n", "---\ntitle: 新\n---\n\n本文\n").Rows
	assertEqual(t, rows[0].Status, StatusModified)
	assertMatch(t, rows[0].Inline, `language-yaml`)
	assertEqual(t, rows[1].Status, StatusEqual)
}

func TestRowLineRanges(t *testing.T) {
	rows := diff("# A\n\n消える段落\n\n同じ段落\n", "# A\n\n同じ段落\n\n増えた段落\n").Rows
	type summary struct {
		status   Status
		old, new *LineRange
	}
	got := make([]summary, len(rows))
	for i, r := range rows {
		got[i] = summary{r.Status, r.OldLines, r.NewLines}
	}
	assertEqual(t, got, []summary{
		{StatusEqual, &LineRange{1, 1}, &LineRange{1, 1}},
		{StatusRemoved, &LineRange{3, 3}, nil},
		{StatusEqual, &LineRange{5, 5}, &LineRange{3, 3}},
		{StatusAdded, nil, &LineRange{5, 5}},
	})
}
