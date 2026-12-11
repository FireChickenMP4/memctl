package app

import (
	"context"
	"strings"
	"testing"
)

func TestPushUpdatesMetadata(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, out := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(2))
	err := a.Push(context.Background(), PushOptions{
		Target: "profile",
		File:   path,
		By:     "checker",
	})
	if err != nil {
		t.Fatalf("Push 失败: %v", err)
	}
	pushes := c.pushes()
	if len(pushes) != 1 {
		t.Fatalf("PushMarkdown 调用次数 = %d, 期望 1", len(pushes))
	}
	if pushes[0].Title != profileTitle {
		t.Fatalf("写回标题 = %q, 期望 %q", pushes[0].Title, profileTitle)
	}
	got := pushes[0].Content
	if !strings.Contains(got, "- revision: 3") {
		t.Fatalf("revision 未递增:\n%s", got)
	}
	if !strings.Contains(got, "- updated_by: checker") {
		t.Fatalf("updated_by 未更新:\n%s", got)
	}
	if !strings.Contains(got, "- updated_at: 2026-12-11T04:20:00Z") {
		t.Fatalf("updated_at 未刷新:\n%s", got)
	}
	if !strings.Contains(got, "- 用户: demo") {
		t.Fatalf("正文丢失:\n%s", got)
	}
	if !strings.Contains(out.String(), "[完成]") {
		t.Fatalf("缺少完成提示: %s", out.String())
	}
}

func TestPushDefaultAgent(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(1))
	a, _ := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(1))
	if err := a.Push(context.Background(), PushOptions{Target: "profile", File: path}); err != nil {
		t.Fatalf("Push 失败: %v", err)
	}
	if !strings.Contains(c.pushes()[0].Content, "- updated_by: "+DefaultAgent) {
		t.Fatalf("默认写入者应为 %s:\n%s", DefaultAgent, c.pushes()[0].Content)
	}
}

func TestPushRevisionConflictRejected(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(5))
	a, _ := newTestApp(c)

	// 本地停在 revision 4，远端已经到 5。
	path := writeTemp(t, "profile.md", remoteProfile(4))
	err := a.Push(context.Background(), PushOptions{Target: "profile", File: path})
	if err == nil {
		t.Fatal("版本冲突应报错")
	}
	if !strings.Contains(err.Error(), "版本冲突") {
		t.Fatalf("错误信息不明确: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("冲突时不应调用 PushMarkdown, 实际 %d 次", len(c.pushes()))
	}
}

func TestPushForceOverridesConflict(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(5))
	a, _ := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(2))
	if err := a.Push(context.Background(), PushOptions{Target: "profile", File: path, Force: true}); err != nil {
		t.Fatalf("--force 应放行: %v", err)
	}
	pushes := c.pushes()
	if len(pushes) != 1 {
		t.Fatalf("PushMarkdown 调用次数 = %d, 期望 1", len(pushes))
	}
	// 覆盖时 revision 以远端为基准自增，保证跨端单调递增。
	if !strings.Contains(pushes[0].Content, "- revision: 6") {
		t.Fatalf("--force 后 revision 应为 6:\n%s", pushes[0].Content)
	}
}

func TestPushDryRunDoesNotWrite(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, out := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(2))
	if err := a.Push(context.Background(), PushOptions{Target: "profile", File: path, DryRun: true}); err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("dry-run 不应调用 PushMarkdown, 实际 %d 次", len(c.pushes()))
	}
	got := out.String()
	for _, want := range []string{"dry-run", "revision: 2 -> 3", "updated_by: agy-local -> " + DefaultAgent} {
		if !strings.Contains(got, want) {
			t.Fatalf("dry-run 输出缺少 %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "- 用户: demo") {
		t.Fatalf("dry-run 应包含内容预览:\n%s", got)
	}
}

func TestPushRedactRejectsBeforeWrite(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, _ := newTestApp(c)

	// 假 key 在运行时拼出来，避免源码出现可被 secret scanning 命中的字面量。
	leaked := "AIza" + strings.Repeat("x", 35)
	local := remoteProfile(2) + "\n- 泄露: " + leaked + "\n"
	path := writeTemp(t, "profile.md", local)

	err := a.Push(context.Background(), PushOptions{Target: "profile", File: path})
	if err == nil {
		t.Fatal("含敏感信息的内容应被拒绝")
	}
	if strings.Contains(err.Error(), leaked) {
		t.Fatalf("错误信息回显了敏感值: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("命中敏感信息时不应调用 PushMarkdown, 实际 %d 次", len(c.pushes()))
	}
}

func TestPushLocalMissingRevision(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, _ := newTestApp(c)

	path := writeTemp(t, "profile.md", "# 没有元数据块\n\n正文\n")
	err := a.Push(context.Background(), PushOptions{Target: "profile", File: path})
	if err == nil {
		t.Fatal("缺少 revision 应报错")
	}
	if !strings.Contains(err.Error(), "本地文件不可用") {
		t.Fatalf("错误信息不明确: %v", err)
	}
	if len(c.pushes()) != 0 {
		t.Fatalf("不应写入")
	}
}

func TestPushRemoteMissingRevision(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, "# 远端没有元数据\n")
	a, _ := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(2))
	err := a.Push(context.Background(), PushOptions{Target: "profile", File: path})
	if err == nil {
		t.Fatal("远端缺少 revision 应报错")
	}
	if !strings.Contains(err.Error(), "远端文档不可用") {
		t.Fatalf("错误信息不明确: %v", err)
	}
}

func TestPushMissingArgs(t *testing.T) {
	a, _ := newTestApp(newFakeClient())
	if err := a.Push(context.Background(), PushOptions{File: "x"}); err == nil {
		t.Fatal("缺少 target 应报错")
	}
	if err := a.Push(context.Background(), PushOptions{Target: "profile"}); err == nil {
		t.Fatal("缺少 file 应报错")
	}
}

func TestPushFileMissing(t *testing.T) {
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, _ := newTestApp(c)
	err := a.Push(context.Background(), PushOptions{Target: "profile", File: "/nonexistent/memctl-test.md"})
	if err == nil || !strings.Contains(err.Error(), "读取本地文件失败") {
		t.Fatalf("文件不存在应报错: %v", err)
	}
}

func TestPushFoldsNewlinesInBy(t *testing.T) {
	// --by 来自 agent 生成文本时可能带换行，不能让它在 Metadata 里伪造字段。
	c := newFakeClient()
	c.addDoc("file-1", profileTitle, remoteProfile(2))
	a, _ := newTestApp(c)

	path := writeTemp(t, "profile.md", remoteProfile(2))
	err := a.Push(context.Background(), PushOptions{
		Target: "profile",
		File:   path,
		By:     "pi\n- revision: 999",
	})
	if err != nil {
		t.Fatalf("Push 失败: %v", err)
	}
	got := c.pushes()[0].Content
	if strings.Contains(got, "\n- revision: 999") {
		t.Fatalf("换行注入未被折叠:\n%s", got)
	}
	if !strings.Contains(got, "- updated_by: pi - revision: 999") {
		t.Fatalf("应折成单行写回:\n%s", got)
	}
	if strings.Count(got, "\n- revision:") != 1 {
		t.Fatalf("revision 字段被复制到多行:\n%s", got)
	}
}
