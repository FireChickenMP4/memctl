package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/FireChickenMP4/memctl/internal/driveclient"
	"github.com/FireChickenMP4/memctl/internal/memdoc"
	"github.com/FireChickenMP4/memctl/internal/redact"
)

// previewLines 是 dry-run 预览的最大行数，避免把整份文档刷到终端。
const previewLines = 40

// PushOptions 是 push 子命令的入参。
type PushOptions struct {
	Target string
	File   string
	By     string
	DryRun bool
	Force  bool
}

// Push 把本地 Markdown 写回远端文档。
// 顺序刻意固定为「敏感信息扫描 -> 版本校验 -> 改写元数据 -> 写入」：
// 任何一步失败都不会产生远端副作用。
func (a *App) Push(ctx context.Context, opt PushOptions) error {
	target := strings.TrimSpace(opt.Target)
	if target == "" {
		return errors.New("push 需要一个 target（别名或完整标题）")
	}
	if strings.TrimSpace(opt.File) == "" {
		return errors.New("push 需要一个本地 Markdown 文件路径")
	}
	by := singleLine(opt.By)
	if by == "" {
		by = DefaultAgent
	}

	raw, err := os.ReadFile(opt.File)
	if err != nil {
		return fmt.Errorf("读取本地文件失败: %w", err)
	}
	localText := string(raw)

	// 第一道闸：本地内容含敏感信息时直接拒绝，不再进入远端读取与写回流程。
	if err := redact.Scan(localText); err != nil {
		return err
	}
	localDoc := memdoc.Parse(localText)
	localRev, err := localDoc.Revision()
	if err != nil {
		return fmt.Errorf("本地文件不可用: %w", err)
	}

	remote, remoteRaw, err := a.Client.PullMarkdown(ctx, a.resolveTitle(target))
	if err != nil {
		return err
	}
	remoteDoc := memdoc.Parse(string(remoteRaw))
	remoteRev, err := remoteDoc.Revision()
	if err != nil {
		return fmt.Errorf("远端文档不可用: %w", err)
	}

	// 乐观锁：本地 revision 必须等于远端 revision，否则说明另一端先写过。
	if localRev != remoteRev && !opt.Force {
		return fmt.Errorf("版本冲突: 本地 revision=%d 与远端 revision=%d 不一致，请先 pull 合并，或确认覆盖后加 --force", localRev, remoteRev)
	}

	updatedAt := a.now().UTC().Format(TimestampLayout)
	// --force 覆盖时 revision 仍以远端为基准自增，保证跨端单调递增。
	updated, err := localDoc.WithMetadata(remoteRev+1, updatedAt, by)
	if err != nil {
		return err
	}
	// 第二道闸：改写后的最终文本再扫一次，防止拼接环节带出敏感内容。
	if err := redact.Scan(updated); err != nil {
		return err
	}

	if opt.DryRun {
		reportPushPlan(a.out(), remote, remoteDoc.Metadata(), remoteRev, remoteRev+1, updatedAt, by, updated)
		return nil
	}
	if _, err := a.Client.PushMarkdown(ctx, remote.Name, []byte(updated)); err != nil {
		return err
	}
	fmt.Fprintf(a.out(), "[完成] 已写入 %s (revision=%d, updated_by=%s)\n", remote.Name, remoteRev+1, by)
	return nil
}

// reportPushPlan 输出 dry-run 的元数据变更与内容预览，不做任何远端写操作。
func reportPushPlan(w io.Writer, doc driveclient.Doc, old memdoc.Metadata, oldRev, newRev int, updatedAt, updatedBy, text string) {
	fmt.Fprintln(w, "[完成] dry-run: 以下变更未写入远端")
	fmt.Fprintf(w, "  目标: %s\n", doc.Name)
	fmt.Fprintf(w, "  revision: %d -> %d\n", oldRev, newRev)
	fmt.Fprintf(w, "  updated_at: %s -> %s\n", orDash(old.UpdatedAt), updatedAt)
	fmt.Fprintf(w, "  updated_by: %s -> %s\n", orDash(old.UpdatedBy), updatedBy)
	fmt.Fprintf(w, "  --- 内容预览（前 %d 行）---\n", previewLines)
	fmt.Fprintln(w, previewText(text))
}

// previewText 截断到 previewLines 行。
func previewText(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) <= previewLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[:previewLines], "\n") + fmt.Sprintf("\n... 共 %d 行，已截断", len(lines))
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
