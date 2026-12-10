// markv は、Markdown ファイルをレンダリング済みプレビューで表示し、2 つのコミット間の差分を
// Mermaid ダイアグラムの差分つきで比較する CLI。結果は単体の HTML ファイルとして出力し、ブラウザで開く。
package main

import (
	"os"

	"github.com/blackbracken/markv/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
