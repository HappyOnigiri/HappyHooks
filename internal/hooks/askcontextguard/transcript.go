package askcontextguard

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
)

// replTool は、コードモード（CLAUDE_CODE_EXPERIMENTAL_CODE_MODE）で AskUserQuestion を中から呼ぶツールである。
const replTool = "REPL"

// apiRequestType と mainQuerySource は、メインの会話の API リクエストの記録を見分ける値である。
// メイン以外（subagent・要約など）のリクエストは、最後の応答が古いかどうかと関係が無い。
const (
	apiRequestType  = "api-request"
	mainQuerySource = "repl_main_thread"
)

// maxTail は transcript の末尾から読む量の上限である。判定するのは直近の応答だけなので、数 MB の transcript を毎回すべて読まない。
// テストで小さくする。
var maxTail int64 = 8 << 20

// entry は transcript の assistant エントリか、メインの会話の API リクエストの記録のうち、判定に使う項目である。
// 1 つの応答はブロックごとに別のエントリへ分かれ、同じ message.id で記録される。
type entry struct {
	// apiRequest はメインの会話の API リクエストの記録であることを示す。応答ではないので、他の項目は零値である。
	apiRequest bool
	messageID  string
	virtual    bool
	hasText    bool
	// asksInREPL は REPL の tool_use の入力に AskUserQuestion の語があることを示す。
	asksInREPL bool
	toolUses   []string
}

// rawEntry は transcript の 1 行である。
type rawEntry struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	IsVirtual   bool   `json:"isVirtual"`
	QuerySource string `json:"querySource"`
	Message     struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type rawBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// replPrefix は、コードモードで REPL の中から呼んだ AskUserQuestion の tool_use_id の接頭辞である。通常の呼び出しは toolu_ で始まる。
const replPrefix = "repl_"

// findResponse は toolUseID の呼び出しを含む応答を transcript から探し、空白以外の text ブロックがあるかを返す。
// transcript は非同期に書かれるので、応答が現れるまで pollInterval おきに waitLimit まで読み直す。
// それでも応答が特定できなければ found が偽になる（呼び出し側は通す）。
//
// 応答は、次の位置のエントリと同じ message.id のエントリすべてである:
//   - 通常の呼び出しは、toolUseID の tool_use を持つエントリ（indexOfToolUse）。
//   - toolUseID が repl_ で始まる呼び出し（コードモードで REPL から呼んだもの）は、質問を呼んだ REPL の応答のエントリ
//     （indexOfAskingREPL）。その tool_use は isVirtual のエントリとしてスクリプトの終了後に書かれ、
//     hook の実行中には現れないので、ID では探せない（v2.1.353 で実測。3 秒待っても現れなかった）。
//     REPL を呼んだ応答の側はスクリプトの実行中に書かれ、説明の本文もこの応答に入る。
func findResponse(path, toolUseID string) (hasText, found bool) {
	reader := &transcriptReader{path: path}
	deadline := time.Now().Add(waitLimit)
	for {
		entries, ok := reader.read()
		if !ok {
			return false, false
		}
		var index int
		if strings.HasPrefix(toolUseID, replPrefix) {
			index = indexOfAskingREPL(entries)
		} else {
			index = indexOfToolUse(entries, toolUseID)
		}
		if index >= 0 {
			hasText := responseHasText(entries, index)
			if !hasText && reader.truncated && responseMayBeCut(entries, index) {
				// 応答の先頭が読んだ範囲より前にあるかもしれず、本文を読み落とした可能性があるので判定しない。
				return false, false
			}
			return hasText, true
		}
		if !time.Now().Before(deadline) {
			return false, false
		}
		time.Sleep(pollInterval)
	}
}

func indexOfToolUse(entries []entry, toolUseID string) int {
	for index := len(entries) - 1; index >= 0; index-- {
		for _, id := range entries[index].toolUses {
			if id == toolUseID {
				return index
			}
		}
	}
	return -1
}

// indexOfAskingREPL は、REPL から質問を呼んだ応答のエントリの位置を返す。まだ書かれていなければ -1 を返す。
//
// hook が読んだ時点で今回の応答がまだ書かれておらず、最後の応答が 1 つ前のものであることがある。
// 次の 2 つを満たすときだけ、最後の非仮想の応答を今回の応答とみなす:
//   - 後ろにメインの会話の API リクエストの記録が無い。あれば次の応答の生成が始まっており、最後の応答は古い。
//   - REPL の入力に AskUserQuestion の語がある。API リクエストの記録が無くなっても、大半の取り違えを防ぐ。
//
// 語が入力に無い呼び方（前のスクリプトで定義した関数を経由するなど）は見つからず、上限まで待って通る。
func indexOfAskingREPL(entries []entry) int {
	for index := len(entries) - 1; index >= 0; index-- {
		if entries[index].apiRequest {
			return -1
		}
		if entries[index].virtual {
			continue
		}
		if responseAsksInREPL(entries, index) {
			return index
		}
		return -1
	}
	return -1
}

// responseHasText は entries[index] と同じ応答（message.id）のどれかに text があるかを返す。
// message.id が無ければ、そのエントリだけを見る。
func responseHasText(entries []entry, index int) bool {
	id := entries[index].messageID
	if id == "" {
		return entries[index].hasText
	}
	for _, item := range entries {
		if item.messageID == id && item.hasText {
			return true
		}
	}
	return false
}

// responseMayBeCut は、読んだ範囲の最初の応答が entries[index] と同じ応答で、応答の先頭を読めたと確かめられないかを返す。
// message.id が無ければ、そのエントリだけが応答なので読み落としは無い。
func responseMayBeCut(entries []entry, index int) bool {
	id := entries[index].messageID
	if id == "" {
		return false
	}
	for _, item := range entries {
		if !item.apiRequest {
			return item.messageID == id
		}
	}
	return false
}

// responseAsksInREPL は entries[index] と同じ応答に、入力に AskUserQuestion の語がある REPL の tool_use があるかを返す。
func responseAsksInREPL(entries []entry, index int) bool {
	id := entries[index].messageID
	if id == "" {
		return entries[index].asksInREPL
	}
	for _, item := range entries {
		if item.messageID == id && item.asksInREPL {
			return true
		}
	}
	return false
}

// transcriptReader は transcript を追記された分だけ読み進める。待つ間に何度も読み直すため、読んだ位置を覚える。
type transcriptReader struct {
	path    string
	offset  int64
	started bool
	// partial は末尾から途中で読み始め、最初の改行までの断片をまだ捨てていないことを示す。
	partial bool
	// truncated は末尾から途中で読み始めたことを示す。読んだ範囲より前に同じ応答のエントリが残っているかもしれない。
	truncated bool
	// rest は最後に読んだ不完全な行である。次に読んだ分と繋げる。
	rest    []byte
	entries []entry
}

// read は追記された完全な行を読んで、これまでのエントリを返す。末尾の改行の無い行は、完全な JSON ならこの回だけ含める。
// ファイルが開けなければ ok が偽になる。
func (r *transcriptReader) read() ([]entry, bool) {
	file, err := os.Open(r.path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	if !r.started {
		r.started = true
		if info, err := file.Stat(); err == nil && info.Size() > maxTail {
			r.offset = info.Size() - maxTail
			r.partial = true
			r.truncated = true
		}
	}
	if _, err := file.Seek(r.offset, io.SeekStart); err != nil {
		return nil, false
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, false
	}
	r.offset += int64(len(data))
	data = append(r.rest, data...)
	if r.partial {
		// 途中から読んだので、最初の改行までの断片は捨てる。
		first := bytes.IndexByte(data, '\n')
		if first < 0 {
			r.rest = append([]byte(nil), data...)
			return r.entries, true
		}
		data, r.partial = data[first+1:], false
	}
	cut := bytes.LastIndexByte(data, '\n')
	complete, rest := data[:cut+1], data[cut+1:]
	r.rest = append([]byte(nil), rest...)
	for _, line := range bytes.Split(complete, []byte("\n")) {
		if parsed, ok := parseLine(line); ok {
			r.entries = append(r.entries, parsed)
		}
	}
	if parsed, ok := parseLine(r.rest); ok {
		return append(r.entries[:len(r.entries):len(r.entries)], parsed), true
	}
	return r.entries, true
}

// parseLine は transcript の 1 行を読む。assistant とメインの会話の API リクエスト以外・sidechain・壊れた行は ok が偽になる。
func parseLine(line []byte) (entry, bool) {
	if !bytes.Contains(line, []byte(`"assistant"`)) && !bytes.Contains(line, []byte(`"`+apiRequestType+`"`)) {
		return entry{}, false
	}
	var raw rawEntry
	if json.Unmarshal(line, &raw) != nil || raw.IsSidechain {
		return entry{}, false
	}
	if raw.Type == apiRequestType && raw.QuerySource == mainQuerySource {
		return entry{apiRequest: true}, true
	}
	if raw.Type != "assistant" {
		return entry{}, false
	}
	parsed := entry{messageID: raw.Message.ID, virtual: raw.IsVirtual}
	var blocks []rawBlock
	if json.Unmarshal(raw.Message.Content, &blocks) != nil {
		return parsed, true
	}
	for _, block := range blocks {
		switch block.Type {
		case "text":
			parsed.hasText = parsed.hasText || strings.IndexFunc(block.Text, isVisible) >= 0
		case "tool_use":
			parsed.toolUses = append(parsed.toolUses, block.ID)
			parsed.asksInREPL = parsed.asksInREPL ||
				block.Name == replTool && bytes.Contains(block.Input, []byte(toolName))
		}
	}
	return parsed, true
}

func isVisible(r rune) bool {
	return !unicode.IsSpace(r)
}
