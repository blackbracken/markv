# markv

Markdown のプレビューと git 差分をブラウザで表示する CLI です。

## インストール

```sh
go install github.com/blackbracken/markv@latest
```

## 使い方

git リポジトリ内で実行します。

```sh
markv docs/design.md                # 現在のファイルを表示
markv docs/design.md main~5         # main~5 と HEAD の差分
markv docs/design.md v1.0.0 v1.1.0  # コミット間の差分
markv -w docs/design.md             # HEAD と作業ツリーの差分
markv -w docs/design.md main~5      # main~5 と作業ツリーの差分
```

その他のオプションは `markv -h` で確認できます。
