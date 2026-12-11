package memdoc

import (
	"strings"
	"testing"
	"time"
)

func testTime() time.Time {
	return time.Date(2026, 12, 11, 4, 20, 0, 0, time.UTC)
}

func TestBuildHandoffEntry(t *testing.T) {
	entry := BuildHandoffEntry(HandoffEntry{
		Timestamp: testTime(),
		By:        "local-agent",
		To:        "checker",
		Project:   "memctl",
		Done:      []string{"完成 memdoc", "完成 redact"},
		Decisions: []string{"使用 Apps Script 中转"},
		Next:      []string{"验证交接板往返"},
	})
	want := "### 2026-12-11T04:20Z | local-agent -> checker | memctl\n" +
		"\n- 完成事项\n  - 完成 memdoc\n  - 完成 redact\n" +
		"- 关键决策\n  - 使用 Apps Script 中转\n" +
		"- 下一步\n  - 验证交接板往返"
	if entry != want {
		t.Fatalf("交接条目格式不符:\n得到:\n%s\n期望:\n%s", entry, want)
	}
}

func TestBuildHandoffEntryOmitsEmptyDecisions(t *testing.T) {
	entry := BuildHandoffEntry(HandoffEntry{
		Timestamp: testTime(),
		By:        "pi",
		To:        "agy",
		Project:   "memctl",
		Done:      []string{"done"},
		Next:      []string{"next"},
	})
	if strings.Contains(entry, "关键决策") {
		t.Fatalf("空决策项不应输出小节:\n%s", entry)
	}
	if !strings.Contains(entry, "- 完成事项") || !strings.Contains(entry, "- 下一步") {
		t.Fatalf("必备小节缺失:\n%s", entry)
	}
}

func TestInsertHandoffPrependsAndKeepsHistory(t *testing.T) {
	src := "# BOARD\n\nMetadata:\n- revision: 2\n\n## 交接记录\n\n" +
		"### 2026-12-10T10:00Z | pi -> agy | memctl\n\n- 完成事项\n  - 第一条历史\n\n" +
		"### 2026-12-09T10:00Z | agy -> pi | memctl\n\n- 完成事项\n  - 第二条历史\n"
	entry := BuildHandoffEntry(HandoffEntry{
		Timestamp: testTime(),
		By:        "local-agent",
		To:        "checker",
		Project:   "memctl",
		Done:      []string{"新条目"},
		Next:      []string{"继续"},
	})
	out, err := InsertHandoff(src, entry)
	if err != nil {
		t.Fatalf("InsertHandoff 失败: %v", err)
	}

	idxHeading := strings.Index(out, "## 交接记录")
	idxNew := strings.Index(out, "### 2026-12-11T04:20Z | local-agent -> checker | memctl")
	idxOld1 := strings.Index(out, "### 2026-12-10T10:00Z")
	idxOld2 := strings.Index(out, "### 2026-12-09T10:00Z")
	if idxHeading < 0 || idxNew < 0 || idxOld1 < 0 || idxOld2 < 0 {
		t.Fatalf("条目缺失:\n%s", out)
	}
	if !(idxHeading < idxNew && idxNew < idxOld1 && idxOld1 < idxOld2) {
		t.Fatalf("顺序错误（应新条目在最上、历史顺序不变）:\n%s", out)
	}
	// 新条目必须紧贴标题下方（中间只允许一个空行）。
	between := out[idxHeading+len("## 交接记录") : idxNew]
	if strings.TrimSpace(between) != "" {
		t.Fatalf("新条目与标题之间出现多余内容: %q", between)
	}
	// 元数据块保持原样。
	if !strings.Contains(out, "- revision: 2") {
		t.Fatalf("元数据块被破坏:\n%s", out)
	}
}

func TestInsertHandoffHeadingVariants(t *testing.T) {
	for _, heading := range []string{"# 交接记录", "## 交接记录", "# **交接记录**", "## **交接记录**"} {
		t.Run(heading, func(t *testing.T) {
			src := "# BOARD\n\n" + heading + "\n\n### 2026-12-10T10:00Z | a -> b | p\n"
			out, err := InsertHandoff(src, "### 2026-12-11T04:20Z | c -> d | p")
			if err != nil {
				t.Fatalf("InsertHandoff 失败: %v", err)
			}
			newIdx := strings.Index(out, "2026-12-11T04:20Z")
			oldIdx := strings.Index(out, "2026-12-10T10:00Z")
			if newIdx < 0 || oldIdx < 0 || newIdx > oldIdx {
				t.Fatalf("新条目未插在历史之前:\n%s", out)
			}
			if HandoffHeadingIndex(out) != 2 {
				t.Fatalf("标题行号异常: %d", HandoffHeadingIndex(out))
			}
		})
	}
}

func TestInsertHandoffMissingHeading(t *testing.T) {
	src := "# BOARD\n\nMetadata:\n- revision: 1\n\n## 其他章节\n"
	if _, err := InsertHandoff(src, "### x"); err != ErrNoHandoffSection {
		t.Fatalf("err = %v, 期望 ErrNoHandoffSection", err)
	}
}

func TestInsertHandoffTwiceKeepsReverseOrder(t *testing.T) {
	src := "# BOARD\n\n## 交接记录\n"
	first := BuildHandoffEntry(HandoffEntry{Timestamp: testTime(), By: "a", To: "b", Project: "p",
		Done: []string{"一"}, Next: []string{"n1"}})
	second := BuildHandoffEntry(HandoffEntry{Timestamp: testTime().Add(time.Hour), By: "c", To: "d", Project: "p",
		Done: []string{"二"}, Next: []string{"n2"}})
	out, err := InsertHandoff(src, first)
	if err != nil {
		t.Fatalf("第一次插入失败: %v", err)
	}
	out, err = InsertHandoff(out, second)
	if err != nil {
		t.Fatalf("第二次插入失败: %v", err)
	}
	if strings.Index(out, "T05:20Z") > strings.Index(out, "T04:20Z") {
		t.Fatalf("最新条目应排在最前（倒序）:\n%s", out)
	}
}

func TestInsertHandoffAddsSeparatorWhenHistoryFollowsHeading(t *testing.T) {
	src := "## 交接记录\n### 2026-12-10T10:00Z | a -> b | p\n"
	out, err := InsertHandoff(src, "### 2026-12-11T04:20Z | c -> d | p")
	if err != nil {
		t.Fatalf("InsertHandoff 失败: %v", err)
	}
	if !strings.Contains(out, "| c -> d | p\n\n### 2026-12-10T10:00Z") {
		t.Fatalf("新块与历史之间缺少空行:\n%s", out)
	}
}
