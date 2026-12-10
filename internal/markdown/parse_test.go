package markdown

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func inline(src string) string { return RenderInline(ParseInline(src, map[string]Definition{})) }

func types(blocks []*Block) []string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = b.Type
	}
	return out
}

func ranges(blocks []*Block) []string {
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = fmt.Sprintf("%s:%d-%d", b.Type, b.Line, b.EndLine)
	}
	return out
}

func assertEqual[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n got: %#v\nwant: %#v", got, want)
	}
}

func TestParseBlocks(t *testing.T) {
	doc := Parse(strings.Join([]string{
		"# 見出し1", "", "見出し2", "---", "", "段落の1行目", "2行目", "", "> 引用", "", "```ts", "const a = 1;", "```", "",
		"***", "", "1. 一", "2. 二", "", "| a | b |", "|:--|:-:|", "| 1 | 2 |", "", "<details>", "<summary>詳細</summary>",
		"</details>", "", "    インデントされたコード",
	}, "\n"))
	assertEqual(t, types(doc.Blocks), []string{"heading", "heading", "paragraph", "blockquote", "code", "thematicBreak", "list", "table", "html", "code"})
	b := doc.Blocks
	assertEqual(t, b[0].Depth, 1)
	assertEqual(t, b[1].Depth, 2)
	assertEqual(t, b[2].Source, "段落の1行目\n2行目")
	assertEqual(t, b[4].Lang, "ts")
	assertEqual(t, b[6].Ordered, true)
	assertEqual(t, b[7].Align, []string{"left", "center"})
}

func TestParseNestedTaskLooseList(t *testing.T) {
	doc := Parse("- [x] 親\n  - 子1\n  - 子2\n- 次\n\n- ゆるい\n")
	list := doc.Blocks[0]
	assertEqual(t, list.Type, "list")
	assertEqual(t, len(list.Items), 3)
	assertEqual(t, list.Loose, true)
	assertEqual(t, list.Items[0].Checked, Checked)
	assertEqual(t, types(list.Items[0].Children), []string{"paragraph", "list"})
	assertEqual(t, list.Items[0].Source, "- [x] 親\n  - 子1\n  - 子2")
}

func TestListMarkerChangeStartsNewList(t *testing.T) {
	assertEqual(t, types(Parse("- a\n- b\n* c\n").Blocks), []string{"list", "list"})
}

func TestParseInline(t *testing.T) {
	cases := [][2]string{
		{"**太字** と *斜体* と ~~取消~~", "<strong>太字</strong> と <em>斜体</em> と <s>取消</s>"},
		{"`a | b` と ``x ` y``", "<code>a | b</code> と <code>x ` y</code>"},
		{`[リンク](https://example.com "題")`, `<a href="https://example.com" title="題">リンク</a>`},
		{"![図](img/a.png)", `<img src="img/a.png" alt="図">`},
		{"see https://example.com/a.", `see <a href="https://example.com/a">https://example.com/a</a>.`},
		{"行1  \n行2<br>行3", "行1<br>行2<br>行3"},
		{"snake_case_name と 2 * 3 * 4", "snake_case_name と 2 * 3 * 4"},
		{`\*エスケープ\* &amp; &copy;`, "*エスケープ* &amp; ©"},
		{"注釈[^1]", `注釈<sup class="fnref">[^1]</sup>`},
		// 数値参照のサロゲートペアは 1 文字にまとめる
		{"&#xD83D;&#xDE00; &#128512;", "😀 😀"},
		// Object のプロパティ名は文字参照として扱わない
		{"&constructor; &toString;", "&amp;constructor; &amp;toString;"},
	}
	for _, c := range cases {
		if got := inline(c[0]); got != c[1] {
			t.Errorf("inline(%q)\n got: %s\nwant: %s", c[0], got, c[1])
		}
	}
}

func TestReferenceLinksDefinedLater(t *testing.T) {
	doc := Parse("[公式][site] と [site]\n\n[site]: https://example.com \"サイト\"\n")
	assertEqual(t, len(doc.Blocks), 1)
	assertEqual(t, RenderInline(doc.Blocks[0].Inlines),
		`<a href="https://example.com" title="サイト">公式</a> と <a href="https://example.com" title="サイト">site</a>`)
}

func TestBlockLineRanges(t *testing.T) {
	doc := Parse(strings.Join([]string{"---", "title: x", "---", "", "# 見出し", "", "> 引用", "> - 項目", "", "- a", "  続き", "", "  - b", "- c", "", "段落"}, "\n"))
	assertEqual(t, ranges(doc.Blocks), []string{"code:1-3", "heading:5-5", "blockquote:7-8", "list:10-14", "paragraph:16-16"})
	assertEqual(t, ranges(doc.Blocks[2].Children), []string{"paragraph:7-7", "list:8-8"})
	assertEqual(t, ranges(doc.Blocks[3].Items[0].Children), []string{"paragraph:10-11", "list:13-13"})
}

func TestLongFenceIsClosed(t *testing.T) {
	fence := strings.Repeat("`", 1200)
	doc := Parse(fence + "\ncode\n" + fence + "\n\n段落\n")
	assertEqual(t, types(doc.Blocks), []string{"code", "paragraph"})
}
