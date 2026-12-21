# ask-context-guard

[English](ask-context-guard.md) | 日本語 · [hook 一覧](../../README.ja.md#hook-一覧)

**既定:** Claude Code のみ有効。

`AskUserQuestion` の直前に書いた説明が画面に出ず、質問ダイアログだけが表示される Claude Code の不具合を回避します。
ツールを実行した後に書いた本文は、同じ応答で続けてツールを呼ぶと、1 行の要約に置き換わることがあります
（[anthropics/claude-code#108098](https://github.com/anthropics/claude-code/issues/108098)・
[#96288](https://github.com/anthropics/claude-code/issues/96288)）。ターンの最後の本文はこの置き換えを受けません。

`AskUserQuestion` を呼んだ応答に画面に出る本文が無いときだけ止めます。
エージェントには、説明をターンの最後の本文として書いてターンを終えるよう伝えます。
`Stop` で 1 回だけ再開させ、本文を書かずに `AskUserQuestion` で質問するよう伝えます。
本文がある応答の質問と、subagent の質問は止めません。

セッションごとに小さな状態ファイルを `~/.cache/hhx/ask-context-guard/`（`$XDG_CACHE_HOME` があればその下）に置きます。
中断したターンに残った状態は、後のターンでは無視します。

制限:

- 判定は Claude Code のセッション transcript の非公開の形式（ブロックごとのエントリ）に依存します。
  形式が変わると何も止めなくなることがあります。
- `REPL` から呼んだ質問（呼び出しの ID が `repl_` で始まる）は、transcript の最後の応答で判定します。
  ただし、その応答の `REPL` の入力に `AskUserQuestion` があり、後ろにメインの会話の次の API リクエストが無い場合に限ります。
- 質問を呼んだ応答が transcript に見つからなければ、最大 3 秒待ってから、判定せずに質問を通します。
  前のスクリプトで定義した関数から質問する場合など、`REPL` の入力に `AskUserQuestion` が無い呼び方もこれに当たります。
- 止めた質問 1 回につき、往復が 1 回増えます。
- 不具合そのものは直しません。
- Codex には `AskUserQuestion` が無いため、登録しません。
