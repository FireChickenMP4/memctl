// Command memctl 通过 Google Drive API v3 的 text/markdown 导出/导入能力，
// 双向同步本地 agent 的全局记忆与跨端交接板。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/FireChickenMP4/memctl/internal/app"
	"github.com/FireChickenMP4/memctl/internal/driveclient"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "[错误] %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("缺少子命令")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "ls":
		return runLs(rest)
	case "pull":
		return runPull(rest)
	case "push":
		return runPush(rest)
	case "handoff":
		return runHandoff(rest)
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("未知子命令 %q", cmd)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `memctl - Google Drive 记忆同步 CLI

用法:
  memctl ls [--verbose]
  memctl pull <target> [-o <path>]
  memctl push <target> <file> [--by <agent>] [--dry-run] [--force]
  memctl handoff --project <name> --to <agent> --done <text> [--decisions <text>] --next <text> [--by <agent>] [--dry-run]

target 别名（<> 为 config.json 里的 namespace，默认 ai）:
  profile -> [MEM][<namespace>][global] PROFILE
  index   -> [MEM][<namespace>][global] ACTIVE-INDEX
  board   -> [MEM][<namespace>][handoff] BOARD
  其他入参按精确文档标题匹配

配置:
  默认 ~/.config/memctl/config.json，可用 MEMCTL_CONFIG 指定路径；
  MEMCTL_ENDPOINT / MEMCTL_TOKEN / MEMCTL_NAMESPACE 可单独覆盖字段。
  {"endpoint":"https://script.google.com/macros/s/<ID>/exec",
   "token":"<共享 token>","namespace":"ai"}
`)
}

// newApp 负责装配真实客户端，cmd 层只做参数路由。
func newApp() (*app.App, error) {
	cfg, err := driveclient.LoadConfig()
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	a := app.New(driveclient.NewRelayClient(cfg), os.Stdout)
	a.Namespace = cfg.EffectiveNamespace()
	return a, nil
}

func runLs(args []string) error {
	fs := newFlagSet("ls")
	verbose := fs.Bool("verbose", false, "在输出中额外显示文档 id")
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	a, err := newApp()
	if err != nil {
		return err
	}
	return a.Ls(ctx, *verbose)
}

func runPull(args []string) error {
	fs := newFlagSet("pull")
	out := fs.String("o", "", "写入本地文件（默认输出到 stdout）")
	positional, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 1 {
		return errors.New("pull 需要 <target>")
	}
	ctx := context.Background()
	a, err := newApp()
	if err != nil {
		return err
	}
	return a.Pull(ctx, app.PullOptions{Target: positional[0], OutPath: *out})
}

func runPush(args []string) error {
	fs := newFlagSet("push")
	by := fs.String("by", "", "写入者标识（默认 "+app.DefaultAgent+"）")
	dryRun := fs.Bool("dry-run", false, "只打印将要发生的变更，不写远端")
	force := fs.Bool("force", false, "忽略 revision 冲突强制覆盖")
	positional, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 2 {
		return errors.New("push 需要 <target> <file>")
	}
	ctx := context.Background()
	a, err := newApp()
	if err != nil {
		return err
	}
	return a.Push(ctx, app.PushOptions{
		Target: positional[0],
		File:   positional[1],
		By:     *by,
		DryRun: *dryRun,
		Force:  *force,
	})
}

func runHandoff(args []string) error {
	fs := newFlagSet("handoff")
	project := fs.String("project", "", "项目名")
	to := fs.String("to", "", "接收方 agent")
	by := fs.String("by", "", "写入者标识（默认 "+app.DefaultAgent+"）")
	dryRun := fs.Bool("dry-run", false, "只打印将要发生的变更，不写远端")
	var done, decisions, next stringList
	fs.Var(&done, "done", "完成事项，可重复传入多次")
	fs.Var(&decisions, "decisions", "关键决策，可重复传入多次")
	fs.Var(&next, "next", "下一步，可重复传入多次")
	if _, err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	a, err := newApp()
	if err != nil {
		return err
	}
	return a.Handoff(ctx, app.HandoffOptions{
		Project:   *project,
		To:        *to,
		Done:      done,
		Decisions: decisions,
		Next:      next,
		By:        *by,
		DryRun:    *dryRun,
	})
}

// parseFlags 允许 flag 出现在位置参数之后（`pull board -o out.md`）。
// 标准库 flag 遇到第一个非 flag 参数就停止解析，这里把后续片段重新交给
// 同一个 FlagSet，直到只剩位置参数，避免用户按文档顺序输入时静默丢参数。
// 裸 "-" 被 flag 当作普通参数留在 Args() 里，必须跳过，否则会死循环。
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	positional := fs.Args()
	for {
		idx := -1
		for i, a := range positional {
			if a != "-" && strings.HasPrefix(a, "-") {
				idx = i
				break
			}
		}
		if idx < 0 {
			return positional, nil
		}
		kept := append([]string(nil), positional[:idx]...)
		if err := fs.Parse(positional[idx:]); err != nil {
			return nil, err
		}
		next := append(kept, fs.Args()...)
		// 没有进展就返回，避免任何未预见的 flag 包行为导致忙循环。
		if slices.Equal(next, positional) {
			return positional, nil
		}
		positional = next
	}
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("memctl "+name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// stringList 实现 flag.Value，用于支持重复传入的多值参数。
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, "; ") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}
