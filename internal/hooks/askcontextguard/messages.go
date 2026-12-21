package askcontextguard

import "github.com/HappyOnigiri/hhx/internal/i18n"

// 理由文は、説明を最後の本文にしてターンを終える → 再開後に本文なしで質問する、の 2 段の手順だけを示す。
// 説明を質問文や選択肢へ詰め込むと手順を省けてしまうので、それを禁じる。Claude Code にだけ登録するので AskUserQuestion と書いてよい。
const (
	idDeny   = "ask-context-guard.deny"
	idResume = "ask-context-guard.resume"
)

var messages = i18n.Register(i18n.Catalog{
	// PreToolUse の deny。画面に出る本文が無いことを、説明を書いていない場合にも当てはまる形で伝える。
	// 続けて、説明だけを書いてターンを終えさせ、再開後に質問させる。
	idDeny: {
		EN: "This response has no text visible on the user's screen " +
			"(if you did write an explanation, a bug replaced the text before the tool call with a summary).\n" +
			"Proceed in this order:\n" +
			"1. Write the explanation, conclusions, and evidence the user needs to answer the question as text, " +
			"and end this response without calling any tool.\n" +
			"2. Ending the response resumes you automatically. Then call AskUserQuestion without writing any text.\n\n" +
			"Do not skip these steps by packing the explanation into the question or the option descriptions.",
		JA: "この応答には、ユーザーの画面に表示される本文がありません（説明を書いていた場合は、ツール呼び出しの前の本文が不具合で要約に置き換わっています）。\n" +
			"次の順で進めてください。\n" +
			"1. 質問に答えるのに必要な説明・結論・根拠を本文に書き、ツールを呼ばずにこの応答を終える。\n" +
			"2. 応答を終えると自動で再開されます。そのとき本文を書かずに AskUserQuestion を呼ぶ。\n\n" +
			"説明を質問文や選択肢の説明に詰め込んで、この手順を省かないこと。",
	},
	// Stop の block。説明は表示されたので、本文を書かずに今 AskUserQuestion で質問させる（本文で質問済みでも聞かせる）。
	idResume: {
		EN: "Your explanation is now visible to the user. " +
			"Without writing any text, call AskUserQuestion now to ask your question.\n" +
			"Even if you already asked the question in your text, ask it again with AskUserQuestion.",
		JA: "直前の説明はユーザーに表示されました。本文を書かずに、今 AskUserQuestion を呼んで質問してください。\n" +
			"本文の中ですでに質問していても、同じ質問を AskUserQuestion で聞くこと。",
	},
})
