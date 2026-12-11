package driveclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef"

// relayRecorder 记录收到的请求，便于断言「POST 一次 + 跟随 302 的 GET 一次」。
type relayRecorder struct {
	mu       sync.Mutex
	methods  []string
	paths    []string
	payloads []relayRequest
}

func (r *relayRecorder) record(req *http.Request, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.methods = append(r.methods, req.Method)
	r.paths = append(r.paths, req.URL.Path)
	if len(body) > 0 {
		var payload relayRequest
		if err := json.Unmarshal(body, &payload); err == nil {
			r.payloads = append(r.payloads, payload)
		}
	}
}

func (r *relayRecorder) summary() (methods, paths []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.methods...), append([]string(nil), r.paths...)
}

func (r *relayRecorder) payload() relayRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.payloads) == 0 {
		return relayRequest{}
	}
	return r.payloads[0]
}

// newRelayServer 模拟 Apps Script：POST /exec 回 302，跳转目标 GET 返回给定 body。
// 这是真实链路的关键特征：Go 默认跟随 302 并把请求降级为 GET。
func newRelayServer(t *testing.T, status int, contentType, body string) (*httptest.Server, *relayRecorder) {
	t.Helper()
	rec := &relayRecorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("/exec", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rec.record(r, raw)
		http.Redirect(w, r, "/result/token-xyz", http.StatusFound)
	})
	mux.HandleFunc("/result/token-xyz", func(w http.ResponseWriter, r *http.Request) {
		rec.record(r, nil)
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, rec
}

// newDirectServer 不返回 302 的简单中转，用于错误路径测试。
func newDirectServer(t *testing.T, status int, contentType, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("请求 Content-Type = %q, 期望 application/json", ct)
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testClient(endpoint string) *RelayClient {
	return NewRelayClient(Config{Endpoint: endpoint, Token: testToken})
}

func TestListMemoryDocsFollowsAppsScriptRedirect(t *testing.T) {
	body := `{"ok":true,"files":[{"id":"f1","name":"[MEM][demo][global] PROFILE","modifiedTime":"2026-12-10T09:00:00Z"}]}`
	srv, rec := newRelayServer(t, http.StatusOK, "application/json; charset=UTF-8", body)

	docs, err := testClient(srv.URL + "/exec").ListMemoryDocs(context.Background())
	if err != nil {
		t.Fatalf("ListMemoryDocs 失败: %v", err)
	}
	if len(docs) != 1 || docs[0].ID != "f1" || docs[0].Name != "[MEM][demo][global] PROFILE" {
		t.Fatalf("解析结果不符: %+v", docs)
	}
	if docs[0].ModifiedTime != "2026-12-10T09:00:00Z" {
		t.Fatalf("modifiedTime = %q", docs[0].ModifiedTime)
	}

	methods, paths := rec.summary()
	if len(methods) != 2 || methods[0] != http.MethodPost || methods[1] != http.MethodGet {
		t.Fatalf("跳转链路应为 POST -> GET, 实际 %v", methods)
	}
	if paths[0] != "/exec" {
		t.Fatalf("首个请求路径 = %q", paths[0])
	}
	if got := rec.payload(); got.Action != "ls" || got.Token != testToken {
		t.Fatalf("请求体不符: action=%q token=%q", got.Action, got.Token)
	}
}

func TestPullMarkdownOverRedirect(t *testing.T) {
	body := `{"ok":true,"file":{"id":"f1","name":"[MEM][demo][handoff] BOARD","modifiedTime":"2026-12-10T09:00:00Z"},"content":"# BOARD\n\n- revision: 5\n"}`
	srv, rec := newRelayServer(t, http.StatusOK, "application/json", body)

	doc, content, err := testClient(srv.URL+"/exec").PullMarkdown(context.Background(), "[MEM][demo][handoff] BOARD")
	if err != nil {
		t.Fatalf("PullMarkdown 失败: %v", err)
	}
	if doc.ID != "f1" || doc.Name != "[MEM][demo][handoff] BOARD" {
		t.Fatalf("元信息不符: %+v", doc)
	}
	if string(content) != "# BOARD\n\n- revision: 5\n" {
		t.Fatalf("内容不符: %q", content)
	}
	if got := rec.payload(); got.Action != "pull" || got.Title != "[MEM][demo][handoff] BOARD" {
		t.Fatalf("请求体不符: %+v", got)
	}
	// 跳转后的 GET 不应带 body，否则 Apps Script 会报错。
	methods, _ := rec.summary()
	if len(methods) != 2 {
		t.Fatalf("期望 2 次请求（POST + 跟随跳转的 GET），实际 %v", methods)
	}
}

func TestPushMarkdownOverRedirect(t *testing.T) {
	body := `{"ok":true,"file":{"id":"f1","name":"[MEM][demo][global] PROFILE","modifiedTime":"2026-12-11T04:20:00Z"}}`
	srv, rec := newRelayServer(t, http.StatusOK, "application/json", body)

	doc, err := testClient(srv.URL+"/exec").PushMarkdown(context.Background(), "[MEM][demo][global] PROFILE", []byte("# PROFILE\n"))
	if err != nil {
		t.Fatalf("PushMarkdown 失败: %v", err)
	}
	if doc.ID != "f1" || doc.ModifiedTime != "2026-12-11T04:20:00Z" {
		t.Fatalf("元信息不符: %+v", doc)
	}
	got := rec.payload()
	if got.Action != "push" || got.Content != "# PROFILE\n" || got.Title != "[MEM][demo][global] PROFILE" {
		t.Fatalf("请求体不符: %+v", got)
	}
}

func TestRelayOKFalseReturnsError(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json",
		`{"ok":false,"error":"document not found","detail":"title lookup returned 0"}`)

	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil {
		t.Fatal("ok=false 应报错")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应识别为 ErrNotFound: %v", err)
	}
	if !strings.Contains(err.Error(), "document not found") {
		t.Fatalf("应保留中转给出的原因: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayNotFoundDetailOnly(t *testing.T) {
	// 真实中转把错误码放在 detail：error 是泛化描述，detail 才是 doc_not_found。
	srv := newDirectServer(t, http.StatusOK, "application/json",
		`{"ok":false,"error":"lookup failed","detail":"DOC_NOT_FOUND"}`)

	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil {
		t.Fatal("ok=false 应报错")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("detail 里的 doc_not_found 应映射为 ErrNotFound: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayNotFoundChinese(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json",
		`{"ok":false,"error":"操作失败","detail":"目标文档不存在"}`)
	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil || !errors.Is(err, ErrNotFound) {
		t.Fatalf("中文「不存在」应映射为 ErrNotFound: %v", err)
	}
}

func TestRelayGenericErrorIsNotNotFound(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json",
		`{"ok":false,"error":"unauthorized","detail":"invalid token"}`)
	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil {
		t.Fatal("应报错")
	}
	if errors.Is(err, ErrNotFound) {
		t.Fatalf("普通错误不应被识别成 ErrNotFound: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayTimeoutIs45s(t *testing.T) {
	if requestTimeout != 45*time.Second {
		t.Fatalf("requestTimeout = %v, 期望 45s", requestTimeout)
	}
	c := testClient("https://x.example.com/exec")
	if c.http.Timeout != 45*time.Second {
		t.Fatalf("http.Client.Timeout = %v, 期望 45s", c.http.Timeout)
	}
}

func TestRelayOKFalseKeepsDetail(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json",
		`{"ok":false,"error":"权限不足","detail":"DriveApp 需要授权"}`)
	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil {
		t.Fatal("ok=false 应报错")
	}
	if !strings.Contains(err.Error(), "权限不足") || !strings.Contains(err.Error(), "DriveApp 需要授权") {
		t.Fatalf("缺少错误与详情: %v", err)
	}
}

func TestRelayNonOKStatus(t *testing.T) {
	srv := newDirectServer(t, http.StatusInternalServerError, "text/plain", "boom")
	_, err := testClient(srv.URL).ListMemoryDocs(context.Background())
	if err == nil {
		t.Fatal("非 200 应报错")
	}
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("错误信息应包含状态码: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayHTMLResponse(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "text/html; charset=utf-8", "<html><body>Sign in</body></html>")
	_, err := testClient(srv.URL).ListMemoryDocs(context.Background())
	if err == nil {
		t.Fatal("HTML 响应应报错")
	}
	if !strings.Contains(err.Error(), "不是 JSON") {
		t.Fatalf("错误信息应说明非 JSON: %v", err)
	}
	if !strings.Contains(err.Error(), "text/html") {
		t.Fatalf("错误信息应包含 Content-Type: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayDoesNotLeakTokenEchoedByServer(t *testing.T) {
	// 中转或中间层把请求内容回显到错误里时，本地必须打码。
	srv := newDirectServer(t, http.StatusOK, "application/json",
		fmt.Sprintf(`{"ok":false,"error":"bad token %s"}`, testToken))
	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil {
		t.Fatal("应报错")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("错误信息泄露了 token: %v", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("应显式标记被打码的位置: %v", err)
	}
}

func TestRelayNetworkErrorDoesNotLeakToken(t *testing.T) {
	// 端口 1 不可达，确保网络错误文本里也不会出现 token。
	c := testClient("http://127.0.0.1:1/exec")
	_, err := c.ListMemoryDocs(context.Background())
	if err == nil {
		t.Fatal("不可达 endpoint 应报错")
	}
	if !strings.Contains(err.Error(), "请求中转失败") {
		t.Fatalf("错误信息不明确: %v", err)
	}
	assertNoToken(t, err)
}

func TestRelayMissingFileInResponse(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json", `{"ok":true}`)
	_, _, err := testClient(srv.URL).PullMarkdown(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "未返回文档元信息") {
		t.Fatalf("缺少 file 字段应报错: %v", err)
	}
}

func TestRelayListEmptyReturnsEmptySlice(t *testing.T) {
	srv := newDirectServer(t, http.StatusOK, "application/json", `{"ok":true}`)
	docs, err := testClient(srv.URL).ListMemoryDocs(context.Background())
	if err != nil {
		t.Fatalf("ListMemoryDocs 失败: %v", err)
	}
	if docs == nil {
		t.Fatalf("应为空切片而非 nil")
	}
	if len(docs) != 0 {
		t.Fatalf("期望 0 条, 实际 %d", len(docs))
	}
}

// assertNoToken 断言错误文本里没有 token 明文。
func assertNoToken(t *testing.T, err error) {
	t.Helper()
	msg := err.Error()
	if strings.Contains(msg, testToken) {
		t.Fatalf("错误信息泄露 token: %s", msg)
	}
	if strings.Contains(msg, "0123456789abcdef") {
		t.Fatalf("错误信息泄露 token 片段: %s", msg)
	}
}

func TestRelayOversizedResponseIsDistinctError(t *testing.T) {
	// 超过体积上限时必须报「过大」，不能被误诊成 endpoint 未授权。
	big := strings.Repeat("a", maxResponseBytes+16)
	srv := newDirectServer(t, http.StatusOK, "application/json", big)
	_, err := testClient(srv.URL).ListMemoryDocs(context.Background())
	if err == nil {
		t.Fatal("超限响应应报错")
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Fatalf("错误信息应说明超过体积上限: %v", err)
	}
	if strings.Contains(err.Error(), "不是 JSON") {
		t.Fatalf("不应误诊为 JSON 解析失败: %v", err)
	}
	assertNoToken(t, err)
}
