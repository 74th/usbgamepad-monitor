# メンテナンス手順

## バージョンとリリース

- バージョンと Git タグは `1.0.0` のような `MAJOR.MINOR.PATCH` 形式にする。タグに `v` は付けない。
- リリース前に [main.go](main.go) の `version` をタグと同じ値に更新する。通常のローカルビルドはこの値を使い、リリースビルドはタグの値を埋め込む。`--version` はバージョン番号だけを出力する。
- ローカルで以下を実行し、`--version` が予定のタグと一致すること、配布用アーカイブが4本生成されることを確認する。

  ```sh
  go test ./...
  go vet ./...
  go run . --version
  bash scripts/package-release.sh 1.0.1
  ```

- リリース対象の変更をコミットし、対象コミットを GitHub の `main` に反映する。そのコミットに注釈付きタグを付けてプッシュする。以下は `1.0.1` の例。

  ```sh
  git tag -a 1.0.1 -m 'Release 1.0.1'
  git push origin refs/tags/1.0.1
  ```

- タグをプッシュすると [Release ワークフロー](.github/workflows/release.yml) が [配布用スクリプト](scripts/package-release.sh) を実行し、GitHub Release を公開する。完了後に [Releases](https://github.com/74th/usbgamepad-monitor/releases) でタグと添付ファイルを確認する。
- 配布物は Linux (`linux`) と macOS (`darwin`) の各 `amd64`・`arm64` 用の `usbgamepad-monitor-<version>-<os>-<arch>.tar.gz`。各アーカイブには実行ファイル、MIT の `LICENSE`、依存ライブラリのライセンス表記を含める。ローカルの出力先は `bin/releases/`。
- [README](README.md) の配布先リンクは Releases 一覧を指す。公開済みのタグは付け替えず、修正版は新しいバージョンで公開する。
