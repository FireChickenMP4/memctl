package memdoc

import (
	"strings"
	"testing"
)

// standardDoc 是本地手写的标准 Markdown 形态。
const standardDoc = `# [MEM][demo][global] PROFILE

Metadata:
- revision: 3
- updated_at: 2026-12-10T08:00:00Z
- updated_by: local-agent
- scope: global

## 身份

- 用户: demo
- 目标: 跨端记忆同步

## 交接记录

### 2026-12-09T10:00Z | pi -> checker | memctl

- 完成事项
  - 旧条目保留
`

// gdocsDoc 是 Google Docs 导出后的真实变体：加粗的 Metadata 头、
// 转义下划线、列表项前两空格缩进。
const gdocsDoc = `# [MEM][demo][global] PROFILE

**Metadata:**

  - revision: 7
  - updated\_at: 2026-12-10T09:30:00Z
  - updated\_by: agy-local

## 身份

- 用户: demo
`

func TestParseStandardMetadata(t *testing.T) {
	doc := Parse(standardDoc)
	if !doc.HasMetadataBlock() {
		t.Fatalf("应识别 Metadata 块")
	}
	rev, err := doc.Revision()
	if err != nil {
		t.Fatalf("Revision 失败: %v", err)
	}
	if rev != 3 {
		t.Fatalf("revision = %d, 期望 3", rev)
	}
	meta := doc.Metadata()
	if meta.UpdatedAt != "2026-12-10T08:00:00Z" {
		t.Fatalf("updated_at = %q", meta.UpdatedAt)
	}
	if meta.UpdatedBy != "local-agent" {
		t.Fatalf("updated_by = %q", meta.UpdatedBy)
	}
	if len(meta.Extra) != 1 || meta.Extra[0].Key != "scope" || meta.Extra[0].Value != "global" {
		t.Fatalf("未知键未保留: %+v", meta.Extra)
	}
}

func TestParseGoogleDocsVariantMetadata(t *testing.T) {
	doc := Parse(gdocsDoc)
	rev, err := doc.Revision()
	if err != nil {
		t.Fatalf("Revision 失败: %v", err)
	}
	if rev != 7 {
		t.Fatalf("revision = %d, 期望 7", rev)
	}
	meta := doc.Metadata()
	if meta.UpdatedAt != "2026-12-10T09:30:00Z" {
		t.Fatalf("转义的 updated_at 未还原: %q", meta.UpdatedAt)
	}
	if meta.UpdatedBy != "agy-local" {
		t.Fatalf("转义的 updated_by 未还原: %q", meta.UpdatedBy)
	}
}

func TestParseMetadataHeaderVariants(t *testing.T) {
	cases := map[string]string{
		"裸冒号":       "Metadata:\n- revision: 1\n",
		"标题二级":      "## Metadata\n- revision: 1\n",
		"加粗带冒号":     "**Metadata:**\n- revision: 1\n",
		"标题加粗":      "## **Metadata**\n- revision: 1\n",
		"无冒号":       "Metadata\n- revision: 1\n",
		"星号列表加缩进":   "Metadata:\n  * revision: 1\n",
		"块内空行仍属同一块": "Metadata:\n- revision: 2\n\n- updated_by: pi\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			doc := Parse(text)
			rev, err := doc.Revision()
			if err != nil {
				t.Fatalf("Revision 失败: %v", err)
			}
			if rev != 1 && rev != 2 {
				t.Fatalf("revision = %d", rev)
			}
		})
	}
}

func TestWithMetadataRoundTrip(t *testing.T) {
	for name, src := range map[string]string{"标准": standardDoc, "GDocs 变体": gdocsDoc} {
		t.Run(name, func(t *testing.T) {
			doc := Parse(src)
			rev, err := doc.Revision()
			if err != nil {
				t.Fatalf("Revision 失败: %v", err)
			}
			out, err := doc.WithMetadata(rev+1, "2026-12-11T04:20:00Z", "local-agent")
			if err != nil {
				t.Fatalf("WithMetadata 失败: %v", err)
			}
			if strings.Contains(out, `\_`) {
				t.Fatalf("写回结果仍含反斜杠转义:\n%s", out)
			}
			again := Parse(out)
			gotRev, err := again.Revision()
			if err != nil {
				t.Fatalf("往返后 Revision 失败: %v", err)
			}
			if gotRev != rev+1 {
				t.Fatalf("往返后 revision = %d, 期望 %d", gotRev, rev+1)
			}
			meta := again.Metadata()
			if meta.UpdatedAt != "2026-12-11T04:20:00Z" || meta.UpdatedBy != "local-agent" {
				t.Fatalf("元数据未刷新: %+v", meta)
			}
		})
	}
}

func TestWithMetadataKeepsBodyAndExtras(t *testing.T) {
	doc := Parse(standardDoc)
	out, err := doc.WithMetadata(4, "2026-12-11T04:20:00Z", "local-agent")
	if err != nil {
		t.Fatalf("WithMetadata 失败: %v", err)
	}
	for _, want := range []string{
		"## 身份",
		"- 用户: demo",
		"- 目标: 跨端记忆同步",
		"### 2026-12-09T10:00Z | pi -> checker | memctl",
		"  - 旧条目保留",
		"- scope: global",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("写回后丢失内容 %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "Metadata:") != 1 {
		t.Fatalf("Metadata 头数量异常:\n%s", out)
	}
	if strings.Contains(out, "**Metadata:**") {
		t.Fatalf("写回应规范化为标准 Markdown 头:\n%s", out)
	}
}

func TestBumpRevision(t *testing.T) {
	doc := Parse(gdocsDoc)
	out, err := doc.BumpRevision("2026-12-11T04:20:00Z", "checker")
	if err != nil {
		t.Fatalf("BumpRevision 失败: %v", err)
	}
	rev, err := Parse(out).Revision()
	if err != nil {
		t.Fatalf("Revision 失败: %v", err)
	}
	if rev != 8 {
		t.Fatalf("revision = %d, 期望 8", rev)
	}
}

func TestRevisionErrors(t *testing.T) {
	t.Run("缺少 Metadata 块", func(t *testing.T) {
		doc := Parse("# 标题\n\n正文\n")
		if _, err := doc.Revision(); err != ErrNoMetadataBlock {
			t.Fatalf("err = %v, 期望 ErrNoMetadataBlock", err)
		}
		if _, err := doc.WithMetadata(1, "t", "b"); err != ErrNoMetadataBlock {
			t.Fatalf("WithMetadata err = %v, 期望 ErrNoMetadataBlock", err)
		}
	})
	t.Run("缺少 revision", func(t *testing.T) {
		doc := Parse("Metadata:\n- updated_at: 2026-12-10T08:00:00Z\n")
		if _, err := doc.Revision(); err != ErrNoRevision {
			t.Fatalf("err = %v, 期望 ErrNoRevision", err)
		}
	})
	t.Run("revision 非数字", func(t *testing.T) {
		doc := Parse("Metadata:\n- revision: abc\n")
		if _, err := doc.Revision(); err != ErrNoRevision {
			t.Fatalf("err = %v, 期望 ErrNoRevision", err)
		}
	})
}

func TestChineseContentPreserved(t *testing.T) {
	src := "Metadata:\n- revision: 1\n\n## 说明\n\n- 中文：跨端记忆同步，保留标点。\n"
	doc := Parse(src)
	out, err := doc.WithMetadata(2, "2026-12-11T04:20:00Z", "local-agent")
	if err != nil {
		t.Fatalf("WithMetadata 失败: %v", err)
	}
	if !strings.Contains(out, "中文：跨端记忆同步，保留标点。") {
		t.Fatalf("中文内容被破坏:\n%s", out)
	}
}
