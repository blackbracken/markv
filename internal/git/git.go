// Package git は、git コマンドを使ってファイルの内容やコミットの情報を取得する。
package git

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/blackbracken/markv/internal/jsstr"
)

// CommitInfo はコミットの情報。
type CommitInfo struct {
	Sha     string
	Short   string
	Subject string
	Author  string
	Date    string
}

// run は git をシェルを介さずに実行する（引数はそのまま渡るのでコマンド注入の余地がない）。
func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return "", errors.New(message)
	}
	return jsstr.DecodeUTF8(stdout.Bytes()), nil
}

// RepoRoot はリポジトリのルートディレクトリを返す。
func RepoRoot(dir string) (string, error) {
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("git リポジトリではありません: " + dir)
	}
	return jsstr.Trim(out), nil
}

// ToRepoPath は、指定されたファイルパスを、リポジトリルートからの POSIX 形式の相対パスに変換する。
func ToRepoPath(dir, root, file string) (string, error) {
	var rel string
	if filepath.IsAbs(file) {
		parent := filepath.Dir(file)
		if real, err := filepath.EvalSymlinks(parent); err == nil {
			parent = real
		}
		r, err := filepath.Rel(root, filepath.Join(parent, filepath.Base(file)))
		if err != nil {
			return "", errors.New("リポジトリ外のファイルは指定できません: " + file)
		}
		rel = r
	} else {
		prefix, err := run(dir, "rev-parse", "--show-prefix")
		if err != nil {
			return "", err
		}
		rel = path.Join(jsstr.Trim(prefix), filepath.ToSlash(file))
	}
	rel = path.Clean(filepath.ToSlash(rel))
	if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
		return "", errors.New("リポジトリ外のファイルは指定できません: " + file)
	}
	return rel, nil
}

var logFormat = strings.Join([]string{"%H", "%h", "%s", "%an", "%ad"}, "%x1f")

func parseCommitLine(line string) CommitInfo {
	fields := strings.Split(line, "\x1f")
	get := func(i int) string {
		if i < len(fields) {
			return fields[i]
		}
		return ""
	}
	return CommitInfo{Sha: get(0), Short: get(1), Subject: get(2), Author: get(3), Date: get(4)}
}

// ResolveCommit はコミットの指定（ハッシュ、ブランチ、タグ、HEAD~3 など）をコミットの情報にする。
func ResolveCommit(root, ref string) (CommitInfo, error) {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return CommitInfo{}, errors.New("不正なコミット指定です: " + ref)
	}
	out, err := run(root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return CommitInfo{}, errors.New("コミットを解決できません: " + ref)
	}
	sha := jsstr.Trim(out)
	out, err = run(root, "log", "-1", "--format="+logFormat, "--date=format:%Y-%m-%d %H:%M", sha)
	if err != nil {
		return CommitInfo{}, err
	}
	return parseCommitLine(jsstr.Trim(out)), nil
}

// ReadFileAt はコミット時点のファイル内容を返す。存在しなければ ok は false。
func ReadFileAt(root, sha, relPath string) (string, bool, error) {
	spec := sha + ":" + relPath
	typ, err := run(root, "cat-file", "-t", spec)
	if err != nil || jsstr.Trim(typ) != "blob" {
		return "", false, nil
	}
	out, err := run(root, "cat-file", "blob", spec)
	if err != nil {
		return "", false, err
	}
	return out, true, nil
}

// ReadWorktreeFile は作業ツリーのファイル内容を返す。読めなければ ok は false。
func ReadWorktreeFile(root, relPath string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
	if err != nil {
		return "", false
	}
	return jsstr.DecodeUTF8(data), true
}

// FindRenamedFrom は、from→to の間でリネームされていれば旧パスを返す（toSha が空なら作業ツリーと比較）。
func FindRenamedFrom(root, fromSha, toSha, newPath string) (string, error) {
	args := []string{"diff", "-z", "--name-status", "-M", fromSha}
	if toSha != "" {
		args = append(args, toSha)
	}
	out, err := run(root, args...)
	if err != nil {
		return "", err
	}
	tokens := strings.Split(out, "\x00")
	at := func(i int) string {
		if i < len(tokens) {
			return tokens[i]
		}
		return ""
	}
	for i := 0; i < len(tokens); {
		status := at(i)
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			from, to := at(i+1), at(i+2)
			if strings.HasPrefix(status, "R") && to == newPath && from != "" {
				return from, nil
			}
			i += 3
		} else {
			i += 2
		}
	}
	return "", nil
}

// CommitsBetween は from..to の範囲でファイルに触れたコミットの一覧（新しい順）を返す。
func CommitsBetween(root, fromSha, toRef string, paths []string) ([]CommitInfo, error) {
	args := []string{"log", "--max-count=200", "--format=" + logFormat, "--date=format:%Y-%m-%d %H:%M", fromSha + ".." + toRef, "--"}
	seen := map[string]bool{}
	for _, p := range paths {
		if !seen[p] {
			seen[p] = true
			args = append(args, p)
		}
	}
	out, err := run(root, args...)
	if err != nil {
		return nil, err
	}
	var commits []CommitInfo
	for _, line := range strings.Split(out, "\n") {
		if jsstr.Trim(line) != "" {
			commits = append(commits, parseCommitLine(line))
		}
	}
	return commits, nil
}
