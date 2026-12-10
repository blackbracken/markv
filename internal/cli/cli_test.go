package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// gitEnv は、テスト用のリポジトリを作る git が利用者の設定（署名の強制など）に影響されないようにする環境変数
var gitEnv = append(os.Environ(),
	"GIT_CONFIG_GLOBAL=/dev/null",
	"GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=test",
	"GIT_AUTHOR_EMAIL=test@example.com",
	"GIT_COMMITTER_NAME=test",
	"GIT_COMMITTER_EMAIL=test@example.com",
)

type fixture struct {
	t   *testing.T
	dir string
}

func (f fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	cmd.Env = gitEnv
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f fixture) write(rel, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, rel), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f fixture) commit(message string) {
	f.git("add", "-A")
	f.git("commit", "-q", "-m", message)
}

// newFixture は 3 つのコミット（作成・更新・リネーム）を持つリポジトリを作る。
func newFixture(t *testing.T) fixture {
	f := fixture{t: t, dir: t.TempDir()}
	f.git("init", "-q", "-b", "main")
	if err := os.Mkdir(filepath.Join(f.dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write("docs/a.md", "# 設計\n\n概要です。\n\n```mermaid\nflowchart TD\n  A --> B\n```\n")
	f.commit("first")
	f.write("docs/a.md", "# 設計\n\n概要を更新しました。\n\n```mermaid\nflowchart TD\n  A --> B\n  B --> C\n```\n")
	f.commit("second")
	f.git("mv", "docs/a.md", "docs/b.md")
	f.commit("rename")
	return f
}

// run は markv を実行し、終了コードと出力した HTML を返す。
func (f fixture) run(args ...string) (int, string) {
	f.t.Helper()
	out := filepath.Join(f.t.TempDir(), "out.html")
	var stdout, stderr bytes.Buffer
	code := Main(append(append([]string{"-C", f.dir}, args...), "--no-open", "-o", out), &stdout, &stderr)
	if code != 0 {
		return code, ""
	}
	html, err := os.ReadFile(out)
	if err != nil {
		f.t.Fatal(err)
	}
	return code, string(html)
}

func assertMatch(t *testing.T, s, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(s) {
		t.Errorf("does not match %s", pattern)
	}
}

func assertNoMatch(t *testing.T, s, pattern string) {
	t.Helper()
	if regexp.MustCompile(pattern).MatchString(s) {
		t.Errorf("unexpectedly matches %s", pattern)
	}
}

var dataRe = regexp.MustCompile(`(?s)<script id="markv-data" type="application/json">(.*?)</script>`)

type commitJSON struct {
	Sha string `json:"sha"`
}

type pageJSON struct {
	Mermaid []json.RawMessage `json:"mermaid"`
	Review  struct {
		Mode       string      `json:"mode"`
		File       string      `json:"file"`
		From       *commitJSON `json:"from"`
		To         *commitJSON `json:"to"`
		OldSource  *string     `json:"oldSource"`
		NewSource  *string     `json:"newSource"`
		StorageKey string      `json:"storageKey"`
	} `json:"review"`
}

func pageData(t *testing.T, html string) (pageJSON, string) {
	t.Helper()
	m := dataRe.FindStringSubmatch(html)
	if m == nil {
		t.Fatal("markv-data not found")
	}
	var data pageJSON
	if err := json.Unmarshal([]byte(m[1]), &data); err != nil {
		t.Fatal(err)
	}
	return data, m[1]
}

func mainHTML(html string) string {
	return html[strings.Index(html, "<main>"):strings.Index(html, "</main>")]
}

func TestDiffBetweenCommitsFollowsRename(t *testing.T) {
	f := newFixture(t)
	code, html := f.run("docs/b.md", "HEAD~2", "HEAD")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	assertMatch(t, html, `docs/a\.md からリネーム`)
	assertMatch(t, html, `<ins class="a">を更新しました</ins>`)
	assertMatch(t, html, `"before":"flowchart TD\\n  A --> B"`)
	assertMatch(t, html, `この範囲でファイルを変更したコミット（2 件）`)
	// Mermaid は CDN から改ざん検知つきで読み込む
	assertMatch(t, html, `<script src="https://cdn\.jsdelivr\.net/npm/mermaid@12\.3\.0/dist/mermaid\.min\.js" integrity="sha384-`)
}

func TestEmbedsReviewData(t *testing.T) {
	f := newFixture(t)
	f.write("docs/b.md", "# 設計\n\n概要を更新しました。\n\n</script><script>alert(1)</script>\n")
	code, html := f.run("-w", "docs/b.md", "HEAD")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	// 変更前・変更後のソースでの行範囲
	assertMatch(t, html, `<div class="row st-equal is-heading" data-row="0" data-ol="1-1" data-nl="1-1">`)
	assertMatch(t, html, `<div class="row st-added" data-row="\d+" data-nl="5-5">`)
	// 該当箇所を示すためのソースは、script 要素を閉じられないようにエスケープして埋め込む
	data, raw := pageData(t, html)
	assertNoMatch(t, raw, `(?i)</script>`)
	if data.Review.File != "docs/b.md" || data.Review.To != nil {
		t.Errorf("unexpected review: %+v", data.Review)
	}
	assertMatch(t, *data.Review.NewSource, `</script><script>alert\(1\)</script>`)
	assertMatch(t, data.Review.StorageKey, `^markv:v1:docs/b\.md:[0-9a-f]{40}:worktree$`)
	// ツールバーには指摘の一覧を開くボタンだけを置く（書き出しは一覧の中から）
	assertMatch(t, html, `<button type="button" id="comments-toggle"[^>]*>指摘 <span class="count" id="comment-count">0</span></button>`)
	assertNoMatch(t, html, `id="export-prompt"|class="legend"`)
	assertMatch(t, html, `markv のレビュー指摘機能`)
}

func TestViewWorktreeFile(t *testing.T) {
	f := newFixture(t)
	f.write("docs/b.md", "# 設計\n\n作業中の内容。\n")
	code, html := f.run("docs/b.md")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	assertMatch(t, html, `<title>docs/b\.md \(作業ツリー\)</title>`)
	// すべて変更なしの行として描画し、指摘の位置を示すための行範囲は持つ
	body := mainHTML(html)
	assertMatch(t, body, `<div class="row st-equal" data-row="1" data-ol="3-3" data-nl="3-3"><div class="md"><p>作業中の内容。</p>`)
	assertNoMatch(t, body, `st-added|st-removed|st-modified|<ins|<del`)
	// ソースは行番号つきの 1 列の表
	assertMatch(t, body, `(?s)<table class="sd sd-single">.*<td class="no">3</td><td class="code">作業中の内容。</td>`)
	// タブはプレビューとソースだけで、変更箇所のナビゲーションは置かない
	assertMatch(t, html, `data-view="inline" aria-selected="true">プレビュー</button>`)
	assertMatch(t, html, `data-view="source" aria-selected="false">ソース</button>`)
	assertNoMatch(t, html, `data-view="split"|id="only-changes"|id="next-change"|class="commits"`)
	assertMatch(t, html, `id="comments-toggle"`)
	data, raw := pageData(t, html)
	if data.Review.Mode != "view" || data.Review.From != nil || data.Review.To != nil || data.Review.OldSource != nil {
		t.Errorf("unexpected review: %+v", data.Review)
	}
	if *data.Review.NewSource != "# 設計\n\n作業中の内容。\n" || data.Review.StorageKey != "markv:v1:docs/b.md:view:worktree" {
		t.Errorf("unexpected review: %+v", data.Review)
	}
	// 図がなくても mermaid は空の配列にする
	assertMatch(t, raw, `^\{"mermaid":\[\],`)
}

func TestDiffWithOneCommit(t *testing.T) {
	f := newFixture(t)
	code, html := f.run("docs/b.md", "HEAD~2")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	assertMatch(t, html, `docs/a\.md からリネーム`)
	assertMatch(t, html, `<ins class="a">を更新しました</ins>`)
	data, _ := pageData(t, html)
	if data.Review.Mode != "diff" ||
		data.Review.From.Sha != strings.TrimSpace(f.git("rev-parse", "HEAD~2")) ||
		data.Review.To.Sha != strings.TrimSpace(f.git("rev-parse", "HEAD")) {
		t.Errorf("unexpected review: %+v", data.Review)
	}
}

func TestWorktreeDiffWithoutCommit(t *testing.T) {
	f := newFixture(t)
	f.write("docs/b.md", "# 設計\n\n概要を更新しました。未コミット。\n")
	code, html := f.run("-w", "docs/b.md")
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	assertMatch(t, html, `<ins class="a">未コミット。</ins>`)
	assertMatch(t, html, `作業ツリー`)
	data, _ := pageData(t, html)
	if data.Review.Mode != "diff" || data.Review.From.Sha != strings.TrimSpace(f.git("rev-parse", "HEAD")) || data.Review.To != nil {
		t.Errorf("unexpected review: %+v", data.Review)
	}
}

func TestErrors(t *testing.T) {
	f := newFixture(t)
	// 存在しないファイル・コミット
	if code, _ := f.run("docs/none.md"); code != 1 {
		t.Errorf("missing file: exit code %d", code)
	}
	if code, _ := f.run("docs/b.md", "no-such-ref"); code != 1 {
		t.Errorf("missing ref: exit code %d", code)
	}
	// オプションで始まるコミット指定は拒否する
	if code, _ := f.run("docs/b.md", "--", "--output=/tmp/x"); code == 0 {
		t.Error("option-like ref must be rejected")
	}
	// 引数が足りない・多すぎる、不明なオプション
	for _, args := range [][]string{
		{"--no-open"},
		{"-w", "docs/b.md", "HEAD~1", "HEAD", "--no-open"},
		{"docs/b.md", "a", "b", "c", "--no-open"},
		{"--unknown", "docs/b.md"},
		{"-o"},
		{"--no-open=1", "docs/b.md"},
	} {
		var stdout, stderr bytes.Buffer
		if code := Main(args, &stdout, &stderr); code != 2 {
			t.Errorf("%v: exit code %d", args, code)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"-h"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "使い方") {
		t.Errorf("help: exit code %d", code)
	}
}

func TestLocalMermaidJS(t *testing.T) {
	f := newFixture(t)
	fake := filepath.Join(t.TempDir(), "fake-mermaid.js")
	if err := os.WriteFile(fake, []byte(`window.__fakeMermaid = "</script>";`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, html := f.run("docs/b.md", "HEAD~2", "--mermaid-js", fake)
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	assertNoMatch(t, html, `cdn\.jsdelivr\.net`)
	assertMatch(t, html, `window\.__fakeMermaid = "<\\/script>";`)
}

func TestParseArgs(t *testing.T) {
	args, err := parseArgs([]string{"-wofile.html", "a.md", "--repo=dir", "--no-open", "--", "-x"})
	if err != nil {
		t.Fatal(err)
	}
	if !args.flags["worktree"] || !args.flags["no-open"] || args.flags["help"] {
		t.Errorf("unexpected flags: %v", args.flags)
	}
	if args.values["out"] != "file.html" || args.values["repo"] != "dir" {
		t.Errorf("unexpected values: %v", args.values)
	}
	if strings.Join(args.positionals, ",") != "a.md,-x" {
		t.Errorf("unexpected positionals: %v", args.positionals)
	}
	if _, err := parseArgs([]string{"-o", "-x"}); err == nil {
		t.Error("an option-like value must be rejected")
	}
}

func TestBasenameWithoutMd(t *testing.T) {
	for in, want := range map[string]string{"docs/a.md": "a", ".md": "", "x/.md": ".md", "a.MD": "a.MD", "a.md.md": "a.md"} {
		if got := basenameWithoutMd(in); got != want {
			t.Errorf("basenameWithoutMd(%q) = %q, want %q", in, got, want)
		}
	}
}
