// Package memdoc 负责记忆文档的纯文本处理：解析/更新头部 Metadata 块，
// 以及在「交接记录」章节插入新条目。本包刻意不依赖网络与 Drive SDK，
// 便于用真实导出文本做往返测试。
package memdoc

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	// ErrNoMetadataBlock 表示文档里没有找到 Metadata 头部块。
	ErrNoMetadataBlock = errors.New("文档缺少 Metadata 块")
	// ErrNoRevision 表示 Metadata 块存在但没有可用的 revision 字段。
	ErrNoRevision = errors.New("文档缺少有效的 revision 字段")
)

// 列表项：允许 -, *, + 三种符号，并允许前导缩进（Google Docs 导出常带两空格）。
var listItemRe = regexp.MustCompile(`^\s*[-*+]\s+(.+)$`)

// 合法键名：Google Docs 导出会把下划线转义成 \_，还原后应匹配该模式。
var keyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Field 是 Metadata 块中的一条键值项。
type Field struct {
	Key   string
	Value string
}

// Metadata 是解析后的元数据。未知键保留在 Extra 中，避免写回时丢信息。
type Metadata struct {
	Revision    int
	HasRevision bool
	UpdatedAt   string
	UpdatedBy   string
	Extra       []Field
}

// Document 是解析后的 Markdown 文档。
// lines 保留原文，metaStart/metaEnd 标记元数据块（含头部行）的行区间 [start, end)，
// 更新时只替换该区间，保证正文与历史条目逐字节不变。
type Document struct {
	lines     []string
	metaStart int
	metaEnd   int
	meta      Metadata
}

// Parse 解析文档。找不到 Metadata 块不算解析错误，由 Revision 等方法显式报告，
// 这样 pull/ls 等只读路径不会被格式问题挡住。
func Parse(text string) *Document {
	lines := strings.Split(text, "\n")
	doc := &Document{lines: lines, metaStart: -1, metaEnd: -1}
	for i, line := range lines {
		if !isMetadataHeader(line) {
			continue
		}
		fields, end := collectMetaFields(lines, i+1)
		doc.metaStart, doc.metaEnd = i, end
		doc.meta = buildMetadata(fields)
		return doc
	}
	return doc
}

// Metadata 返回解析结果。
func (d *Document) Metadata() Metadata { return d.meta }

// HasMetadataBlock 报告是否存在 Metadata 头部块。
func (d *Document) HasMetadataBlock() bool { return d.metaStart >= 0 }

// Revision 返回 revision 字段，缺失时返回错误而不是猜一个默认值。
func (d *Document) Revision() (int, error) {
	if !d.HasMetadataBlock() {
		return 0, ErrNoMetadataBlock
	}
	if !d.meta.HasRevision {
		return 0, ErrNoRevision
	}
	return d.meta.Revision, nil
}

// Text 返回原文（未做任何规范化）。
func (d *Document) Text() string { return strings.Join(d.lines, "\n") }

// WithMetadata 用给定值重写 Metadata 块，返回新文档文本。
func (d *Document) WithMetadata(revision int, updatedAt, updatedBy string) (string, error) {
	if !d.HasMetadataBlock() {
		return "", ErrNoMetadataBlock
	}
	block := renderMetadata(revision, updatedAt, updatedBy, d.meta.Extra)
	out := make([]string, 0, len(d.lines)+len(block)+1)
	out = append(out, d.lines[:d.metaStart]...)
	out = append(out, block...)
	out = append(out, d.lines[d.metaEnd:]...)
	return strings.Join(out, "\n"), nil
}

// BumpRevision 在现有 revision 上自增，并刷新 updated_at / updated_by。
func (d *Document) BumpRevision(updatedAt, updatedBy string) (string, error) {
	rev, err := d.Revision()
	if err != nil {
		return "", err
	}
	return d.WithMetadata(rev+1, updatedAt, updatedBy)
}

// renderMetadata 输出干净的标准 Markdown：不带反斜杠转义，键名统一小写风格。
// 顺序固定为 revision / updated_at / updated_by，其余未知键按原顺序追加。
func renderMetadata(revision int, updatedAt, updatedBy string, extra []Field) []string {
	lines := []string{"Metadata:", fmt.Sprintf("- revision: %d", revision)}
	if updatedAt != "" {
		lines = append(lines, "- updated_at: "+updatedAt)
	}
	if updatedBy != "" {
		lines = append(lines, "- updated_by: "+updatedBy)
	}
	for _, f := range extra {
		lines = append(lines, "- "+f.Key+": "+f.Value)
	}
	return lines
}

// collectMetaFields 从 header 后一行开始收集元数据项，返回字段与块结束行号（不含）。
// 块内允许出现空行，但空行之后必须紧跟元数据项，否则视为块结束。
func collectMetaFields(lines []string, start int) ([]Field, int) {
	var fields []Field
	end := start
	for i := start; i < len(lines); {
		if strings.TrimSpace(lines[i]) == "" {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) {
				if _, _, ok := parseMetaItem(lines[j]); ok {
					i = j
					continue
				}
			}
			break
		}
		key, value, ok := parseMetaItem(lines[i])
		if !ok {
			break
		}
		fields = append(fields, Field{Key: key, Value: value})
		end = i + 1
		i++
	}
	return fields, end
}

// parseMetaItem 解析一行元数据项，兼容带 bullet 与缩进的形式。
func parseMetaItem(line string) (key, value string, ok bool) {
	raw := line
	if m := listItemRe.FindStringSubmatch(raw); m != nil {
		raw = m[1]
	}
	idx := strings.Index(raw, ":")
	if idx <= 0 {
		return "", "", false
	}
	key = strings.Trim(keyStrip(unescape(raw[:idx])), "*` ")
	if !keyRe.MatchString(key) {
		return "", "", false
	}
	value = keyStrip(unescape(raw[idx+1:]))
	return key, value, true
}

// keyStrip 只清理首尾空白与 Markdown 装饰字符，不动值内部的字符。
func keyStrip(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "*`")
	return strings.TrimSpace(s)
}

// isMetadataHeader 识别 "Metadata:"、"## **Metadata**"、"**Metadata:**"、"`Metadata:`" 等变体。
func isMetadataHeader(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	// 去掉 Markdown 标题前缀，避免把正文里以 # 开头的普通内容误判。
	if strings.HasPrefix(t, "#") {
		t = strings.TrimLeft(t, "#")
	}
	return strings.EqualFold(unescape(trimDecor(t)), "Metadata")
}

// trimDecor 去掉 Google Docs 导出常见的 Markdown 装饰：加粗星号、行内代码
// 反引号、句末冒号。用于比对结构性关键字（Metadata / 交接记录），
// 避免为每种导出写法各写一条规则。
func trimDecor(s string) string {
	s = strings.TrimSpace(s)
	for {
		prev := s
		s = strings.TrimSpace(strings.Trim(s, "`*"))
		s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
		if prev == s {
			return s
		}
	}
}

// unescape 还原 Google Docs 导出产生的反斜杠转义（主要是下划线）。
func unescape(s string) string {
	s = strings.ReplaceAll(s, `\_`, "_")
	s = strings.ReplaceAll(s, `\*`, "*")
	return s
}

func buildMetadata(fields []Field) Metadata {
	var m Metadata
	for _, f := range fields {
		switch strings.ToLower(f.Key) {
		case "revision":
			// 非数字的 revision 视为无效，交给 Revision 报错。
			if n, err := strconv.Atoi(strings.TrimSpace(f.Value)); err == nil {
				m.Revision = n
				m.HasRevision = true
			}
		case "updated_at":
			m.UpdatedAt = f.Value
		case "updated_by":
			m.UpdatedBy = f.Value
		default:
			m.Extra = append(m.Extra, f)
		}
	}
	return m
}
