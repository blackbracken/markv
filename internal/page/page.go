// Package page は、差分や 1 つの版を表示する単体の HTML ページを組み立てる。
package page

import (
	"strconv"
	"strings"

	"github.com/blackbracken/markv/assets"
	"github.com/blackbracken/markv/internal/git"
	"github.com/blackbracken/markv/internal/htmlutil"
	"github.com/blackbracken/markv/internal/markdown"
	"github.com/blackbracken/markv/internal/sourcediff"
)

// Mermaid は jsDelivr から読み込む。Integrity は公式 npm レジストリの mermaid の tarball に含まれる
// dist/mermaid.min.js から計算した値で、配信内容が改ざんされていればブラウザが実行を拒否する。
// バージョンを上げるときは MermaidIntegrity も更新する。
const (
	MermaidVersion   = "12.3.0"
	MermaidURL       = "https://cdn.jsdelivr.net/npm/mermaid@" + MermaidVersion + "/dist/mermaid.min.js"
	MermaidIntegrity = "sha384-HHW54r639fK42Ip0coGF3mz8oSiGn0eEoWNTLs75X7H63pLSDBa0Tqs0RwGmLlXE"
)

// Side は比較する一方の版。
type Side struct {
	// nil は作業ツリー
	Commit *git.CommitInfo
	Path   string
	Exists bool
}

// DiffInput は 2 つの版の差分を表示するページの入力。
type DiffInput struct {
	File    string
	From    Side
	To      Side
	Commits []git.CommitInfo
	// 変更前・変更後の Markdown ソース（ファイルがなければ nil）
	OldText *string
	NewText *string
	// ローカルの mermaid.min.js の中身（指定時は CDN を使わず HTML に埋め込む）
	MermaidJS *string
}

// ViewInput は 1 つの版をそのまま表示するページ（差分なし）の入力。
type ViewInput struct {
	File string
	// 表示する版（ファイルが存在する版だけを渡す）
	Side      Side
	Text      string
	MermaidJS *string
}

// mermaidData は Mermaid の図 1 つ分のデータ（ブラウザ側に JSON で渡す）。
type mermaidData struct {
	Before         *string `json:"before"`
	After          *string `json:"after"`
	SourceDiffHTML string  `json:"sourceDiffHtml"`
}

// toMermaidData は、変更された図にソースの差分を添える（図がなくても JSON では空の配列にする）。
func toMermaidData(entries []markdown.MermaidEntry) []mermaidData {
	out := make([]mermaidData, len(entries))
	for i, e := range entries {
		diff := ""
		if e.Before != nil && e.After != nil && *e.Before != *e.After {
			diff = sourcediff.DiffHTML(*e.Before, *e.After, sourcediff.Unlimited)
		}
		out[i] = mermaidData{Before: e.Before, After: e.After, SourceDiffHTML: diff}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

var statusLabel = map[markdown.Status]string{
	markdown.StatusAdded:    "追加",
	markdown.StatusRemoved:  "削除",
	markdown.StatusModified: "変更",
}

func sideLabel(side Side) string {
	if side.Commit != nil {
		return side.Commit.Short
	}
	return "作業ツリー"
}

func sideHTML(side Side, role string) string {
	missing := ""
	if !side.Exists {
		missing = ` <span class="missing">（ファイルなし）</span>`
	}
	roleHTML := ""
	if role != "" {
		roleHTML = `<span class="role">` + role + "</span>"
	}
	if side.Commit == nil {
		return `<div class="side">` + roleHTML + `<span class="ref">作業ツリー</span>` + missing + "</div>"
	}
	c := side.Commit
	return `<div class="side">` + roleHTML + `<span class="ref" title="` + htmlutil.EscapeHTML(c.Sha) + `">` + htmlutil.EscapeHTML(c.Short) + "</span>" +
		`<span class="subject">` + htmlutil.EscapeHTML(c.Subject) + `</span><span class="meta">` + htmlutil.EscapeHTML(c.Date) + "</span>" + missing + "</div>"
}

func rowClass(row markdown.Row) string {
	cls := "row st-" + string(row.Status)
	if row.Heading {
		cls += " is-heading"
	}
	return cls
}

// rowAttrs は行の属性。元のソースでの行範囲は、レビュー指摘の位置の特定に使う。
func rowAttrs(row markdown.Row, i int) string {
	rangeText := func(r *markdown.LineRange) string { return strconv.Itoa(r[0]) + "-" + strconv.Itoa(r[1]) }
	oldLines, newLines := "", ""
	if row.OldLines != nil {
		oldLines = ` data-ol="` + rangeText(row.OldLines) + `"`
	}
	if row.NewLines != nil {
		newLines = ` data-nl="` + rangeText(row.NewLines) + `"`
	}
	return `class="` + rowClass(row) + `" data-row="` + strconv.Itoa(i) + `"` + oldLines + newLines
}

type commitRef struct {
	Sha     string `json:"sha"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
}

func commitRefOf(side Side) *commitRef {
	if side.Commit == nil {
		return nil
	}
	return &commitRef{Sha: side.Commit.Sha, Short: side.Commit.Short, Subject: side.Commit.Subject}
}

func inlineView(rows []markdown.Row) string {
	if len(rows) == 0 {
		return `<p class="no-diff">内容がありません。</p>`
	}
	parts := make([]string, len(rows))
	for i, row := range rows {
		badge := ""
		if row.Status != markdown.StatusEqual {
			badge = `<span class="badge">` + statusLabel[row.Status] + "</span>"
		}
		parts[i] = "<div " + rowAttrs(row, i) + ">" + badge + `<div class="md">` + row.Inline + "</div></div>"
	}
	return strings.Join(parts, "\n")
}

func splitView(rows []markdown.Row, input DiffInput) string {
	head := `<div class="split-head"><div>変更前 <span class="ref">` + htmlutil.EscapeHTML(sideLabel(input.From)) + "</span></div>" +
		`<div>変更後 <span class="ref">` + htmlutil.EscapeHTML(sideLabel(input.To)) + "</span></div></div>"
	parts := make([]string, len(rows))
	for i, row := range rows {
		cell := func(html, side string) string {
			if html == "" && row.Status != markdown.StatusEqual {
				return `<div class="cell ` + side + ` empty"></div>`
			}
			return `<div class="cell ` + side + `"><div class="md">` + html + "</div></div>"
		}
		parts[i] = "<div " + rowAttrs(row, i) + ">" + cell(row.Old, "old") + cell(row.New, "new") + "</div>"
	}
	return head + strings.Join(parts, "\n")
}

func stats(rows []markdown.Row, mermaid []mermaidData) string {
	count := func(status markdown.Status) string {
		n := 0
		for _, r := range rows {
			if r.Status == status {
				n++
			}
		}
		return strconv.Itoa(n)
	}
	diagrams := 0
	for _, m := range mermaid {
		if !sameText(m.Before, m.After) {
			diagrams++
		}
	}
	items := `<span class="st st-added">+` + count(markdown.StatusAdded) + ` 追加</span>` +
		`<span class="st st-removed">−` + count(markdown.StatusRemoved) + ` 削除</span>` +
		`<span class="st st-modified">~` + count(markdown.StatusModified) + ` 変更</span>`
	if diagrams > 0 {
		items += `<span class="st st-diagram">図 ` + strconv.Itoa(diagrams) + ` 件に変更</span>`
	}
	return `<div class="stats">` + items + "</div>"
}

func sameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func commitList(commits []git.CommitInfo) string {
	if len(commits) == 0 {
		return ""
	}
	var items strings.Builder
	for _, c := range commits {
		items.WriteString(`<li><span class="ref" title="` + htmlutil.EscapeHTML(c.Sha) + `">` + htmlutil.EscapeHTML(c.Short) + "</span> " +
			`<span class="subject">` + htmlutil.EscapeHTML(c.Subject) + `</span> <span class="meta">` + htmlutil.EscapeHTML(c.Author) +
			" · " + htmlutil.EscapeHTML(c.Date) + "</span></li>")
	}
	return `<details class="commits"><summary>この範囲でファイルを変更したコミット（` + strconv.Itoa(len(commits)) + ` 件）</summary><ol>` + items.String() + "</ol></details>"
}

func mermaidScript(mermaid []mermaidData, mermaidJS *string) string {
	if len(mermaid) == 0 {
		return ""
	}
	if mermaidJS != nil {
		return "<script>" + htmlutil.ScriptSafe(*mermaidJS) + "</script>"
	}
	return `<script src="` + MermaidURL + `" integrity="` + MermaidIntegrity + `" ` +
		`crossorigin="anonymous" referrerpolicy="no-referrer"></script>`
}

type viewTab struct {
	name  string // inline / split / source
	label string
	html  string
}

type shell struct {
	title string
	// ヘッダーのうちツールバーより上の部分
	header string
	views  []viewTab
	// 変更箇所のみ・前後の変更へ移動のコントロールを置くか
	diffControls bool
	data         any
	mermaid      []mermaidData
	mermaidJS    *string
}

const diffControls = `<label class="only-changes"><input type="checkbox" id="only-changes"> 変更箇所のみ</label>
    <div class="nav">
      <button type="button" id="prev-change" title="前の変更 (k)">◀ 前</button>
      <span id="change-pos">-</span>
      <button type="button" id="next-change" title="次の変更 (j)">次 ▶</button>
    </div>`

func renderShell(s shell) (string, error) {
	tabs := make([]string, len(s.views))
	sections := make([]string, len(s.views))
	for i, v := range s.views {
		tabs[i] = `<button type="button" role="tab" data-view="` + v.name + `" aria-selected="` + strconv.FormatBool(i == 0) + `">` + v.label + "</button>"
		hidden := ""
		if i != 0 {
			hidden = " hidden"
		}
		sections[i] = `  <section class="view view-` + v.name + `" data-view="` + v.name + `"` + hidden + ">\n" + v.html + "\n  </section>"
	}
	data, err := htmlutil.JSONForScript(s.data)
	if err != nil {
		return "", err
	}
	controls := ""
	if s.diffControls {
		controls = diffControls
	}
	return `<!DOCTYPE html>
<html lang="ja">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="markv">
<title>` + htmlutil.EscapeHTML(s.title) + `</title>
<style>` + assets.StyleCSS + `</style>
</head>
<body>
<header class="top">
` + s.header + `
  <nav class="toolbar">
    <div class="tabs" role="tablist">
      ` + strings.Join(tabs, "\n      ") + `
    </div>
    ` + controls + `
    <button type="button" id="comments-toggle" class="comments-toggle" aria-expanded="false" title="指摘の一覧">指摘 <span class="count" id="comment-count">0</span></button>
  </nav>
</header>
<main>
` + strings.Join(sections, "\n") + `
</main>
<script id="markv-data" type="application/json">` + data + `</script>
` + mermaidScript(s.mermaid, s.mermaidJS) + `
<script>` + htmlutil.ScriptSafe(assets.ClientJS) + `</script>
<script>` + htmlutil.ScriptSafe(assets.ReviewJS) + `</script>
</body>
</html>
`, nil
}

func normalizeSource(text *string) *string {
	if text == nil {
		return nil
	}
	s := markdown.NormalizeNewlines(*text)
	return &s
}

type labels struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type review struct {
	Mode      string     `json:"mode"`
	File      string     `json:"file"`
	OldPath   string     `json:"oldPath"`
	From      *commitRef `json:"from"`
	To        *commitRef `json:"to"`
	OldSource *string    `json:"oldSource"`
	NewSource *string    `json:"newSource"`
	// 同じファイル・同じ比較範囲の HTML を開き直したときに指摘を引き継ぐためのキー
	StorageKey string `json:"storageKey"`
}

type pageData struct {
	Mermaid []mermaidData `json:"mermaid"`
	Labels  labels        `json:"labels"`
	Review  review        `json:"review"`
}

func shaOrWorktree(side Side) string {
	if side.Commit != nil {
		return side.Commit.Sha
	}
	return "worktree"
}

// BuildDiff は 2 つの版の差分を表示するページを作る。
func BuildDiff(input DiffInput) (string, error) {
	oldText, newText := deref(input.OldText), deref(input.NewText)
	diff := markdown.DiffDocuments(markdown.Parse(oldText), markdown.Parse(newText))
	mermaid := toMermaidData(diff.Mermaid)
	renamed := ""
	if input.From.Path != input.To.Path {
		renamed = `<span class="renamed">（` + htmlutil.EscapeHTML(input.From.Path) + ` からリネーム）</span>`
	}
	return renderShell(shell{
		title: input.File + " (" + sideLabel(input.From) + " → " + sideLabel(input.To) + ")",
		header: `  <div class="title-line"><h1 class="file">` + htmlutil.EscapeHTML(input.File) + "</h1>" + renamed + `</div>
  <div class="range">` + sideHTML(input.From, "変更前") + `<span class="arrow">→</span>` + sideHTML(input.To, "変更後") + `</div>
  ` + stats(diff.Rows, mermaid) + `
  ` + commitList(input.Commits),
		views: []viewTab{
			{"inline", "プレビュー差分", inlineView(diff.Rows)},
			{"split", "左右比較", splitView(diff.Rows, input)},
			{"source", "ソース差分", sourcediff.DiffHTML(oldText, newText, 3)},
		},
		diffControls: true,
		data: pageData{
			Mermaid: mermaid,
			Labels:  labels{Before: sideLabel(input.From), After: sideLabel(input.To)},
			Review: review{
				Mode:       "diff",
				File:       input.To.Path,
				OldPath:    input.From.Path,
				From:       commitRefOf(input.From),
				To:         commitRefOf(input.To),
				OldSource:  normalizeSource(input.OldText),
				NewSource:  normalizeSource(input.NewText),
				StorageKey: "markv:v1:" + input.To.Path + ":" + shaOrWorktree(input.From) + ":" + shaOrWorktree(input.To),
			},
		},
		mermaid:   mermaid,
		mermaidJS: input.MermaidJS,
	})
}

// BuildView は 1 つの版をそのまま表示するページを作る（指摘は差分のページと同じようにつけられる）。
func BuildView(input ViewInput) (string, error) {
	label := sideLabel(input.Side)
	doc := markdown.RenderDocument(markdown.Parse(input.Text))
	mermaid := toMermaidData(doc.Mermaid)
	return renderShell(shell{
		title: input.File + " (" + label + ")",
		header: `  <div class="title-line"><h1 class="file">` + htmlutil.EscapeHTML(input.File) + `</h1></div>
  <div class="range">` + sideHTML(input.Side, "") + "</div>",
		views: []viewTab{
			{"inline", "プレビュー", inlineView(doc.Rows)},
			{"source", "ソース", sourcediff.ViewHTML(input.Text)},
		},
		data: pageData{
			Mermaid: mermaid,
			Labels:  labels{Before: label, After: label},
			Review: review{
				Mode:       "view",
				File:       input.File,
				OldPath:    input.Side.Path,
				From:       nil,
				To:         commitRefOf(input.Side),
				OldSource:  nil,
				NewSource:  normalizeSource(&input.Text),
				StorageKey: "markv:v1:" + input.File + ":view:" + shaOrWorktree(input.Side),
			},
		},
		mermaid:   mermaid,
		mermaidJS: input.MermaidJS,
	})
}
