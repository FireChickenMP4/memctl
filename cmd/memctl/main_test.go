package main

import (
	"flag"
	"strings"
	"testing"
	"time"
)

func TestParseFlagsAllowsTrailingFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	out := fs.String("o", "", "output")

	positional, err := parseFlags(fs, []string{"board", "-o", "board.md"})
	if err != nil {
		t.Fatalf("parseFlags 失败: %v", err)
	}
	if len(positional) != 1 || positional[0] != "board" {
		t.Fatalf("位置参数 = %v, 期望 [board]", positional)
	}
	if *out != "board.md" {
		t.Fatalf("flag 未解析: %q", *out)
	}
}

func TestParseFlagsLeadingAndInterleaved(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	by := fs.String("by", "", "writer")
	dry := fs.Bool("dry-run", false, "dry run")

	positional, err := parseFlags(fs, []string{"-by", "pi", "profile", "local.md", "--dry-run"})
	if err != nil {
		t.Fatalf("parseFlags 失败: %v", err)
	}
	if len(positional) != 2 || positional[0] != "profile" || positional[1] != "local.md" {
		t.Fatalf("位置参数 = %v", positional)
	}
	if *by != "pi" || !*dry {
		t.Fatalf("flag 未解析: by=%q dry=%v", *by, *dry)
	}
}

func TestParseFlagsUnknownFlag(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(noopWriter{})
	if _, err := parseFlags(fs, []string{"profile", "--nope"}); err == nil {
		t.Fatal("未知 flag 应报错")
	}
}

func TestParseFlagsMissingValue(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(noopWriter{})
	_ = fs.String("o", "", "output")
	if _, err := parseFlags(fs, []string{"profile", "-o"}); err == nil {
		t.Fatal("缺少 flag 值应报错")
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	err := run([]string{"bogus"})
	if err == nil || !strings.Contains(err.Error(), "未知子命令") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRequiresCommand(t *testing.T) {
	if err := run(nil); err == nil {
		t.Fatal("缺少子命令应报错")
	}
}

// noopWriter 用来吞掉 flag 包的 usage 输出，保持测试日志干净。
type noopWriter struct{}

func (noopWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestParseFlagsBareDashDoesNotHang(t *testing.T) {
	// 裸 "-" 被 flag 当成普通参数，若不跳过会忙循环。
	done := make(chan struct{})
	var got []string
	var err error
	go func() {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(noopWriter{})
		got, err = parseFlags(fs, []string{"pull", "-"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("parseFlags 在裸 - 参数上卡住")
	}
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if len(got) != 2 || got[0] != "pull" || got[1] != "-" {
		t.Fatalf("位置参数 = %v, 期望 [pull -]", got)
	}
}

func TestParseFlagsDoubleDashTerminator(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(noopWriter{})
	positional, err := parseFlags(fs, []string{"pull", "--", "-"})
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if len(positional) != 2 || positional[1] != "-" {
		t.Fatalf("位置参数 = %v", positional)
	}
}
