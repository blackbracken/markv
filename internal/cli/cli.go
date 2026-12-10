// Package cli は markv の引数の解析と全体の流れを扱う。
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/blackbracken/markv/internal/git"
	"github.com/blackbracken/markv/internal/jsstr"
	"github.com/blackbracken/markv/internal/page"
)

const usage = `使い方: markv [オプション] <file> [from] [to]

  Markdown ファイルを、レンダリング済みプレビューと Mermaid ダイアグラムつきで
  HTML に出力し、ブラウザで開きます。指定するコミットの数で表示が変わります。

    コミットなし     作業ツリーにある現在のファイルを表示
    <from>           <from> と HEAD の差分を表示
    <from> <to>      <from> と <to> の差分を表示

引数:
  <file>   Markdown ファイル（カレントディレクトリからの相対パス）
  [from]   比較元のコミット（ハッシュ、ブランチ、タグ、HEAD~3 など）
  [to]     比較先のコミット（省略時は HEAD）

オプション:
  -w, --worktree     作業ツリー（未コミットの変更を含む）との差分を表示する。
                     比較元は <from>（省略時は HEAD）
  -o, --out <file>   出力する HTML のパス（省略時は一時ディレクトリ）
  -C, --repo <dir>   リポジトリのディレクトリ（既定: カレントディレクトリ）
      --mermaid-js <file>
                     ローカルの mermaid.min.js を HTML に埋め込む（オフライン用。
                     省略時は jsDelivr から改ざん検知つきで読み込む）
      --no-open      ブラウザで開かない
  -h, --help         このヘルプを表示

例:
  markv docs/design.md                    # 現在のファイルを表示
  markv docs/design.md main~5             # main~5 と HEAD の差分
  markv docs/design.md v1.0.0 v1.1.0      # v1.0.0 と v1.1.0 の差分
  markv -w docs/design.md                 # HEAD と作業ツリーの差分（未コミットの変更）
  markv -w docs/design.md main~5          # main~5 と作業ツリーの差分`

// target は何を表示するか（view: 作業ツリーのファイルをそのまま表示、diff: 2 つの版の差分）。
type target struct {
	diff    bool
	fromRef string
	// 空なら作業ツリーと比較する
	toRef string
}

type options struct {
	file      string
	target    target
	out       string
	repo      string
	mermaidJS string
	open      bool
}

type optionSpec struct {
	name     string
	short    byte
	takesArg bool
}

var optionSpecs = []optionSpec{
	{"worktree", 'w', false},
	{"out", 'o', true},
	{"repo", 'C', true},
	{"mermaid-js", 0, true},
	{"no-open", 0, false},
	{"help", 'h', false},
}

func findLong(name string) *optionSpec {
	for i := range optionSpecs {
		if optionSpecs[i].name == name {
			return &optionSpecs[i]
		}
	}
	return nil
}

func findShort(ch byte) *optionSpec {
	for i := range optionSpecs {
		if optionSpecs[i].short != 0 && optionSpecs[i].short == ch {
			return &optionSpecs[i]
		}
	}
	return nil
}

func optionLabel(spec *optionSpec) string {
	if spec.short != 0 {
		return "-" + string(spec.short) + ", --" + spec.name
	}
	return "--" + spec.name
}

// parsedArgs は解析した引数。
type parsedArgs struct {
	// 指定された、値を取らないオプション
	flags map[string]bool
	// 値を取るオプションの値
	values      map[string]string
	positionals []string
}

// parseArgs は引数を解析する。オプションと位置引数は混ぜて書ける。-- 以降はすべて位置引数として扱う。
func parseArgs(argv []string) (*parsedArgs, error) {
	args := &parsedArgs{flags: map[string]bool{}, values: map[string]string{}}
	// nextValue は、値を取るオプションの値として次の引数を使う。
	nextValue := func(spec *optionSpec, i *int) error {
		if *i+1 >= len(argv) {
			return fmt.Errorf("オプション %s の値が指定されていません", optionLabel(spec))
		}
		*i++
		value := argv[*i]
		if len(value) > 1 && value[0] == '-' {
			return fmt.Errorf("オプション %s の値が指定されていません（- で始まる値は --%s=値 の形で指定してください）", optionLabel(spec), spec.name)
		}
		args.values[spec.name] = value
		return nil
	}
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "--":
			args.positionals = append(args.positionals, argv[i+1:]...)
			return args, nil
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg[2:], "=")
			spec := findLong(name)
			switch {
			case spec == nil:
				return nil, fmt.Errorf("不明なオプションです: --%s", name)
			case !spec.takesArg && hasValue:
				return nil, fmt.Errorf("オプション --%s は値を取りません", name)
			case !spec.takesArg:
				args.flags[spec.name] = true
			case hasValue:
				args.values[spec.name] = value
			default:
				if err := nextValue(spec, &i); err != nil {
					return nil, err
				}
			}
		case len(arg) > 1 && arg[0] == '-':
			// -abc は -a -b -c、値を取るオプションが途中にあれば残りをその値とする（-ofile）
			for k := 1; k < len(arg); k++ {
				spec := findShort(arg[k])
				if spec == nil {
					return nil, fmt.Errorf("不明なオプションです: -%c", arg[k])
				}
				if !spec.takesArg {
					args.flags[spec.name] = true
					continue
				}
				if k+1 < len(arg) {
					args.values[spec.name] = arg[k+1:]
				} else if err := nextValue(spec, &i); err != nil {
					return nil, err
				}
				break
			}
		default:
			args.positionals = append(args.positionals, arg)
		}
	}
	return args, nil
}

func parseOptions(argv []string) (*options, error) {
	args, err := parseArgs(argv)
	if err != nil {
		return nil, err
	}
	if args.flags["help"] {
		return nil, nil
	}
	positionals, values := args.positionals, args.values
	worktree := args.flags["worktree"]
	maxArgs := 3
	if worktree {
		maxArgs = 2
	}
	if len(positionals) < 1 || len(positionals) > maxArgs {
		if worktree {
			return nil, errors.New("--worktree では <file> [from] を指定してください")
		}
		return nil, errors.New("<file> [from] [to] を指定してください")
	}
	at := func(i int) (string, bool) {
		if i < len(positionals) {
			return positionals[i], true
		}
		return "", false
	}
	first, hasFirst := at(1)
	second, hasSecond := at(2)
	var t target
	switch {
	case worktree:
		t = target{diff: true, fromRef: "HEAD"}
		if hasFirst {
			t.fromRef = first
		}
	case hasFirst:
		t = target{diff: true, fromRef: first, toRef: "HEAD"}
		if hasSecond {
			t.toRef = second
		}
	}
	repo, ok := values["repo"]
	if !ok {
		repo = "."
	}
	repo, err = filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	mermaidJS := ""
	if v, ok := values["mermaid-js"]; ok {
		if mermaidJS, err = filepath.Abs(v); err != nil {
			return nil, err
		}
	}
	return &options{
		file:      positionals[0],
		target:    t,
		out:       values["out"],
		repo:      repo,
		mermaidJS: mermaidJS,
		open:      !args.flags["no-open"],
	}, nil
}

var slugRe = regexp.MustCompile(`[^\w.-]+`)

func slug(value string) string {
	s := slugRe.ReplaceAllLiteralString(value, "_")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// basenameWithoutMd は Node.js の path.posix.basename(p, '.md') と同じく、ファイル名から末尾の .md を除く。
func basenameWithoutMd(p string) string {
	if p == ".md" {
		return ""
	}
	base := path.Base(p)
	if base != ".md" && strings.HasSuffix(base, ".md") {
		return strings.TrimSuffix(base, ".md")
	}
	return base
}

func openInBrowser(file string, stderr io.Writer) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", file)
	case "windows":
		cmd = exec.Command("explorer.exe", file)
	default:
		cmd = exec.Command("xdg-open", file)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "ブラウザを開けませんでした。手動で開いてください: %s\n", file)
		return
	}
	_ = cmd.Process.Release()
}

func readMermaidJS(file string) (*string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.New("--mermaid-js のファイルを読めません: " + file)
	}
	text := jsstr.DecodeUTF8(data)
	return &text, nil
}

type rendered struct {
	html string
	// 出力ファイル名の、ファイル名に続く部分
	name string
}

// renderView は作業ツリーのファイルを差分なしで表示する。
func renderView(root, relPath string, mermaidJS *string) (rendered, error) {
	text, ok := git.ReadWorktreeFile(root, relPath)
	if !ok {
		return rendered{}, errors.New("ファイルが存在しません: " + relPath)
	}
	html, err := page.BuildView(page.ViewInput{
		File:      relPath,
		Side:      page.Side{Path: relPath, Exists: true},
		Text:      text,
		MermaidJS: mermaidJS,
	})
	return rendered{html: html, name: "worktree"}, err
}

// readVersion は版のファイル内容を返す（commit が nil なら作業ツリー）。ファイルがなければ nil。
func readVersion(root string, commit *git.CommitInfo, relPath string) (*string, error) {
	var text string
	var ok bool
	if commit == nil {
		text, ok = git.ReadWorktreeFile(root, relPath)
	} else {
		var err error
		if text, ok, err = git.ReadFileAt(root, commit.Sha, relPath); err != nil {
			return nil, err
		}
	}
	if !ok {
		return nil, nil
	}
	return &text, nil
}

// renderDiff は 2 つの版の差分を表示する（toRef が空なら作業ツリーと比較）。
func renderDiff(root, relPath, fromRef, toRef string, mermaidJS *string) (rendered, error) {
	from, err := git.ResolveCommit(root, fromRef)
	if err != nil {
		return rendered{}, err
	}
	// to が nil なら作業ツリー
	var to *git.CommitInfo
	toSha, toLogRef, name := "", "HEAD", from.Short+"-worktree"
	if toRef != "" {
		c, err := git.ResolveCommit(root, toRef)
		if err != nil {
			return rendered{}, err
		}
		to = &c
		toSha, toLogRef, name = c.Sha, c.Sha, from.Short+"-"+c.Short
	}

	newText, err := readVersion(root, to, relPath)
	if err != nil {
		return rendered{}, err
	}
	oldPath := relPath
	oldText, err := readVersion(root, &from, relPath)
	if err != nil {
		return rendered{}, err
	}
	if oldText == nil {
		renamed, err := git.FindRenamedFrom(root, from.Sha, toSha, relPath)
		if err != nil {
			return rendered{}, err
		}
		if renamed != "" {
			oldPath = renamed
			if oldText, err = readVersion(root, &from, renamed); err != nil {
				return rendered{}, err
			}
		}
	}
	if oldText == nil && newText == nil {
		return rendered{}, errors.New("どちらの版にもファイルが存在しません: " + relPath)
	}

	commits, err := git.CommitsBetween(root, from.Sha, toLogRef, []string{relPath, oldPath})
	if err != nil {
		return rendered{}, err
	}
	html, err := page.BuildDiff(page.DiffInput{
		File:      relPath,
		From:      page.Side{Commit: &from, Path: oldPath, Exists: oldText != nil},
		To:        page.Side{Commit: to, Path: relPath, Exists: newText != nil},
		Commits:   commits,
		OldText:   oldText,
		NewText:   newText,
		MermaidJS: mermaidJS,
	})
	return rendered{html: html, name: name}, err
}

func run(opts *options) (string, error) {
	root, err := git.RepoRoot(opts.repo)
	if err != nil {
		return "", err
	}
	relPath, err := git.ToRepoPath(opts.repo, root, opts.file)
	if err != nil {
		return "", err
	}
	var mermaidJS *string
	if opts.mermaidJS != "" {
		if mermaidJS, err = readMermaidJS(opts.mermaidJS); err != nil {
			return "", err
		}
	}
	var r rendered
	if opts.target.diff {
		r, err = renderDiff(root, relPath, opts.target.fromRef, opts.target.toRef, mermaidJS)
	} else {
		r, err = renderView(root, relPath, mermaidJS)
	}
	if err != nil {
		return "", err
	}

	outPath := ""
	if opts.out != "" {
		if outPath, err = filepath.Abs(opts.out); err != nil {
			return "", err
		}
	} else {
		outPath = filepath.Join(os.TempDir(), "markv", slug(basenameWithoutMd(relPath))+"-"+r.name+".html")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o777); err != nil {
		return "", err
	}
	if err := os.WriteFile(outPath, []byte(r.html), 0o666); err != nil {
		return "", err
	}
	return outPath, nil
}

// Main は markv を実行し、終了コードを返す（0: 成功、1: 実行時のエラー、2: 引数の誤り）。
func Main(argv []string, stdout, stderr io.Writer) int {
	opts, err := parseOptions(argv)
	if err != nil {
		fmt.Fprintf(stderr, "エラー: %s\n\n%s\n", err, usage)
		return 2
	}
	if opts == nil {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	outPath, err := run(opts)
	if err != nil {
		fmt.Fprintf(stderr, "エラー: %s\n", err)
		return 1
	}
	fmt.Fprintln(stdout, outPath)
	if opts.open {
		openInBrowser(outPath, stderr)
	}
	return 0
}
