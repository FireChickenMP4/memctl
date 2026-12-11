package memdoc

import (
	"strings"
	"testing"
)

// gdocsExportDoc 是按真实 BOARD 导出结果复刻的样例（内容已脱敏简化）：
// 标题加粗+行内代码、Metadata 头用反引号包裹、列表项是 `* ` 加反引号值、
// 交接记录是 h1 加粗加行内代码、历史条目是 h2。
const gdocsExportDoc = "# **`[MEM][demo][handoff] BOARD`**\n" +
	"\n" +
	"`Metadata:`\n" +
	"\n" +
	"* `schema: mem-v1`  \n" +
	"* `namespace: demo`  \n" +
	"* `scope: handoff/board`  \n" +
	"* `updated_at: 2026-12-11T03:54:00Z`  \n" +
	"* `updated_by: web-agent`  \n" +
	"* `revision: 1`\n" +
	"\n" +
	"# **`写入规则`**\n" +
	"\n" +
	"* `按时间倒序追加。`  \n" +
	"\n" +
	"# **`交接记录`**\n" +
	"\n" +
	"## **`2026-12-11T03:54Z | web-agent -> local-agent | memctl`**\n" +
	"\n" +
	"* `完成事项:`  \n" +
	"  * `已初始化 Drive 目录。`  \n"

func TestParseGoogleDocsBacktickExport(t *testing.T) {
	doc := Parse(gdocsExportDoc)
	rev, err := doc.Revision()
	if err != nil {
		t.Fatalf("真实导出格式应能解析 revision: %v", err)
	}
	if rev != 1 {
		t.Fatalf("revision = %d, 期望 1", rev)
	}
	meta := doc.Metadata()
	if meta.UpdatedAt != "2026-12-11T03:54:00Z" || meta.UpdatedBy != "web-agent" {
		t.Fatalf("元数据解析不符: %+v", meta)
	}
	if len(meta.Extra) != 3 {
		t.Fatalf("未知键应全部保留: %+v", meta.Extra)
	}
}

func TestGoogleDocsExportRoundTrip(t *testing.T) {
	doc := Parse(gdocsExportDoc)
	rev, err := doc.Revision()
	if err != nil {
		t.Fatalf("Revision 失败: %v", err)
	}
	out, err := doc.WithMetadata(rev+1, "2026-12-11T05:00:00Z", "local-agent")
	if err != nil {
		t.Fatalf("WithMetadata 失败: %v", err)
	}
	// 写回后自身必须是可再次解析的规范形式（二次往返）。
	again := Parse(out)
	gotRev, err := again.Revision()
	if err != nil {
		t.Fatalf("二次解析失败: %v\n%s", err, out)
	}
	if gotRev != 2 {
		t.Fatalf("二次解析 revision = %d, 期望 2", gotRev)
	}
	if strings.Contains(out, "`Metadata:`") {
		t.Fatalf("写回应去掉反引号装饰:\n%s", out)
	}
	if !strings.Contains(out, "- schema: mem-v1") || !strings.Contains(out, "- scope: handoff/board") {
		t.Fatalf("未知键丢失:\n%s", out)
	}
	// 正文（含反引号包裹的规则与历史）必须原样保留。
	if !strings.Contains(out, "按时间倒序追加。") || !strings.Contains(out, "2026-12-11T03:54Z | web-agent -> local-agent | memctl") {
		t.Fatalf("正文被破坏:\n%s", out)
	}
}

func TestInsertHandoffIntoGoogleDocsExport(t *testing.T) {
	doc := Parse(gdocsExportDoc)
	rev, err := doc.Revision()
	if err != nil {
		t.Fatalf("Revision 失败: %v", err)
	}
	bumped, err := doc.WithMetadata(rev+1, "2026-12-11T05:00:00Z", "local-agent")
	if err != nil {
		t.Fatalf("WithMetadata 失败: %v", err)
	}
	entry := BuildHandoffEntry(HandoffEntry{
		Timestamp: testTime(),
		By:        "local-agent",
		To:        "web-agent",
		Project:   "memctl",
		Done:      []string{"完成 CLI 实现"},
		Next:      []string{"网页端实读验证"},
	})
	out, err := InsertHandoff(bumped, entry)
	if err != nil {
		t.Fatalf("InsertHandoff 失败（应识别 # **`交接记录`**）: %v", err)
	}
	newIdx := strings.Index(out, "### 2026-12-11T04:20Z | local-agent -> web-agent | memctl")
	histIdx := strings.Index(out, "2026-12-11T03:54Z | web-agent -> local-agent | memctl")
	if newIdx < 0 {
		t.Fatalf("缺少新条目:\n%s", out)
	}
	if newIdx > histIdx {
		t.Fatalf("新条目应在历史之前:\n%s", out)
	}
	// 再解析一次仍要能拿到 revision 2，这是二次往返的核心断言。
	if got, err := Parse(out).Revision(); err != nil || got != 2 {
		t.Fatalf("二次解析失败: rev=%d err=%v", got, err)
	}
}

func TestMetadataHeaderBacktickVariants(t *testing.T) {
	for _, header := range []string{"`Metadata:`", "`Metadata`", "**`Metadata:`**", "## **`Metadata:`**"} {
		text := header + "\n* `revision: 3`\n"
		if _, err := Parse(text).Revision(); err != nil {
			t.Fatalf("header %q 未被识别: %v", header, err)
		}
	}
}
