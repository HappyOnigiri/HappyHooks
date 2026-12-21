package askcontextguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HappyOnigiri/hhx/internal/hooktest"
)

func TestMain(m *testing.M) {
	os.Exit(hooktest.Main(m))
}

const (
	session = "11111111-2222-3333-4444-555555555555"
	askID   = "toolu_ask"
	// replAskID は REPL から呼んだ AskUserQuestion の ID である。
	replAskID = "repl_ask"
)

// isolateCache は状態の置き場をテストごとの一時ディレクトリにし、状態ファイルのパスを返す。
func isolateCache(t *testing.T) string {
	t.Helper()
	cache := hooktest.TempDir(t)
	t.Setenv("XDG_CACHE_HOME", cache)
	return filepath.Join(cache, "hhx", Name, session+".json")
}

// shortWait は transcript を待つ上限を短くする。見つからないケースで 3 秒待たないためである。
func shortWait(t *testing.T) {
	t.Helper()
	saved := waitLimit
	waitLimit = 200 * time.Millisecond
	t.Cleanup(func() { waitLimit = saved })
}

func text(value string) map[string]any { return map[string]any{"type": "text", "text": value} }

func thinking() map[string]any {
	return map[string]any{"type": "thinking", "thinking": "summary", "staysIfReplyIsCut": true}
}

func toolUse(id, name string) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}}
}

// askingREPL は AskUserQuestion を呼ぶスクリプトを入力に持つ REPL の tool_use を作る。
func askingREPL() map[string]any {
	block := toolUse("toolu_repl", "REPL")
	block["input"] = map[string]any{"code": "await tools.AskUserQuestion({questions: []})"}
	return block
}

// apiRequest は API リクエストの記録を作る。次の応答の生成が始まるときに、応答より先に書かれる。
func apiRequest(querySource string) map[string]any {
	return map[string]any{"type": "api-request", "querySource": querySource, "params": map[string]any{"model": "test"}}
}

func toolResult(id string) map[string]any {
	return map[string]any{
		"type": "user", "isSidechain": false,
		"message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": id, "content": "ok"},
		}},
	}
}

// assistant は 1 ブロックの assistant エントリを作る。Claude Code は 1 つの応答をブロックごとに別のエントリで記録する。
func assistant(messageID string, block map[string]any, extra map[string]any) map[string]any {
	value := map[string]any{
		"type": "assistant", "isSidechain": false,
		"message": map[string]any{"id": messageID, "role": "assistant", "content": []any{block}},
	}
	for key, item := range extra {
		value[key] = item
	}
	return value
}

var virtual = map[string]any{"isVirtual": true}

func jsonLine(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

func writeTranscript(t *testing.T, entries ...map[string]any) string {
	t.Helper()
	var content strings.Builder
	for _, item := range entries {
		content.WriteString(jsonLine(t, item))
	}
	path := filepath.Join(hooktest.TempDir(t), "transcript.jsonl")
	hooktest.WriteFile(t, path, content.String())
	return path
}

func appendLine(t *testing.T, path string, value any) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(jsonLine(t, value)); err != nil {
		t.Error(err)
	}
}

// prePayload は AskUserQuestion の PreToolUse の payload を作る（v2.1.353 の Bash で実測した項目の形）。
func prePayload(transcript string, extra map[string]any) string {
	value := map[string]any{
		"session_id": session, "transcript_path": transcript, "cwd": "/Users/alice/work",
		"hook_event_name": "PreToolUse", "permission_mode": "default", "prompt_id": "prompt-1",
		"tool_name": "AskUserQuestion", "tool_use_id": askID,
		"tool_input": map[string]any{"questions": []any{}},
	}
	for key, item := range extra {
		value[key] = item
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func stopPayload(extra map[string]any) string {
	value := map[string]any{
		"session_id": session, "transcript_path": "/dev/null", "cwd": "/Users/alice/work",
		"hook_event_name": "Stop", "stop_hook_active": false, "prompt_id": "prompt-1",
		"last_assistant_message": "explanation",
	}
	for key, item := range extra {
		value[key] = item
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func pre(t *testing.T, raw string) hooktest.Result {
	t.Helper()
	return hooktest.Stdin(t, Definition(), raw)
}

// stopResult は Stop の出力を読んだものである。無出力なら零値になる。
type stopResult struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func runStop(t *testing.T, raw string, options hooktest.Options) stopResult {
	t.Helper()
	output := hooktest.Output(t, Definition(), raw, options)
	if strings.TrimSpace(output) == "" {
		return stopResult{}
	}
	var result stopResult
	decoder := json.NewDecoder(strings.NewReader(output))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("output is not a Stop decision: %v: %q", err, output)
	}
	return result
}

func readState(t *testing.T, path string) (state, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return state{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	var value state
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("state %q: %v", data, err)
	}
	return value, true
}

func writeState(t *testing.T, path string, value state) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	hooktest.WriteFile(t, path, string(data))
}

func wantDeny(t *testing.T, got hooktest.Result) {
	t.Helper()
	if got.Decision != hooktest.Deny {
		t.Fatalf("decision=%q, want deny", got.Decision)
	}
	if want := messages.T(hooktest.Language, idDeny); got.Reason != want {
		t.Fatalf("reason=%q, want %q", got.Reason, want)
	}
}

func wantAllow(t *testing.T, got hooktest.Result) {
	t.Helper()
	if got.Decision != "" {
		t.Fatalf("decision=%q (reason %q), want no output", got.Decision, got.Reason)
	}
}

func TestDeniesQuestionsWithoutVisibleText(t *testing.T) {
	cases := map[string][]map[string]any{
		"summarized thinking": {
			assistant("msg_1", thinking(), nil),
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		},
		"tool use only": {
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		},
		"whitespace text": {
			assistant("msg_1", text(" \n\t\u3000"), nil),
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		},
		"text in an earlier response": {
			assistant("msg_0", text("Explained before running a command."), nil),
			assistant("msg_0", toolUse("toolu_bash", "Bash"), nil),
			toolResult("toolu_bash"),
			assistant("msg_1", thinking(), nil),
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		},
		"text only in a sidechain": {
			assistant("msg_1", text("Subagent text."), map[string]any{"isSidechain": true}),
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			statePath := isolateCache(t)
			wantDeny(t, pre(t, prePayload(writeTranscript(t, entries...), nil)))
			current, found := readState(t, statePath)
			if !found || current.Phase != phasePending || current.ToolUseID != askID || current.PromptID != "prompt-1" {
				t.Fatalf("state=%+v found=%v, want pending", current, found)
			}
			if _, err := time.Parse(time.RFC3339, current.Time); err != nil {
				t.Fatalf("time %q: %v", current.Time, err)
			}
		})
	}
}

func TestAllowsQuestionsWithVisibleText(t *testing.T) {
	statePath := isolateCache(t)
	// deny の後に本文つきで呼び直したとき、残った pending を消すことも見る。
	writeState(t, statePath, state{Phase: phasePending, ToolUseID: "toolu_old", Time: time.Now().UTC().Format(time.RFC3339)})
	transcript := writeTranscript(t,
		assistant("msg_1", thinking(), nil),
		assistant("msg_1", text("Here is why I am asking."), nil),
		assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
	)
	wantAllow(t, pre(t, prePayload(transcript, nil)))
	if _, found := readState(t, statePath); found {
		t.Fatal("the pending state must be removed")
	}
}

func TestAllowsTheQuestionAfterResuming(t *testing.T) {
	statePath := isolateCache(t)
	writeState(t, statePath, state{Phase: phaseResumed, Time: time.Now().UTC().Format(time.RFC3339)})
	transcript := writeTranscript(t, assistant("msg_2", toolUse(askID, "AskUserQuestion"), nil))
	wantAllow(t, pre(t, prePayload(transcript, nil)))
	if _, found := readState(t, statePath); found {
		t.Fatal("the resumed state must be removed")
	}
}

// 再開の後、質問の前に中断したターンに残った resumed は、別の prompt_id の質問を通さない。
func TestResumedFromAnotherPromptDoesNotAllow(t *testing.T) {
	statePath := isolateCache(t)
	writeState(t, statePath, state{Phase: phaseResumed, PromptID: "prompt-old", Time: time.Now().UTC().Format(time.RFC3339)})
	transcript := writeTranscript(t, assistant("msg_2", toolUse(askID, "AskUserQuestion"), nil))
	wantDeny(t, pre(t, prePayload(transcript, nil)))
	if current, found := readState(t, statePath); !found || current.Phase != phasePending || current.PromptID != "prompt-1" {
		t.Fatalf("state=%+v found=%v, want pending for the new prompt", current, found)
	}
	// 同じ prompt_id の resumed は、再開した後の質問として通す。
	writeState(t, statePath, state{Phase: phaseResumed, PromptID: "prompt-1", Time: time.Now().UTC().Format(time.RFC3339)})
	wantAllow(t, pre(t, prePayload(transcript, nil)))
	if _, found := readState(t, statePath); found {
		t.Fatal("the resumed state must be removed")
	}
}

func TestAllowsSubagents(t *testing.T) {
	statePath := isolateCache(t)
	transcript := writeTranscript(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	for _, agent := range []any{"agent-1", 1, true} {
		wantAllow(t, pre(t, prePayload(transcript, map[string]any{"agent_id": agent})))
	}
	// 空の agent_id はメインのセッションとして扱う。
	wantDeny(t, pre(t, prePayload(transcript, map[string]any{"agent_id": ""})))
	if _, found := readState(t, statePath); !found {
		t.Fatal("the main session must record pending")
	}
}

func TestAllowsWhenTheResponseCannotBeFound(t *testing.T) {
	shortWait(t)
	statePath := isolateCache(t)
	directory := hooktest.TempDir(t)
	unreadable := filepath.Join(directory, "dir.jsonl")
	if err := os.Mkdir(unreadable, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, transcript := range map[string]string{
		"missing":    filepath.Join(directory, "missing.jsonl"),
		"unreadable": unreadable,
		"empty path": "",
		"other tool use": writeTranscript(t,
			assistant("msg_1", toolUse("toolu_other", "Bash"), nil)),
		"broken lines": func() string {
			path := filepath.Join(directory, "broken.jsonl")
			hooktest.WriteFile(t, path, "{not json\n[]\nnull\n{\"type\":\"assistant\",\"message\":1}\n")
			return path
		}(),
	} {
		started := time.Now()
		if got := pre(t, prePayload(transcript, nil)); got.Decision != "" {
			t.Errorf("%s: decision=%q", name, got.Decision)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Errorf("%s: waited %v", name, elapsed)
		}
	}
	// tool_use_id が無ければ待たずに通す。
	transcript := writeTranscript(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	wantAllow(t, pre(t, prePayload(transcript, map[string]any{"tool_use_id": nil})))
	if _, found := readState(t, statePath); found {
		t.Fatal("no state must be written when the question is allowed")
	}
}

func TestWaitsForTheResponseToBeWritten(t *testing.T) {
	for name, block := range map[string]map[string]any{"deny": thinking(), "allow": text("Context.")} {
		t.Run(name, func(t *testing.T) {
			isolateCache(t)
			transcript := writeTranscript(t, assistant("msg_1", block, nil))
			done := make(chan struct{})
			go func() {
				defer close(done)
				time.Sleep(300 * time.Millisecond)
				appendLine(t, transcript, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
			}()
			got := pre(t, prePayload(transcript, nil))
			<-done
			if name == "deny" {
				wantDeny(t, got)
				return
			}
			wantAllow(t, got)
		})
	}
}

// コードモードでは、AskUserQuestion の tool_use（id が repl_ で始まる）は hook の後に仮想のエントリとして書かれる。
// 質問を呼んだ REPL の応答の本文の有無で判定し、その応答が見つからなければ通す。
func TestCodeModeJudgesTheLastREPLResponse(t *testing.T) {
	for name, test := range map[string]struct {
		entries []map[string]any
		deny    bool
	}{
		"repl with text": {entries: []map[string]any{
			assistant("msg_repl", text("Context."), nil),
			assistant("msg_repl", askingREPL(), nil),
		}},
		"repl without text": {entries: []map[string]any{
			assistant("msg_repl", thinking(), nil),
			assistant("msg_repl", askingREPL(), nil),
		}, deny: true},
		"another tool after the repl": {entries: []map[string]any{
			assistant("msg_repl", askingREPL(), nil),
			assistant("msg_repl", toolUse("toolu_poll", "Poll"), nil),
		}, deny: true},
		"virtual entry after the repl": {entries: []map[string]any{
			assistant("msg_repl", askingREPL(), nil),
			assistant("msg_virtual", toolUse("repl_bash", "Bash"), virtual),
		}, deny: true},
		"repl without message id": {entries: []map[string]any{
			assistant("", askingREPL(), nil),
		}, deny: true},
		"text in an earlier response": {entries: []map[string]any{
			assistant("msg_0", text("Context."), nil),
			assistant("msg_0", toolUse("toolu_bash", "Bash"), nil),
			toolResult("toolu_bash"),
			apiRequest(mainQuerySource),
			assistant("msg_repl", thinking(), nil),
			assistant("msg_repl", askingREPL(), nil),
		}, deny: true},
		"repl without the question": {entries: []map[string]any{
			assistant("msg_repl", thinking(), nil),
			assistant("msg_repl", toolUse("toolu_repl", "REPL"), nil),
		}},
		"no repl": {entries: []map[string]any{
			assistant("msg_bash", thinking(), nil),
			assistant("msg_bash", toolUse("toolu_bash", "Bash"), nil),
		}},
		"only virtual entries": {entries: []map[string]any{
			assistant("msg_virtual", toolUse("repl_old", "AskUserQuestion"), virtual),
		}},
		"only an api request": {entries: []map[string]any{apiRequest(mainQuerySource)}},
		"empty transcript":    {},
	} {
		t.Run(name, func(t *testing.T) {
			shortWait(t)
			isolateCache(t)
			got := pre(t, prePayload(writeTranscript(t, test.entries...), map[string]any{"tool_use_id": replAskID}))
			if test.deny {
				wantDeny(t, got)
				return
			}
			wantAllow(t, got)
		})
	}
}

// hook の起動時点で最後の応答が 1 つ前のものなら、それで判定せずに今回の応答が書かれるのを待つ。
func TestCodeModeWaitsForTheAskingResponse(t *testing.T) {
	for name, test := range map[string]struct {
		before []map[string]any
		block  map[string]any
		deny   bool
	}{
		"earlier repl without text": {before: []map[string]any{
			assistant("msg_0", toolUse("toolu_old", "REPL"), nil),
		}, block: text("Context.")},
		"earlier repl with text": {before: []map[string]any{
			assistant("msg_0", text("Earlier."), nil),
			assistant("msg_0", toolUse("toolu_old", "REPL"), nil),
		}, block: thinking(), deny: true},
		"earlier question without text": {before: []map[string]any{
			assistant("msg_0", askingREPL(), nil),
			toolResult("toolu_repl"),
			apiRequest(mainQuerySource),
		}, block: text("Context.")},
		"earlier question with text": {before: []map[string]any{
			assistant("msg_0", text("Earlier."), nil),
			assistant("msg_0", askingREPL(), nil),
			toolResult("toolu_repl"),
			apiRequest(mainQuerySource),
		}, block: thinking(), deny: true},
	} {
		t.Run(name, func(t *testing.T) {
			isolateCache(t)
			transcript := writeTranscript(t, test.before...)
			done := make(chan struct{})
			go func() {
				defer close(done)
				// ブロックは別の行で書かれる。本文の行だけが見えている間も待つこと。
				time.Sleep(200 * time.Millisecond)
				appendLine(t, transcript, assistant("msg_1", test.block, nil))
				time.Sleep(200 * time.Millisecond)
				appendLine(t, transcript, assistant("msg_1", askingREPL(), nil))
			}()
			got := pre(t, prePayload(transcript, map[string]any{"tool_use_id": replAskID}))
			<-done
			if test.deny {
				wantDeny(t, got)
				return
			}
			wantAllow(t, got)
		})
	}
}

// 質問を呼んだ応答が既にあれば待たずに判定する。sidechain の応答とメイン以外の API リクエストは、その応答を古いとみなす理由にしない。
func TestCodeModeDoesNotWaitWhenTheResponseIsWritten(t *testing.T) {
	saved := waitLimit
	waitLimit = time.Minute
	t.Cleanup(func() { waitLimit = saved })
	isolateCache(t)
	transcript := writeTranscript(t,
		apiRequest(mainQuerySource),
		assistant("msg_repl", thinking(), nil),
		assistant("msg_repl", askingREPL(), nil),
		assistant("msg_bash", toolUse("toolu_bash", "Bash"), map[string]any{"isSidechain": true}),
		apiRequest("agent:custom"),
	)
	started := time.Now()
	wantDeny(t, pre(t, prePayload(transcript, map[string]any{"tool_use_id": replAskID})))
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("waited %v", elapsed)
	}
}

// 質問を呼んだ応答が最後まで現れなければ、上限まで待って通し、状態を残さない。
func TestCodeModeAllowsWhenTheResponseNeverAppears(t *testing.T) {
	shortWait(t)
	statePath := isolateCache(t)
	transcript := writeTranscript(t,
		assistant("msg_0", askingREPL(), nil),
		apiRequest(mainQuerySource),
	)
	started := time.Now()
	wantAllow(t, pre(t, prePayload(transcript, map[string]any{"tool_use_id": replAskID})))
	if elapsed := time.Since(started); elapsed < waitLimit {
		t.Fatalf("waited only %v", elapsed)
	}
	if _, found := readState(t, statePath); found {
		t.Fatal("no state must be written")
	}
}

func TestReadsOnlyTheTailOfLargeTranscripts(t *testing.T) {
	isolateCache(t)
	saved := maxTail
	t.Cleanup(func() { maxTail = saved })
	// 末尾から読み始める位置は、前の応答の text の行の途中になる。その断片を捨てても判定できること。
	transcript := writeTranscript(t,
		assistant("msg_0", text(strings.Repeat("x", 4096)), nil),
		assistant("msg_0", toolUse("toolu_bash", "Bash"), nil),
		toolResult("toolu_bash"),
		assistant("msg_1", thinking(), nil),
		assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
	)
	maxTail = 1024
	wantDeny(t, pre(t, prePayload(transcript, nil)))
}

// 読み始めた位置で同じ応答の text の行が切れたときは、本文を読み落とした可能性があるので判定せずに通す。
func TestAllowsWhenTheResponseStartsBeforeTheTail(t *testing.T) {
	saved := maxTail
	t.Cleanup(func() { maxTail = saved })
	maxTail = 1024
	for name, test := range map[string]struct {
		id   string
		tail []map[string]any
	}{
		"direct call": {id: askID, tail: []map[string]any{
			assistant("msg_1", thinking(), nil),
			assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil),
		}},
		"repl call": {id: replAskID, tail: []map[string]any{
			assistant("msg_1", thinking(), nil),
			assistant("msg_1", askingREPL(), nil),
		}},
		"api request first": {id: replAskID, tail: []map[string]any{
			apiRequest(mainQuerySource),
			assistant("msg_1", askingREPL(), nil),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			statePath := isolateCache(t)
			entries := append([]map[string]any{assistant("msg_1", text(strings.Repeat("x", 4096)), nil)}, test.tail...)
			wantAllow(t, pre(t, prePayload(writeTranscript(t, entries...), map[string]any{"tool_use_id": test.id})))
			if _, found := readState(t, statePath); found {
				t.Fatal("no state must be written")
			}
		})
	}
}

func TestReadsALastLineWithoutNewline(t *testing.T) {
	isolateCache(t)
	transcript := writeTranscript(t, assistant("msg_1", thinking(), nil))
	file, err := os.OpenFile(transcript, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	line := jsonLine(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	if _, err := file.WriteString(strings.TrimSuffix(line, "\n")); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	wantDeny(t, pre(t, prePayload(transcript, nil)))
}

func TestStopResumesOncePending(t *testing.T) {
	statePath := isolateCache(t)
	writeState(t, statePath, state{
		Phase: phasePending, ToolUseID: askID, PromptID: "prompt-1",
		Time: time.Now().UTC().Format(time.RFC3339),
	})
	got := runStop(t, stopPayload(nil), hooktest.Options{})
	if got.Decision != "block" || got.Reason != messages.T(hooktest.Language, idResume) {
		t.Fatalf("got %+v, want block with the resume message", got)
	}
	if current, _ := readState(t, statePath); current.Phase != phaseResumed || current.ToolUseID != askID {
		t.Fatalf("state=%+v, want resumed", current)
	}
	// 再開させたのに質問せずに終えたら、状態を消して終わらせる（ループさせない）。
	if got := runStop(t, stopPayload(map[string]any{"stop_hook_active": true}), hooktest.Options{}); got.Decision != "" {
		t.Fatalf("second stop: %+v, want no output", got)
	}
	if _, found := readState(t, statePath); found {
		t.Fatal("the resumed state must be removed")
	}
}

func TestStopResumesEvenWithoutALastMessage(t *testing.T) {
	statePath := isolateCache(t)
	writeState(t, statePath, state{Phase: phasePending, PromptID: "prompt-1", Time: time.Now().UTC().Format(time.RFC3339)})
	if got := runStop(t, stopPayload(map[string]any{"last_assistant_message": ""}), hooktest.Options{}); got.Decision != "block" {
		t.Fatalf("got %+v, want block", got)
	}
}

func TestStopIgnoresStaleOrForeignState(t *testing.T) {
	fresh := time.Now().UTC().Format(time.RFC3339)
	old := time.Now().Add(-31 * time.Minute).UTC().Format(time.RFC3339)
	for name, test := range map[string]struct {
		state   string
		payload string
		block   bool
	}{
		"no state":          {payload: stopPayload(nil)},
		"other prompt":      {state: jsonLine(t, state{Phase: phasePending, PromptID: "prompt-0", Time: fresh}), payload: stopPayload(nil)},
		"stale without id":  {state: jsonLine(t, state{Phase: phasePending, PromptID: "prompt-1", Time: old}), payload: stopPayload(map[string]any{"prompt_id": nil})},
		"broken time":       {state: jsonLine(t, state{Phase: phasePending, Time: "yesterday"}), payload: stopPayload(map[string]any{"prompt_id": nil})},
		"broken state":      {state: "{not json", payload: stopPayload(nil)},
		"fresh without id":  {state: jsonLine(t, state{Phase: phasePending, PromptID: "prompt-1", Time: fresh}), payload: stopPayload(map[string]any{"prompt_id": nil}), block: true},
		"state without id":  {state: jsonLine(t, state{Phase: phasePending, Time: old}), payload: stopPayload(nil), block: true},
		"old state same id": {state: jsonLine(t, state{Phase: phasePending, PromptID: "prompt-1", Time: old}), payload: stopPayload(nil), block: true},
	} {
		t.Run(name, func(t *testing.T) {
			statePath := isolateCache(t)
			if test.state != "" {
				hooktest.WriteFile(t, statePath, test.state)
			}
			got := runStop(t, test.payload, hooktest.Options{})
			if test.block {
				if got.Decision != "block" {
					t.Fatalf("got %+v, want block", got)
				}
				return
			}
			if got.Decision != "" {
				t.Fatalf("got %+v, want no output", got)
			}
			if _, found := readState(t, statePath); found {
				t.Fatal("the state must be removed")
			}
		})
	}
}

func TestStrangeInputsProduceNothing(t *testing.T) {
	statePath := isolateCache(t)
	transcript := writeTranscript(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	writeState(t, statePath, state{Phase: phasePending, PromptID: "prompt-1", Time: time.Now().UTC().Format(time.RFC3339)})
	inputs := []string{
		"", "null", "[]", "{}", "AskUserQuestion", `"Stop"`,
		prePayload(transcript, map[string]any{"tool_use_id": 1}),
		prePayload(transcript, map[string]any{"session_id": 1}),
		prePayload(transcript, map[string]any{"session_id": "../escape"}),
		prePayload(transcript, map[string]any{"session_id": ""}),
		prePayload(transcript, map[string]any{"tool_name": "Bash"}),
		prePayload(transcript, map[string]any{"hook_event_name": "PostToolUse"}),
		stopPayload(map[string]any{"session_id": []any{}}),
		stopPayload(map[string]any{"session_id": "a/b"}),
		stopPayload(map[string]any{"prompt_id": 1}),
	}
	for _, input := range inputs {
		if output := hooktest.Output(t, Definition(), input, hooktest.Options{}); output != "" {
			t.Errorf("input %q: output %q", input, output)
		}
	}
	if current, _ := readState(t, statePath); current.Phase != phasePending {
		t.Fatalf("strange inputs must not touch the state: %+v", current)
	}
}

func TestGateSkipsUnrelatedInput(t *testing.T) {
	if gate([]byte(`{"tool_name":"Bash"}`)) || !gate([]byte(`{"hook_event_name":"Stop"}`)) || !gate([]byte(toolName)) {
		t.Fatal("gate must look only for AskUserQuestion and \"Stop\"")
	}
}

func TestDisabledHookProducesNothing(t *testing.T) {
	statePath := isolateCache(t)
	disabled := hooktest.Options{Config: "hooks:\n  ask-context-guard:\n    enabled: false\n"}
	transcript := writeTranscript(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	if got := hooktest.Run(t, Definition(), prePayload(transcript, nil), disabled); got.Decision != "" {
		t.Fatalf("PreToolUse: %+v", got)
	}
	writeState(t, statePath, state{Phase: phasePending, PromptID: "prompt-1", Time: time.Now().UTC().Format(time.RFC3339)})
	if got := runStop(t, stopPayload(nil), disabled); got.Decision != "" {
		t.Fatalf("Stop: %+v", got)
	}
}

func TestArgvTakesThePayload(t *testing.T) {
	isolateCache(t)
	transcript := writeTranscript(t, assistant("msg_1", toolUse(askID, "AskUserQuestion"), nil))
	wantDeny(t, hooktest.Argv(t, Definition(), prePayload(transcript, nil)))
}
