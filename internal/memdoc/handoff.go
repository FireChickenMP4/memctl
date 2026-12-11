package memdoc

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrNoHandoffSection 表示文档里没有「交接记录」章节标题。
var ErrNoHandoffSection = errors.New("文档缺少「交接记录」标题")

// handoffHeading 是交接记录章节标题的正文文本。
const handoffHeading = "交接记录"

// HandoffEntry 描述一条交接记录。
type HandoffEntry struct {
	Timestamp time.Time
	By        string
	To        string
	Project   string
	Done      []string
	Decisions []string
	Next      []string
}

// BuildHandoffEntry 生成交接条目 Markdown。
// 时间戳使用分钟精度的 UTC（YYYY-MM-DDTHH:MMZ），与文档整体风格一致；
// 空的小节直接省略，避免留下只有标题的空块。
func BuildHandoffEntry(e HandoffEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s | %s -> %s | %s\n\n", e.Timestamp.UTC().Format("2006-01-02T15:04Z"), e.By, e.To, e.Project)
	writeBullets(&b, "完成事项", e.Done)
	if len(e.Decisions) > 0 {
		writeBullets(&b, "关键决策", e.Decisions)
	}
	writeBullets(&b, "下一步", e.Next)
	return strings.TrimRight(b.String(), "\n")
}

func writeBullets(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	b.WriteString("- ")
	b.WriteString(title)
	b.WriteString("\n")
	for _, it := range items {
		// 子 bullet 用两空格缩进，保持与 Google Docs 导出的嵌套格式一致。
		b.WriteString("  - ")
		b.WriteString(strings.TrimSpace(it))
		b.WriteString("\n")
	}
}

// InsertHandoff 把条目插到「交接记录」标题行紧下方，已有历史条目顺序不变。
// 因为新条目在最上方，多次调用天然形成倒序（最新在前）。
func InsertHandoff(text, entry string) (string, error) {
	lines := strings.Split(text, "\n")
	entryLines := strings.Split(strings.TrimRight(entry, "\n"), "\n")
	for i, line := range lines {
		if !isHandoffHeading(line) {
			continue
		}
		out := make([]string, 0, len(lines)+len(entryLines)+2)
		out = append(out, lines[:i+1]...)
		out = append(out, "")
		out = append(out, entryLines...)
		// 历史条目紧贴标题时也要留一个空行，避免新块与旧块粘连。
		if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
			out = append(out, "")
		}
		out = append(out, lines[i+1:]...)
		return strings.Join(out, "\n"), nil
	}
	return "", ErrNoHandoffSection
}

// HandoffHeadingIndex 返回「交接记录」标题所在行号，-1 表示没有。
func HandoffHeadingIndex(text string) int {
	for i, line := range strings.Split(text, "\n") {
		if isHandoffHeading(line) {
			return i
		}
	}
	return -1
}

// isHandoffHeading 兼容 "# 交接记录"、"## 交接记录"、"# **交接记录**"、
// "# **`交接记录`**" 等写法（后者是 Google Docs 导出加粗+行内代码的形式）。
// 只认标题级（#）形式，避免正文里提到章节名时被误判。
func isHandoffHeading(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "#") {
		return false
	}
	return unescape(trimDecor(strings.TrimLeft(t, "#"))) == handoffHeading
}
