// Package driveclient 通过 Apps Script Web App 中转访问 Google Drive 上的记忆文档。
// 本地不持有任何 Google 凭证：Apps Script 侧完成 OAuth 与 Drive 调用，
// 本地只拿到一个 endpoint 与共享 token，依赖仅为 Go 标准库。
package driveclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Doc 是一条远端 Google Docs 的元信息。
// modifiedTime 由中转给出 RFC3339 字符串，本地不做时区换算，
// 避免两端时钟/时区差异把时间改错。
type Doc struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ModifiedTime string `json:"modifiedTime"`
}

// Client 是 app 层依赖的最小能力集合，便于单测替换为 fake。
type Client interface {
	// ListMemoryDocs 列出中转侧约定的记忆文档（[MEM][demo] 前缀由 Apps Script 过滤）。
	ListMemoryDocs(ctx context.Context) ([]Doc, error)
	// PullMarkdown 按精确标题拉取 Markdown，同时返回文档元信息。
	PullMarkdown(ctx context.Context, title string) (Doc, []byte, error)
	// PushMarkdown 覆盖写回已有文档的 Markdown 内容。
	PushMarkdown(ctx context.Context, title string, content []byte) (Doc, error)
}

// ErrNotFound 表示中转明确回复「找不到文档」，app 层据此给出友好提示。
var ErrNotFound = errors.New("文档不存在")

// relayRequest / relayResponse 是中转的 JSON 协议。
// 字段名与 Apps Script 侧严格一致，改动必须两端同步。
type relayRequest struct {
	Token   string `json:"token"`
	Action  string `json:"action"`
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
}

type relayResponse struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Detail  string `json:"detail"`
	Files   []Doc  `json:"files"`
	File    *Doc   `json:"file"`
	Content string `json:"content"`
}

const (
	// maxResponseBytes 限制响应读取体积，避免异常登录页把内存吃满。
	maxResponseBytes = 8 << 20
	// requestTimeout 是单次中转调用的超时。Apps Script 冷启动 + 大文档导出
	// 偶尔要十几秒，45s 在「不卡死本地 agent」与「容忍冷启动」之间取折中。
	requestTimeout = 45 * time.Second
)

// readAllLimited 读取响应体并限制体积。多读 1 字节用于区分「刚好到上限」
// 与「真的超限」，避免被截断的 JSON 被误判成 endpoint 未授权。
func readAllLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("中转响应超过 %d 字节上限，文档可能过大", maxResponseBytes)
	}
	return data, nil
}

// statusError 把 HTTP 状态码翻译成可读错误，绝不包含请求体或 token。
func statusError(resp *http.Response) error {
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "未知"
	}
	return fmt.Errorf("中转返回 HTTP %d（Content-Type: %s），请检查 endpoint 是否已部署为「任何人可访问」", resp.StatusCode, ct)
}
