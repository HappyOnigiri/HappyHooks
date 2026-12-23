// Package pushtarget は、push の送信先が既定ブランチだけかを調べる。push-ci-context と pr-body-staleness が共有する。
//
// 既定ブランチへの直接の push には対象の PR が無いので、両 hook は PR の更新や CI の待機を案内しない。
// コマンドの字句解析は hook ごとに違うため持たず、hook が取り出した push の引数とディレクトリを受け取る。
// 送信先を確かめられないときは既定ブランチとみなさない（案内を出す側に倒す）。
package pushtarget

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/HappyOnigiri/hhx/internal/hookexec"
	"github.com/HappyOnigiri/hhx/internal/toolresponse"
)

// gitTimeout は git の 1 回の上限である。どの呼び出しもローカルの ref を読むだけで、ネットワークへ出ない。
const gitTimeout = 2 * time.Second

// Push はコマンドの中の 1 つの push である。
type Push struct {
	// Dir は push を実行するディレクトリである。
	Dir string
	// Args は push より後ろの引数である。
	Args []string
}

// Move は dir から target へ cd したときのディレクトリを返す。
// シェルの展開が要る target は実在しないパスになり、そこでの git の失敗として「分からない」に倒れる。
func Move(dir, target string) string {
	if target == "~" || strings.HasPrefix(target, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, target[1:])
		}
	}
	if filepath.IsAbs(target) {
		return target
	}
	return filepath.Join(dir, target)
}

// OnlyDefaultBranch は、送信先がすべて既定ブランチだと確認できたかを返す。
// push の結果に送信先があればそれを優先し、無ければ（-q など）引数と現在のブランチから求める。
// cwd は、pushes が空のときに既定ブランチを調べるディレクトリである。
func OnlyDefaultBranch(cwd string, pushes []Push, response any) bool {
	branches := defaultBranches{}
	if destinations, found := reported(response); found {
		dirs := []string{cwd}
		if len(pushes) > 0 {
			dirs = dirs[:0]
			for _, push := range pushes {
				dirs = append(dirs, push.Dir)
			}
		}
		for _, destination := range destinations {
			// どの push の結果かは出力から決まらないので、すべてのディレクトリで既定ブランチであることを求める。
			for _, dir := range dirs {
				if !branches.has(dir, destination) {
					return false
				}
			}
		}
		return len(destinations) > 0
	}
	for _, push := range pushes {
		destinations := requested(push)
		if len(destinations) == 0 {
			return false
		}
		for _, destination := range destinations {
			if !branches.has(push.Dir, destination) {
				return false
			}
		}
	}
	return len(pushes) > 0
}

var (
	// remoteRE は git が ref の一覧の前に出す行である。To は push、From は fetch・pull の一覧が続く。
	remoteRE = regexp.MustCompile(`(?:^|\s)(To|From) \S+\s*$`)
	// updateRE は ref の更新の行（"abc..def  src -> dst"・"* [new branch]  src -> dst"）である。
	updateRE = regexp.MustCompile(`(?:[0-9a-f]+\.{2,3}[0-9a-f]+|\[([^\]]+)\])\s+(\S+)\s+->\s+(\S+)`)
)

// reported は push の結果にある送信先のブランチを返す。found は push した ref の行があったかである。
// タグには PR が無いので destinations に含めない。
func reported(response any) (destinations []string, found bool) {
	text, ok := response.(string)
	if !ok {
		text = toolresponse.Text(response)
	}
	remote := ""
	for line := range strings.SplitSeq(text, "\n") {
		if match := remoteRE.FindStringSubmatch(line); match != nil {
			remote = match[1]
			continue
		}
		match := updateRE.FindStringSubmatch(line)
		if match == nil || remote == "From" {
			continue
		}
		label, source, destination := match[1], match[2], match[3]
		// tail などで見出しが落ちた出力では、追跡ブランチへの更新（main -> origin/main）を fetch とみなす。
		if remote == "" && strings.HasSuffix(destination, "/"+source) && !strings.HasPrefix(destination, "refs/") {
			continue
		}
		found = true
		if label == "new tag" || strings.HasPrefix(destination, "refs/tags/") {
			continue
		}
		destinations = append(destinations, strings.TrimPrefix(destination, "refs/heads/"))
	}
	return destinations, found
}

// valueFlags は値を次の引数に取る push のオプションである。
var valueFlags = map[string]bool{
	"-o": true, "--push-option": true, "--receive-pack": true, "--exec": true, "--repo": true,
}

// requested は引数から送信先のブランチを求める。決められなければ空を返す。
func requested(push Push) []string {
	var positional []string
	for index := 0; index < len(push.Args); index++ {
		arg := push.Args[index]
		switch {
		case arg == "--all", arg == "--branches", arg == "--mirror":
			return nil
		case valueFlags[arg]:
			index++
		case strings.ContainsAny(arg, "<>"):
			// リダイレクト。">" と "/dev/null" のように離れていれば、次の引数はファイル名である。
			if strings.HasSuffix(arg, ">") || strings.HasSuffix(arg, "<") {
				index++
			}
		case !strings.HasPrefix(arg, "-"):
			positional = append(positional, arg)
		}
	}
	refspecs := []string{"HEAD"}
	if len(positional) >= 2 {
		refspecs = positional[1:]
	}
	destinations := make([]string, 0, len(refspecs))
	for _, refspec := range refspecs {
		destination := strings.TrimPrefix(refspec, "+")
		if _, after, ok := strings.Cut(destination, ":"); ok {
			destination = after
		}
		if destination == "HEAD" {
			branch, ok := gitOutput(push.Dir, "symbolic-ref", "-q", "--short", "HEAD")
			if !ok {
				return nil
			}
			destination = branch
		}
		destinations = append(destinations, strings.TrimPrefix(destination, "refs/heads/"))
	}
	return destinations
}

// defaultBranches は、ディレクトリごとに調べた既定ブランチの名前を 1 回の実行の中で使い回す。
type defaultBranches map[string]string

// has は branch が dir のリポジトリの既定ブランチかを返す。
// 既定ブランチは origin/HEAD で決める。origin/HEAD が無ければ master も既定ブランチとみなす。
// main は、origin/HEAD が別のブランチを指していても従来どおり既定ブランチとして扱う。
func (d defaultBranches) has(dir, branch string) bool {
	if branch == "main" {
		return true
	}
	name, known := d[dir]
	if !known {
		name = "master"
		if head, ok := gitOutput(dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); ok {
			name = strings.TrimPrefix(head, "refs/remotes/origin/")
		}
		d[dir] = name
	}
	return branch == name
}

func gitOutput(dir string, args ...string) (string, bool) {
	output, ok := hookexec.Output(dir, gitTimeout, "git", args...)
	output = strings.TrimSpace(output)
	return output, ok && output != ""
}
