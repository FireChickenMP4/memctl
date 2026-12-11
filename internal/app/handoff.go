package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/FireChickenMP4/memctl/internal/memdoc"
	"github.com/FireChickenMP4/memctl/internal/redact"
)

// HandoffOptions 是 handoff 子命令的入参。
// Done / Decisions / Next 支持重复传参，每项生成一条子 bullet。
type HandoffOptions struct {
	Project   string
	To        string
	Done      []string
	Decisions []string
	Next      []string
	By        string
	DryRun    bool
}

// Handoff 在交接板顶部插入一条新记录。
func (a *App) Handoff(ctx context.Context, opt HandoffOptions) error {
	project := singleLine(opt.Project)
	to := singleLine(opt.To)
	if project == "" {
		return errors.New("handoff 需要 --project")
	}
	if to == "" {
		return errors.New("handoff 需要 --to（接收方 agent）")
	}
	done := cleanList(opt.Done)
	decisions := cleanList(opt.Decisions)
	next := cleanList(opt.Next)
	if len(done) == 0 {
		return errors.New("handoff 至少需要一条 --done")
	}
	if len(next) == 0 {
		return errors.New("handoff 至少需要一条 --next")
	}
	by := singleLine(opt.By)
	if by == "" {
		by = DefaultAgent
	}

	now := a.now().UTC()
	entry := memdoc.BuildHandoffEntry(memdoc.HandoffEntry{
		Timestamp: now,
		By:        by,
		To:        to,
		Project:   project,
		Done:      done,
		Decisions: decisions,
		Next:      next,
	})
	// 新内容先过敏感信息扫描，避免把密钥写进跨端交接板。
	if err := redact.Scan(entry); err != nil {
		return err
	}

	remote, raw, err := a.Client.PullMarkdown(ctx, a.resolveTitle("board"))
	if err != nil {
		return err
	}
	doc := memdoc.Parse(string(raw))
	remoteRev, err := doc.Revision()
	if err != nil {
		return fmt.Errorf("交接板不可用: %w", err)
	}

	updatedAt := now.Format(TimestampLayout)
	bumped, err := doc.WithMetadata(remoteRev+1, updatedAt, by)
	if err != nil {
		return err
	}
	final, err := memdoc.InsertHandoff(bumped, entry)
	if err != nil {
		return err
	}
	if err := redact.Scan(final); err != nil {
		return err
	}

	if opt.DryRun {
		fmt.Fprintln(a.out(), "[完成] dry-run: 以下变更未写入远端")
		fmt.Fprintf(a.out(), "  目标: %s\n", remote.Name)
		fmt.Fprintf(a.out(), "  revision: %d -> %d\n", remoteRev, remoteRev+1)
		fmt.Fprintf(a.out(), "  updated_at: %s\n", updatedAt)
		fmt.Fprintln(a.out(), "  --- 新增交接记录 ---")
		fmt.Fprintln(a.out(), entry)
		return nil
	}
	if _, err := a.Client.PushMarkdown(ctx, remote.Name, []byte(final)); err != nil {
		return err
	}
	fmt.Fprintf(a.out(), "[完成] 已写入 %s (revision=%d, project=%s, to=%s)\n", remote.Name, remoteRev+1, project, to)
	return nil
}

// cleanList 去掉空白项并保持原有顺序。
func cleanList(items []string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if v := singleLine(it); v != "" {
			out = append(out, v)
		}
	}
	return out
}
