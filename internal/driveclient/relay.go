package driveclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// RelayClient 是 Client 的真实实现：所有请求都是 POST 到同一个 Apps Script endpoint。
type RelayClient struct {
	endpoint string
	token    string
	// http 默认跟随重定向：Apps Script 对 POST 回 302 -> script.googleusercontent.com，
	// Go 按 RFC 把后续请求降级为 GET，这正是拿到最终 JSON 的链路。
	http *http.Client
}

var _ Client = (*RelayClient)(nil)

// NewRelayClient 用已校验的配置构造客户端。
func NewRelayClient(cfg Config) *RelayClient {
	return &RelayClient{
		endpoint: cfg.Endpoint,
		token:    cfg.Token,
		http:     &http.Client{Timeout: requestTimeout},
	}
}

// ListMemoryDocs 拉取记忆文档列表。
func (c *RelayClient) ListMemoryDocs(ctx context.Context) ([]Doc, error) {
	resp, err := c.do(ctx, relayRequest{Action: "ls"})
	if err != nil {
		return nil, err
	}
	if resp.Files == nil {
		return []Doc{}, nil
	}
	return resp.Files, nil
}

// PullMarkdown 按精确标题拉取文档。
func (c *RelayClient) PullMarkdown(ctx context.Context, title string) (Doc, []byte, error) {
	resp, err := c.do(ctx, relayRequest{Action: "pull", Title: title})
	if err != nil {
		return Doc{}, nil, err
	}
	if resp.File == nil {
		return Doc{}, nil, fmt.Errorf("中转未返回文档元信息（标题 %q）", title)
	}
	return *resp.File, []byte(resp.Content), nil
}

// PushMarkdown 覆盖写回文档内容。
func (c *RelayClient) PushMarkdown(ctx context.Context, title string, content []byte) (Doc, error) {
	resp, err := c.do(ctx, relayRequest{Action: "push", Title: title, Content: string(content)})
	if err != nil {
		return Doc{}, err
	}
	if resp.File == nil {
		return Doc{}, fmt.Errorf("中转未返回写入后的文档元信息（标题 %q）", title)
	}
	return *resp.File, nil
}

// do 发送一次中转请求并解析响应。
// 所有错误信息都经过 sanitize，确保 token 不会随错误文本泄露到日志或终端。
func (c *RelayClient) do(ctx context.Context, req relayRequest) (*relayResponse, error) {
	req.Token = c.token
	body, err := json.Marshal(req)
	if err != nil {
		return nil, c.sanitize(fmt.Errorf("构造中转请求失败: %w", err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, c.sanitize(fmt.Errorf("构造中转请求失败: %w", err))
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, c.sanitize(fmt.Errorf("请求中转失败: %w", err))
	}
	defer resp.Body.Close()

	data, err := readAllLimited(resp.Body)
	if err != nil {
		return nil, c.sanitize(fmt.Errorf("读取中转响应失败: %w", err))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, c.sanitize(statusError(resp))
	}

	var out relayResponse
	if err := json.Unmarshal(data, &out); err != nil {
		// 常见原因是 endpoint 需要登录，返回了 HTML 登录页而不是 JSON。
		return nil, c.sanitize(fmt.Errorf("中转响应不是 JSON（Content-Type: %s），通常说明 endpoint 未授权或未部署为「任何人可访问」",
			headerOrUnknown(resp.Header, "Content-Type")))
	}
	if !out.OK {
		return nil, c.sanitize(relayFailure(out))
	}
	return &out, nil
}

// relayFailure 把 {ok:false,error,detail} 收敛成一条错误。
// 明确区分「文档不存在」与其他失败，便于 app 层给出不同提示。
// 真实中转会把错误码放在 detail（如 doc_not_found），所以两个字段都要看，
// 且不区分大小写。
func relayFailure(out relayResponse) error {
	msg := strings.TrimSpace(out.Error)
	detail := strings.TrimSpace(out.Detail)
	if msg == "" {
		msg = "中转返回 ok=false 但未给出原因"
	}
	if detail != "" {
		msg = msg + "（" + detail + "）"
	}
	if isNotFound(out.Error) || isNotFound(out.Detail) {
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	}
	return errors.New(msg)
}

// isNotFound 识别中转侧「文档不存在」的各种写法。
func isNotFound(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return false
	}
	for _, marker := range []string{"doc_not_found", "not found", "找不到", "不存在"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func headerOrUnknown(h http.Header, key string) string {
	if v := h.Get(key); v != "" {
		return v
	}
	return "未知"
}

// sanitize 兜底屏蔽 token：即使中转把 token 回显在 error/detail 里，
// 或底层网络错误带上了完整 URL，也不会写进终端与日志。
// 返回的包装类型保留 Unwrap，让 errors.Is(ErrNotFound) 仍然有效。
func (c *RelayClient) sanitize(err error) error {
	if err == nil {
		return nil
	}
	if c.token == "" && c.endpoint == "" {
		return err
	}
	return &sanitizedError{err: err, token: c.token, endpoint: c.endpoint}
}

type sanitizedError struct {
	err      error
	token    string
	endpoint string
}

func (e *sanitizedError) Error() string {
	msg := e.err.Error()
	if e.token != "" {
		msg = strings.ReplaceAll(msg, e.token, "[redacted]")
	}
	if e.endpoint != "" {
		// endpoint 可能是带 query 的私有部署地址，同样不落日志。
		msg = strings.ReplaceAll(msg, e.endpoint, "[endpoint]")
	}
	return msg
}

func (e *sanitizedError) Unwrap() error { return e.err }
