# push-ci-context

[English](push-ci-context.md) | 日本語 · [hook 一覧](../../README.ja.md#hook-一覧)

**既定:** Claude Code と Codex で有効。

既定ブランチ以外への `git push` または `gh pr create` の成功後、対象 PR のタイトル・本文を PR 全体の差分と照合し、食い違いがあれば更新するよう案内します。
更新は利用できるツールで行い、特定のスキルは必要ありません。
本文の照合・必要な更新、他の残作業、CI 待機、最終報告の順で進めます。
更新不要なら理由を報告し、対象 PR が無ければ照合を省きます。
上位の指示で承認が必要な場合を除き、更新を利用者への推奨事項や残作業として差し戻さないよう指示します。
その後 `hhx wait-ci --progress` で PR の check の終了を待ち、結果を 1 回だけ報告します。
短い間隔で繰り返し確認することや、CI を見ずにターンを終えることを避けます。
既定ブランチへの直接 push では案内しません。
既定ブランチはローカルの `origin/HEAD` が指すブランチです。
`main` は常に、`master` は `origin/HEAD` が無いときに既定ブランチとして扱います。
`main` 上で引数なしの `hhx wait-ci` を実行した場合も、PR の CI が無いことを伝えて即時終了します。
detached HEAD から `main` に直接 push し、`HEAD` とローカルの `origin/main` が一致する場合も同様です。
detached HEAD のときと、今のブランチに PR が無いとき（`git push origin HEAD:<別のブランチ>` の後など）は、`hhx wait-ci` が HEAD の commit から PR を探します。
今のブランチを同じ名前で push 済みで `origin/<branch>` が `HEAD` と一致するときは、PR がまだ作られていないので探さずにスキップします。

`gh workflow run` の成功後は `gh run watch` で対象の workflow を待つよう案内します。失敗した push や dry-run の push では発火しません。コンテキストを足すだけで、権限の判断は返しません。
