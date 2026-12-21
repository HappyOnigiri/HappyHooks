package askcontextguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/HappyOnigiri/hhx/internal/hookcache"
)

const (
	phasePending = "pending"
	phaseResumed = "resumed"
)

// state はセッションごとの状態である。失っても、1 回分の再開が欠けるか止めずに通すだけなので害は無い。
type state struct {
	Phase     string `json:"phase"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	PromptID  string `json:"prompt_id,omitempty"`
	Time      string `json:"time"`
}

// sessionPattern はファイル名に使ってよい session_id である。Claude Code の session_id は UUID なので、
// 区切りや . を含むものは使わずに通す（パスの外へ出ないようにする）。
var sessionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// store は 1 セッションの状態ファイルである。
type store struct {
	dir, name string
}

// newStore は session の状態ファイルを返す。session が空かパスに使えなければ ok が偽になる（状態を使わずに通す）。
func newStore(session string) (store, bool) {
	if !sessionPattern.MatchString(session) {
		return store{}, false
	}
	dir, err := hookcache.Dir(Name)
	if err != nil {
		return store{}, false
	}
	return store{dir: dir, name: session + ".json"}, true
}

// load は状態を読む。ファイルが無ければ found が偽になる。壊れていれば phase が空の状態を返す。
func (s store) load() (state, bool) {
	data, err := os.ReadFile(filepath.Join(s.dir, s.name))
	if err != nil {
		return state{}, false
	}
	var current state
	if json.Unmarshal(data, &current) != nil {
		return state{}, true
	}
	return current, true
}

// save は value に今の時刻を入れて書き、書けたかを返す。書けなくても hook は止めない（fail-open）ので、エラーは返さない。
func (s store) save(value state) bool {
	value.Time = now().UTC().Format(time.RFC3339)
	data, err := json.Marshal(value)
	if err != nil {
		return false
	}
	return hookcache.WriteFile(s.dir, s.name, data) == nil
}

func (s store) remove() {
	_ = os.Remove(filepath.Join(s.dir, s.name))
}
