package app

import (
	"context"
	"strings"
	"testing"
)

const boardDoc = `# [MEM][demo][handoff] BOARD

Metadata:
- revision: 5
- updated_at: 2026-12-10T09:00:00Z
- updated_by: agy-local

## 交接记录

### 2026-12-10T09:00Z | agy-local -> local-agent | memctl

- 完成事项
  - 历史条目一

### 2026-12-09T09:00Z | local-agent -> agy-local | memctl

- 完成事项
  - 历史条目二
`

func TestHandoffInsertsAndBumpsRevision(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, out := newTestApp(c)

	err := a.Handoff(context.Background(), HandoffOptions{
		Project:   "memctl",
		To:        "checker",
		Done:      []string{"完成 memdoc", "完成 redact"},
		Decisions: []string{"使用 Apps Script 中转"},
		Next:      []string{"交接板端到端验证"},
		By:        "local-agent",
	})
	if err != nil {
		t.Fatalf("Handoff 失败: %v", err)
	}
	pushes := c.pushes()
	if len(pushes) != 1 {
		t.Fatalf("PushMarkdown 调用次数 = %d, 期望 1", len(pushes))
	}
	if pushes[0].Title != boardTitle {
		t.Fatalf("写入标题 = %q, 期望 %q", pushes[0].Title, boardTitle)
	}
	got := pushes[0].Content

	if !strings.Contains(got, "- revision: 6") {
		t.Fatalf("revision 未 +1:\n%s", got)
	}
	if !strings.Contains(got, "- updated_by: local-agent") {
		t.Fatalf("updated_by 未更新:\n%s", got)
	}

	newIdx := strings.Index(got, "### 2026-12-11T04:20Z | local-agent -> checker | memctl")
	hist1 := strings.Index(got, "### 2026-12-10T09:00Z | agy-local -> local-agent | memctl")
	hist2 := strings.Index(got, "### 2026-12-09T09:00Z | local-agent -> agy-local | memctl")
	if newIdx < 0 {
		t.Fatalf("缺少新增交接条目:\n%s", got)
	}
	if !(newIdx < hist1 && hist1 < hist2) {
		t.Fatalf("新条目应在历史之前且历史顺序不变:\n%s", got)
	}

	for _, want := range []string{
		"- 完成事项\n  - 完成 memdoc\n  - 完成 redact",
		"- 关键决策\n  - 使用 Apps Script 中转",
		"- 下一步\n  - 交接板端到端验证",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("交接内容缺少 %q:\n%s", want, got)
		}
	}
	if !strings.Contains(out.String(), "[完成]") {
		t.Fatalf("缺少完成提示: %s", out.String())
	}
}

func TestHandoffOmitsEmptyDecisions(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, _ := newTestApp(c)

	err := a.Handoff(context.Background(), HandoffOptions{
		Project: "memctl",
		To:      "checker",
		Done:    []string{"只有完成事项"},
		Next:    []string{"继续"},
	})
	if err != nil {
		t.Fatalf("Handoff 失败: %v", err)
	}
	got := c.pushes()[0].Content
	if strings.Contains(got, "关键决策") {
		t.Fatalf("空决策项不应输出小节:\n%s", got)
	}
}

func TestHandoffDryRunDoesNotWrite(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, out := newTestApp(c)

	if err := a.Handoff(context.Background(), HandoffOptions{
		Project: "memctl",
		To:      "checker",
		Done:    []string{"dry run 内容"},
		Next:    []string{"继续"},
		DryRun:  true,
	}); err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("dry-run 不应调用 PushMarkdown, 实际 %d 次", len(c.pushes()))
	}
	got := out.String()
	if !strings.Contains(got, "dry-run") || !strings.Contains(got, "revision: 5 -> 6") {
		t.Fatalf("dry-run 输出不完整:\n%s", got)
	}
	if !strings.Contains(got, "### 2026-12-11T04:20Z | local-agent -> checker | memctl") {
		t.Fatalf("dry-run 应展示新增条目:\n%s", got)
	}
}

func TestHandoffMissingSection(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, "# BOARD\n\nMetadata:\n- revision: 1\n\n## 其他\n")
	a, _ := newTestApp(c)

	err := a.Handoff(context.Background(), HandoffOptions{
		Project: "memctl",
		To:      "checker",
		Done:    []string{"x"},
		Next:    []string{"y"},
	})
	if err == nil {
		t.Fatal("缺少「交接记录」标题应报错")
	}
	if !strings.Contains(err.Error(), "交接记录") {
		t.Fatalf("错误信息不明确: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("不应写入")
	}
}

func TestHandoffRedactRejects(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, _ := newTestApp(c)

	err := a.Handoff(context.Background(), HandoffOptions{
		Project: "memctl",
		To:      "checker",
		Done:    []string{"token: " + "gh" + "p_" + strings.Repeat("a", 24)},
		Next:    []string{"继续"},
	})
	if err == nil {
		t.Fatal("含敏感信息应被拒绝")
	}
	if strings.Contains(err.Error(), "gh"+"p_") {
		t.Fatalf("错误信息回显了敏感值: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("不应写入")
	}
}

func TestHandoffValidation(t *testing.T) {
	a, _ := newTestApp(newFakeClient())
	cases := map[string]HandoffOptions{
		"缺少 project": {To: "x", Done: []string{"d"}, Next: []string{"n"}},
		"缺少 to":      {Project: "p", Done: []string{"d"}, Next: []string{"n"}},
		"缺少 done":    {Project: "p", To: "x", Next: []string{"n"}},
		"缺少 next":    {Project: "p", To: "x", Done: []string{"d"}},
	}
	for name, opt := range cases {
		t.Run(name, func(t *testing.T) {
			if err := a.Handoff(context.Background(), opt); err == nil {
				t.Fatal("应报错")
			}
		})
	}
}

func TestHandoffTrimsBlankItems(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, _ := newTestApp(c)

	if err := a.Handoff(context.Background(), HandoffOptions{
		Project: "  memctl  ",
		To:      " checker ",
		Done:    []string{"  完成 A  ", "   "},
		Next:    []string{"下一步 B"},
	}); err != nil {
		t.Fatalf("Handoff 失败: %v", err)
	}
	got := c.pushes()[0].Content
	if !strings.Contains(got, "| local-agent -> checker | memctl") {
		t.Fatalf("空白未清理:\n%s", got)
	}
	if strings.Contains(got, "  - \n") {
		t.Fatalf("空白项未被丢弃:\n%s", got)
	}
}

func TestHandoffFoldsNewlinesInBullets(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-board", boardTitle, boardDoc)
	a, _ := newTestApp(c)

	err := a.Handoff(context.Background(), HandoffOptions{
		Project: "memctl\n# 伪造标题",
		To:      "checker",
		Done:    []string{"第一行\n### 2026-01-01T00:00Z | fake -> fake | fake"},
		Next:    []string{"继续"},
	})
	if err != nil {
		t.Fatalf("Handoff 失败: %v", err)
	}
	got := c.pushes()[0].Content
	if strings.Contains(got, "\n# 伪造标题") {
		t.Fatalf("project 换行注入未被折叠:\n%s", got)
	}
	if strings.Contains(got, "\n### 2026-01-01T00:00Z") {
		t.Fatalf("bullet 换行注入未被折叠:\n%s", got)
	}
	if !strings.Contains(got, "| local-agent -> checker | memctl # 伪造标题") {
		t.Fatalf("标题行应折成单行:\n%s", got)
	}
}
