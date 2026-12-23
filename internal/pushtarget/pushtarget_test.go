package pushtarget

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HappyOnigiri/hhx/internal/hooktest"
)

func TestMain(m *testing.M) {
	os.Exit(hooktest.Main(m))
}

func repository(t *testing.T, current, defaultBranch string) string {
	t.Helper()
	dir := hooktest.GitRepo(t, filepath.Join(hooktest.TempDir(t), "repo"), "https://github.com/owner/repo.git", false)
	hooktest.Git(t, dir, "symbolic-ref", "HEAD", "refs/heads/"+current)
	if defaultBranch != "" {
		hooktest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+defaultBranch)
	}
	return dir
}

func TestReportedDestinations(t *testing.T) {
	dir := repository(t, "feature", "develop")
	for output, want := range map[string]bool{
		"To github.com:o/r.git\n   abc..def  main -> main\n":                  true,
		"To github.com:o/r.git\n   abc..def  HEAD -> develop\n":               true,
		"To github.com:o/r.git\n + abc...def HEAD -> develop (forced update)": true,
		"   abc..def  HEAD -> develop":                                        true,
		"   abc..def  HEAD -> refs/heads/develop":                             true,
		// origin/HEAD が分かっているので、master は既定ブランチではない。
		"To github.com:o/r.git\n   abc..def  master -> master\n": false,
		// 送信先が fetch の追跡ブランチと同じ形でも、To の後なら push の結果である。
		"To github.com:o/r.git\n   abc..def  x -> team/x\n":                                       false,
		"To github.com:o/r.git\n   abc..def  develop -> develop\n * [new branch]      x -> x\n":   false,
		"To github.com:o/r.git\n   abc..def  develop -> develop\n * [new tag]         v1 -> v1\n": true,
		"To github.com:o/r.git\n * [new tag]         v1 -> v1\n":                                  false,
		// 同じコマンドの fetch・pull の一覧と、ref の更新ではない矢印は数えない。
		"From github.com:o/r\n   abc..def  x -> origin/x\n * [new tag] v1 -> v1\nTo github.com:o/r.git\n   abc..def  develop -> develop\n": true,
		"   abc..def  x -> origin/x\n   abc..def  develop -> develop\n":                                                                    true,
		"renamed foo -> bar\nTo github.com:o/r.git\n   abc..def  develop -> develop\n":                                                     true,
	} {
		for _, response := range []any{map[string]any{"stderr": output}, output} {
			if got := OnlyDefaultBranch(dir, []Push{{Dir: dir}}, response); got != want {
				t.Errorf("%q: got %v, want %v", output, got, want)
			}
			if got := OnlyDefaultBranch(dir, nil, response); got != want {
				t.Errorf("%q without a parsed push: got %v, want %v", output, got, want)
			}
		}
	}
}

func TestRequestedDestinations(t *testing.T) {
	onDefault, onFeature := repository(t, "develop", "develop"), repository(t, "feature", "develop")
	for args, want := range map[string][2]bool{
		// 値は、現在のブランチが既定ブランチのときと feature のときの結果である。
		"":                               {true, false},
		"-q":                             {true, false},
		"origin":                         {true, false},
		"origin HEAD":                    {true, false},
		"origin develop":                 {true, true},
		"origin +HEAD:develop":           {true, true},
		"origin HEAD:refs/heads/develop": {true, true},
		"-o ci.skip origin develop":      {true, true},
		"-q origin develop 2>":           {true, true},
		"-q origin develop > /dev/null":  {true, true},
		"-q origin develop >/dev/null":   {true, true},
		"origin feature":                 {false, false},
		"origin develop:feature":         {false, false},
		"origin develop feature":         {false, false},
		"--all origin":                   {false, false},
		"--mirror":                       {false, false},
	} {
		for index, dir := range []string{onDefault, onFeature} {
			push := Push{Dir: dir, Args: strings.Fields(args)}
			if got := OnlyDefaultBranch(dir, []Push{push}, map[string]any{}); got != want[index] {
				t.Errorf("%q in %s: got %v, want %v", args, dir, got, want[index])
			}
		}
	}
	if OnlyDefaultBranch(onDefault, nil, nil) {
		t.Error("an unknown push must not be treated as a default branch push")
	}
	if OnlyDefaultBranch(onDefault, []Push{{Dir: onDefault}, {Dir: onFeature}}, nil) {
		t.Error("every push must target the default branch")
	}
}

func TestUnknownDefaultBranch(t *testing.T) {
	dir := repository(t, "feature", "")
	for _, dir := range []string{dir, filepath.Join(dir, "missing")} {
		for branch, want := range map[string]bool{"main": true, "master": true, "develop": false} {
			if got := OnlyDefaultBranch(dir, []Push{{Dir: dir, Args: []string{"origin", branch}}}, nil); got != want {
				t.Errorf("%s in %s: got %v, want %v", branch, dir, got, want)
			}
		}
		if OnlyDefaultBranch(dir, []Push{{Dir: filepath.Join(dir, "missing")}}, nil) {
			t.Error("an unreadable current branch must not be treated as the default branch")
		}
	}
}

func TestMove(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for target, want := range map[string]string{
		"/b": "/b", "b": "/a/b", "../b": "/b", "~": home, "~/b": filepath.Join(home, "b"),
	} {
		if got := Move("/a", target); got != want {
			t.Errorf("Move(%q)=%q, want %q", target, got, want)
		}
	}
}
