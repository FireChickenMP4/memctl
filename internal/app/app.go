// Package app 承载 memctl 的子命令逻辑。它只依赖 driveclient.Client 接口，
// 所有行为都能用 fake 客户端做完整单测，不需要真实网络与凭证。
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/FireChickenMP4/memctl/internal/driveclient"
)

const (
	// DefaultAgent 是未显式指定 --by 时的写入者标识。
	DefaultAgent = "local-agent"
	// TimestampLayout 是元数据统一使用的时间格式（UTC）。
	TimestampLayout = time.RFC3339
)

// EffectiveNamespace 归一化命名空间：空值回退到 driveclient 的默认值。
func EffectiveNamespace(namespace string) string {
	if ns := strings.TrimSpace(namespace); ns != "" {
		return ns
	}
	return driveclient.DefaultNamespace
}

// MemoryPrefix 返回记忆文档标题的公共前缀，形如 [MEM][ai]。
func MemoryPrefix(namespace string) string {
	return "[MEM][" + EffectiveNamespace(namespace) + "]"
}

// AliasTitles 返回命名空间下三个短别名对应的文档标题。
func AliasTitles(namespace string) map[string]string {
	prefix := MemoryPrefix(namespace)
	return map[string]string{
		"profile": prefix + "[global] PROFILE",
		"index":   prefix + "[global] ACTIVE-INDEX",
		"board":   prefix + "[handoff] BOARD",
	}
}

// ResolveTitle 把别名换成真实标题；非别名按原样透传，支持精确标题直连。
func ResolveTitle(namespace, target string) string {
	key := strings.ToLower(strings.TrimSpace(target))
	if title, ok := AliasTitles(namespace)[key]; ok {
		return title
	}
	return strings.TrimSpace(target)
}

// AliasFor 返回标题对应的别名，没有别名时返回空串。
func AliasFor(namespace, title string) string {
	for alias, t := range AliasTitles(namespace) {
		if t == title {
			return alias
		}
	}
	return ""
}

// singleLine 把含换行的输入折叠成一行。--by / --project / --done 这类值常由
// agent 生成，换行会插入新的 Markdown 行（甚至伪造 Metadata 字段或交接标题），
// 因此在写进文档前统一压平。
func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.TrimSpace(s)
}

// App 持有依赖，便于测试替换时钟与输出目标。
type App struct {
	Client driveclient.Client
	Out    io.Writer
	// Namespace 决定文档标题前缀 [MEM][<namespace>]，空值走默认命名空间。
	Namespace string
	// Now 默认 time.Now，测试注入固定时间以获得稳定断言。
	Now func() time.Time
}

// New 构造 App，命名空间取默认值，由 cmd 层按配置覆盖。
func New(client driveclient.Client, out io.Writer) *App {
	return &App{Client: client, Out: out, Namespace: driveclient.DefaultNamespace, Now: time.Now}
}

// ns 返回当前生效的命名空间。
func (a *App) ns() string { return EffectiveNamespace(a.Namespace) }

// resolveTitle 按当前命名空间解析别名。
func (a *App) resolveTitle(target string) string { return ResolveTitle(a.ns(), target) }

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) out() io.Writer {
	if a.Out == nil {
		return io.Discard
	}
	return a.Out
}

// Ls 列出记忆文档。默认不打印底层 id，避免 id 出现在终端历史与日志里；
// 需要排查时用 verbose 显式打开。
func (a *App) Ls(ctx context.Context, verbose bool) error {
	docs, err := a.Client.ListMemoryDocs(ctx)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		fmt.Fprintf(a.out(), "[完成] 未发现 %s 文档\n", MemoryPrefix(a.ns()))
		return nil
	}
	for _, d := range docs {
		alias := AliasFor(a.ns(), d.Name)
		if alias == "" {
			alias = "-"
		}
		modified := d.ModifiedTime
		if strings.TrimSpace(modified) == "" {
			modified = "-"
		}
		if verbose {
			fmt.Fprintf(a.out(), "%s\t%s\t%s\t%s\n", alias, d.Name, modified, d.ID)
		} else {
			fmt.Fprintf(a.out(), "%s\t%s\t%s\n", alias, d.Name, modified)
		}
	}
	return nil
}

// PullOptions 是 pull 子命令的入参。
type PullOptions struct {
	Target  string
	OutPath string
}

// Pull 拉取远端文档 Markdown。未指定 OutPath 时写 stdout，指定时原子写文件。
func (a *App) Pull(ctx context.Context, opt PullOptions) error {
	target := strings.TrimSpace(opt.Target)
	if target == "" {
		return errors.New("pull 需要一个 target（别名或完整标题）")
	}
	doc, content, err := a.Client.PullMarkdown(ctx, a.resolveTitle(target))
	if err != nil {
		return err
	}
	if opt.OutPath == "" {
		_, err = a.out().Write(content)
		return err
	}
	if err := writeFileAtomic(opt.OutPath, content); err != nil {
		return err
	}
	fmt.Fprintf(a.out(), "[完成] 已导出 %s -> %s\n", doc.Name, opt.OutPath)
	return nil
}
