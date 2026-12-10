# markv

Markdown ファイルをレンダリングしたプレビューで表示し、コミット間の差分を Mermaid の図の差分つきで比較する CLI です。結果は HTML ファイルとしてブラウザで開きます。

## インストール

```sh
go install github.com/blackbracken/markv@latest
```

実行には git が必要です。

## 使い方

git リポジトリの中で実行します。

```sh
markv docs/design.md                  # 現在のファイルを表示
markv docs/design.md main~5           # main~5 と HEAD の差分
markv docs/design.md v1.0.0 v1.1.0    # 2 つのコミットの差分
markv -w docs/design.md               # HEAD と作業ツリー（未コミットの変更）の差分
markv -w docs/design.md main~5        # main~5 と作業ツリーの差分
```

| オプション | 説明 |
| --- | --- |
| `-w, --worktree` | 作業ツリーとの差分を表示する |
| `-o, --out <file>` | 出力先（省略時は OS の一時ディレクトリの `markv/` 配下） |
| `-C, --repo <dir>` | リポジトリのディレクトリ |
| `--mermaid-js <file>` | 手元の `mermaid.min.js` を埋め込む（オフライン用。省略時は jsDelivr から読み込む） |
| `--no-open` | ブラウザで開かない |

## 画面の操作

- `j` / `k` で次・前の変更へ移動し、数字キーでタブを切り替えます
- テキストを選択して「＋ 指摘」（`c` キー）で指摘をつけ、「指摘」の一覧の **Export as prompt** で AI エージェント向けのプロンプトにまとめて書き出せます。指摘はブラウザにだけ保存されます
