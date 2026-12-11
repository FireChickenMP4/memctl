package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FireChickenMP4/memctl/internal/driveclient"
)

// fixedNow 固定时钟，让 revision/updated_at 断言稳定。
var fixedNow = time.Date(2026, 12, 11, 4, 20, 0, 0, time.UTC)

// fakePush 记录一次 PushMarkdown 调用。
type fakePush struct {
	Title   string
	Content string
}

// fakeClient 是 driveclient.Client 的内存实现。
type fakeClient struct {
	mu       sync.Mutex
	docs     []driveclient.Doc // ls 返回的列表
	contents map[string]string // 标题 -> Markdown 内容

	pullTitles []string
	pushCalls  []fakePush

	listErr error
	pullErr error
	pushErr error
	missing map[string]bool // 标记哪些标题应返回 ErrNotFound
}

func newFakeClient() *fakeClient {
	return &fakeClient{
		contents: map[string]string{},
		missing:  map[string]bool{},
	}
}

// addDoc 注册一个文档。
func (f *fakeClient) addDoc(id, title, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.docs = append(f.docs, driveclient.Doc{ID: id, Name: title, ModifiedTime: "2026-12-10T09:00:00Z"})
	f.contents[title] = content
}

func (f *fakeClient) ListMemoryDocs(_ context.Context) ([]driveclient.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]driveclient.Doc, len(f.docs))
	copy(out, f.docs)
	return out, nil
}

func (f *fakeClient) PullMarkdown(_ context.Context, title string) (driveclient.Doc, []byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pullTitles = append(f.pullTitles, title)
	if f.pullErr != nil {
		return driveclient.Doc{}, nil, f.pullErr
	}
	if f.missing[title] {
		return driveclient.Doc{}, nil, fmt.Errorf("%w: %s", driveclient.ErrNotFound, title)
	}
	content, ok := f.contents[title]
	if !ok {
		return driveclient.Doc{}, nil, fmt.Errorf("%w: %s", driveclient.ErrNotFound, title)
	}
	return driveclient.Doc{ID: "id-" + title, Name: title, ModifiedTime: "2026-12-10T09:00:00Z"}, []byte(content), nil
}

func (f *fakeClient) PushMarkdown(_ context.Context, title string, content []byte) (driveclient.Doc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pushErr != nil {
		return driveclient.Doc{}, f.pushErr
	}
	f.pushCalls = append(f.pushCalls, fakePush{Title: title, Content: string(content)})
	f.contents[title] = string(content)
	return driveclient.Doc{ID: "id-" + title, Name: title, ModifiedTime: "2026-12-11T04:20:00Z"}, nil
}

func (f *fakeClient) pushes() []fakePush {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePush(nil), f.pushCalls...)
}

func (f *fakeClient) pulls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.pullTitles...)
}

// testNamespace 是测试使用的命名空间，与默认值区分开以便断言配置真的生效。
const testNamespace = "demo"

// newTestApp 构造固定时钟、输出到缓冲区的 App。
func newTestApp(c driveclient.Client) (*App, *bytes.Buffer) {
	var buf bytes.Buffer
	a := New(c, &buf)
	a.Namespace = testNamespace
	a.Now = func() time.Time { return fixedNow }
	return a, &buf
}

// writeTemp 在临时目录写入本地 Markdown 文件。
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写临时文件失败: %v", err)
	}
	return path
}

const (
	profileTitle = "[MEM][demo][global] PROFILE"
	indexTitle   = "[MEM][demo][global] ACTIVE-INDEX"
	boardTitle   = "[MEM][demo][handoff] BOARD"
)

func remoteProfile(rev int) string {
	return fmt.Sprintf(`# [MEM][demo][global] PROFILE

Metadata:
- revision: %d
- updated_at: 2026-12-10T08:00:00Z
- updated_by: agy-local

## 身份

- 用户: demo
- 目标: 跨端记忆同步
`, rev)
}

func TestResolveTitle(t *testing.T) {
	cases := map[string]string{
		"profile":      profileTitle,
		"PROFILE":      profileTitle,
		" index ":      indexTitle,
		"board":        boardTitle,
		"custom-title": "custom-title",
		profileTitle:   profileTitle,
	}
	for in, want := range cases {
		if got := ResolveTitle(testNamespace, in); got != want {
			t.Fatalf("ResolveTitle(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestResolveTitleUsesNamespace(t *testing.T) {
	if got := ResolveTitle("", "profile"); got != "[MEM][ai][global] PROFILE" {
		t.Fatalf("空命名空间应回退默认值, 得到 %q", got)
	}
	if got := ResolveTitle("team-x", "board"); got != "[MEM][team-x][handoff] BOARD" {
		t.Fatalf("自定义命名空间未生效, 得到 %q", got)
	}
	if got := MemoryPrefix("team-x"); got != "[MEM][team-x]" {
		t.Fatalf("MemoryPrefix = %q", got)
	}
	if got := MemoryPrefix("  "); got != "[MEM][ai]" {
		t.Fatalf("空白命名空间应回退默认值, 得到 %q", got)
	}
}

func TestAliasFor(t *testing.T) {
	if got := AliasFor(testNamespace, boardTitle); got != "board" {
		t.Fatalf("AliasFor = %q, 期望 board", got)
	}
	if got := AliasFor(testNamespace, "unknown"); got != "" {
		t.Fatalf("AliasFor 未知标题应为空, 得到 %q", got)
	}
	// 别的命名空间的标题不应被识别成本空间的别名。
	if got := AliasFor(testNamespace, "[MEM][ai][handoff] BOARD"); got != "" {
		t.Fatalf("跨命名空间不应命中别名, 得到 %q", got)
	}
}

func TestLsUsesConfiguredNamespace(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", "[MEM][ai][global] PROFILE", remoteProfile(1))
	a, out := newTestApp(c) // namespace = demo
	if err := a.Ls(context.Background(), false); err != nil {
		t.Fatalf("Ls 失败: %v", err)
	}
	// 别名按当前命名空间生成，别的命名空间的文档只显示原始标题。
	if !strings.Contains(out.String(), "\t[MEM][ai][global] PROFILE\t") {
		t.Fatalf("其他命名空间文档应原样显示: %s", out.String())
	}
}

func TestLsHidesIDByDefault(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(1))
	c.addDoc("file-2", boardTitle, "# board\n")
	a, out := newTestApp(c)

	if err := a.Ls(context.Background(), false); err != nil {
		t.Fatalf("Ls 失败: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "profile") || !strings.Contains(got, "board") {
		t.Fatalf("别名缺失: %s", got)
	}
	if strings.Contains(got, "file-1") || strings.Contains(got, "file-2") {
		t.Fatalf("默认输出不应包含 id: %s", got)
	}
	if !strings.Contains(got, "2026-12-10T09:00:00Z") {
		t.Fatalf("修改时间缺失: %s", got)
	}
}

func TestLsVerboseShowsID(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(1))
	a, out := newTestApp(c)

	if err := a.Ls(context.Background(), true); err != nil {
		t.Fatalf("Ls 失败: %v", err)
	}
	if !strings.Contains(out.String(), "file-1") {
		t.Fatalf("--verbose 应输出 id: %s", out.String())
	}
}

func TestLsEmpty(t *testing.T) {
	a, out := newTestApp(newFakeClient())
	if err := a.Ls(context.Background(), false); err != nil {
		t.Fatalf("Ls 失败: %v", err)
	}
	if !strings.Contains(out.String(), "[完成]") {
		t.Fatalf("空列表应有提示: %s", out.String())
	}
}

func TestPullAliasToStdout(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(3))
	a, out := newTestApp(c)

	if err := a.Pull(context.Background(), PullOptions{Target: "profile"}); err != nil {
		t.Fatalf("Pull 失败: %v", err)
	}
	if out.String() != remoteProfile(3) {
		t.Fatalf("stdout 内容与远端不一致:\n%s", out.String())
	}
	if pulls := c.pulls(); len(pulls) != 1 || pulls[0] != profileTitle {
		t.Fatalf("别名未解析为真实标题: %v", pulls)
	}
}

func TestPullWritesFileAtomically(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-2", indexTitle, "# index\n\n- revision: 1\n")
	a, out := newTestApp(c)

	path := filepath.Join(t.TempDir(), "index.md")
	if err := a.Pull(context.Background(), PullOptions{Target: "index", OutPath: path}); err != nil {
		t.Fatalf("Pull 失败: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取输出文件失败: %v", err)
	}
	if string(data) != "# index\n\n- revision: 1\n" {
		t.Fatalf("文件内容不符: %s", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat 失败: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("输出文件权限 = %04o, 期望 0600", perm)
	}
	if !strings.Contains(out.String(), "[完成]") {
		t.Fatalf("缺少完成提示: %s", out.String())
	}
	// 临时文件不应残留。
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("读取目录失败: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("目录内存在残留文件: %v", entries)
	}
}

func TestPullUnknownTitleFallsThrough(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-9", "精确标题", "body\n")
	a, _ := newTestApp(c)
	if err := a.Pull(context.Background(), PullOptions{Target: "精确标题"}); err != nil {
		t.Fatalf("Pull 失败: %v", err)
	}
	if pulls := c.pulls(); pulls[0] != "精确标题" {
		t.Fatalf("非别名应按精确标题查找, 得到 %q", pulls[0])
	}
}

func TestPullMissingTarget(t *testing.T) {
	a, _ := newTestApp(newFakeClient())
	if err := a.Pull(context.Background(), PullOptions{}); err == nil {
		t.Fatal("缺少 target 应报错")
	}
}

func TestPullNotFoundSurfacesSentinel(t *testing.T) {
	a, _ := newTestApp(newFakeClient())
	err := a.Pull(context.Background(), PullOptions{Target: "profile"})
	if err == nil {
		t.Fatal("不存在文档应报错")
	}
	if !strings.Contains(err.Error(), "文档不存在") {
		t.Fatalf("应保留 ErrNotFound 语义: %v", err)
	}
}
