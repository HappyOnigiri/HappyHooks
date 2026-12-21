// Package askcontextguard は、同じ応答に画面へ出る本文が無い AskUserQuestion を PreToolUse で止め、
// 説明をターンの最後の本文として書かせてから質問させる hook（ask-context-guard）である。
//
// 背景:
//
// ツールを実行した後に書いた本文は、続けてツールを呼ぶと text ではなく要約した thinking として返ることがあり、
// 画面には 1 行の要約しか出ない（anthropics/claude-code#108098・#96288）。原因は API 側にあり、指示では直らない。
// ターンの最後の本文はこの置き換えを受けないので、説明を必ずターンの最後の本文にすることで回避する。
//
// 流れ:
//
//  1. PreToolUse: この呼び出しを含む応答に text が無ければ deny し、状態を pending で書く。
//  2. モデルは説明だけを書いてターンを終える。Stop で pending を見て resumed に書き換え、継続（block）させる。
//  3. 再開後の AskUserQuestion は resumed を見て、状態を消して通す。
//
// 判定材料は transcript の非公開の形式（ブロックごとのエントリ、REPL から呼んだ呼び出しの記録のされ方）で、読めない・見つからないときは通す（fail-open）。
// ループの防止に stop_hook_active は使わない。一度再開させるとターンの終わりまで真のままになり、
// 同じフラグで判定する他の Stop hook とも互いに邪魔をするためである。状態の phase だけで 1 回に限る。
package askcontextguard

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/HappyOnigiri/hhx/internal/hookrt"
)

// Name は hook の名前である。
const Name = "ask-context-guard"

const (
	toolName = "AskUserQuestion"
	// staleAfter を過ぎた pending は、Stop の payload に prompt_id が無いとき別のターンの残りとみなす。
	// ユーザーが割り込んで中断すると Stop が発火せず、pending が残り得るためである。
	// v2.1.353 の Stop の payload には prompt_id があり（実測）、これは将来の形式の変化への備えである。
	staleAfter = 30 * time.Minute
)

var (
	// waitLimit と pollInterval は、transcript にこの呼び出しを含む応答が現れるのを待つ上限と間隔である。
	// transcript は非同期に書かれ、hook の起動時点ではまだ無い（実測で約 0.1 秒後に現れた）。テストで短くする。
	waitLimit    = 3 * time.Second
	pollInterval = 100 * time.Millisecond
	// now は状態の時刻である。テストで固定する。
	now = time.Now
)

// Definition は ask-context-guard の定義を返す。Codex には AskUserQuestion が無いので Claude Code にだけ登録する。
func Definition() hookrt.Definition {
	return hookrt.Definition{
		Name:           Name,
		DefaultEnabled: true,
		Registrations: []hookrt.Registration{
			{Agent: hookrt.Claude, Event: "PreToolUse", Matcher: toolName},
			{Agent: hookrt.Claude, Event: "Stop"},
		},
		Gate: gate,
		Run:  run,
	}
}

// gate は PreToolUse なら AskUserQuestion の語、Stop なら "Stop" の語を見る。
// Stop は状態ファイルが無ければすぐ抜けるので、ゲートは軽くてよい。
func gate(input []byte) bool {
	return bytes.Contains(input, []byte(toolName)) || bytes.Contains(input, []byte(`"Stop"`))
}

// payload は判定に使う項目である。使う項目の型が違う payload は無出力で通す（fail-open）。
type payload struct {
	event, session, transcript, toolUseID, promptID string
	// subagent は agent_id があることを示す。subagent の呼び出しでは Stop が発火しない（SubagentStop になる）。
	subagent bool
	tool     string
}

func run(c *hookrt.Context) error {
	input, ok := readPayload(c.Input)
	if !ok {
		return nil
	}
	switch input.event {
	case "PreToolUse":
		return preToolUse(c, input)
	case "Stop":
		return stop(c, input)
	default:
		return nil
	}
}

// readPayload は payload を読む。オブジェクトでない・使う項目の型が違うときは ok が偽になる。
func readPayload(raw []byte) (payload, bool) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return payload{}, false
	}
	var input payload
	for key, target := range map[string]*string{
		"hook_event_name": &input.event,
		"session_id":      &input.session,
		"transcript_path": &input.transcript,
		"tool_use_id":     &input.toolUseID,
		"prompt_id":       &input.promptID,
		"tool_name":       &input.tool,
	} {
		value, present := fields[key]
		if !present || value == nil {
			continue
		}
		text, isString := value.(string)
		if !isString {
			return payload{}, false
		}
		*target = text
	}
	switch agent := fields["agent_id"].(type) {
	case nil:
	case string:
		input.subagent = agent != ""
	default:
		input.subagent = true
	}
	return input, true
}

// preToolUse は本文の無い AskUserQuestion を止める。
func preToolUse(c *hookrt.Context, input payload) error {
	if input.tool != toolName || input.subagent {
		return nil
	}
	store, ok := newStore(input.session)
	if !ok {
		return nil
	}
	if current, found := store.load(); found && current.Phase == phaseResumed {
		store.remove()
		// 別のターンに残った resumed（再開の後、質問の前に中断した）は、消すだけで通さずに判定へ進む。
		// Stop の pending と同じく prompt_id で比べる。
		if current.PromptID == "" || input.promptID == "" || current.PromptID == input.promptID {
			// Stop で再開させた後の質問。本文が無いのは指示どおりなので止めない。
			return nil
		}
	}
	if input.transcript == "" || input.toolUseID == "" {
		return nil
	}
	hasText, found := findResponse(input.transcript, input.toolUseID)
	if !found {
		return nil
	}
	if hasText {
		// deny の後に本文つきで呼び直したときに、残った pending で後の Stop が誤って再開させないよう消す。
		store.remove()
		return nil
	}
	// 書き込みに失敗しても deny は出す（再開されないだけで、説明を書かせる方が優先）。
	_ = store.save(state{Phase: phasePending, ToolUseID: input.toolUseID, PromptID: input.promptID})
	c.Deny(messages.T(c.Language(), idDeny))
	return nil
}

// stop は pending のときに 1 回だけ再開させる。
func stop(c *hookrt.Context, input payload) error {
	store, ok := newStore(input.session)
	if !ok {
		return nil
	}
	current, found := store.load()
	if !found {
		return nil
	}
	if current.Phase != phasePending {
		// resumed のまま Stop に来た: 再開させたのに質問せずに終えた。ループさせないよう消して終える。
		// 壊れた状態も同じく消す。
		store.remove()
		return nil
	}
	if current.PromptID != "" && input.promptID != "" && current.PromptID != input.promptID {
		store.remove()
		return nil
	}
	if input.promptID == "" && stale(current) {
		store.remove()
		return nil
	}
	current.Phase = phaseResumed
	// resumed を書けなければ再開させない。pending が残ったまま再開させると、次の Stop でも再開させてループする。
	if !store.save(current) {
		store.remove()
		return nil
	}
	c.BlockStop(messages.T(c.Language(), idResume))
	return nil
}

// stale は状態が staleAfter より古いかを返す。時刻が読めなければ古いとみなす。
func stale(current state) bool {
	written, err := time.Parse(time.RFC3339, current.Time)
	return err != nil || now().Sub(written) > staleAfter
}
