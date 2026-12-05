package plugin

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

const (
	cmdHelperEnv  = "PLUGIN_CMD_TEST_HELPER"
	cmdHelperMode = "PLUGIN_CMD_TEST_MODE"
)

// lineCollector 并发安全地收集回调行。
// RunCommand 的 stdout / stderr 由两个 goroutine 同时回调，直接 append 到切片会丢行。
type lineCollector struct {
	mu    sync.Mutex
	lines []string
}

func (c *lineCollector) add(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lines = append(c.lines, line)
}

func (c *lineCollector) joined() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.lines, "\n")
}

// TestCmdHelperProcess 作为被测命令的子进程：仅当环境变量置位时生效。
//
// RunCommand 直接 exec 命令、不经过 shell，因此这里拿测试二进制自己当「外部命令」：
// 跨平台、不依赖 echo 之类的系统工具，也能精确控制退出码与 stdout / stderr 内容。
func TestCmdHelperProcess(t *testing.T) {
	if os.Getenv(cmdHelperEnv) != "1" {
		return
	}

	switch os.Getenv(cmdHelperMode) {
	case "fail":
		fmt.Println("stdout-before-fail")
		fmt.Fprintln(os.Stderr, "boom-stderr")
		os.Exit(3)
	case "sleep":
		time.Sleep(5 * time.Second)
	}

	fmt.Println("stdout-first")
	fmt.Fprintln(os.Stderr, "stderr-second")
	fmt.Println("stdout-third")
	os.Exit(0)
}

// runHelper 以测试二进制为命令执行 TestCmdHelperProcess，mode 通过环境变量传给子进程
func runHelper(t *testing.T, mode string, timeout time.Duration, logf func(string)) (string, error) {
	t.Helper()

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("获取测试二进制路径失败: %v", err)
	}
	t.Setenv(cmdHelperEnv, "1")
	t.Setenv(cmdHelperMode, mode)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return RunCommand(ctx, t.TempDir(), exe, []string{"-test.run=^TestCmdHelperProcess$"}, logf)
}

// TestRunCommandCapture 验证 logf 为空时一次性捕获 stdout + stderr 合并后的全部输出
func TestRunCommandCapture(t *testing.T) {
	out, err := runHelper(t, "ok", 30*time.Second, nil)
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	for _, want := range []string{"stdout-first", "stderr-second", "stdout-third"} {
		if !strings.Contains(out, want) {
			t.Errorf("捕获输出缺少 %q，实际: %q", want, out)
		}
	}
}

// TestRunCommandCaptureFailed 验证捕获模式下命令失败：返回输出、错误里带命令与输出尾部
func TestRunCommandCaptureFailed(t *testing.T) {
	out, err := runHelper(t, "fail", 30*time.Second, nil)
	if err == nil {
		t.Fatal("命令退出码非 0 时应返回错误")
	}
	if !strings.Contains(err.Error(), "执行失败") {
		t.Errorf("错误缺少「执行失败」: %v", err)
	}
	if !strings.Contains(err.Error(), "boom-stderr") {
		t.Errorf("错误未附带输出尾部: %v", err)
	}
	if !strings.Contains(out, "stdout-before-fail") {
		t.Errorf("失败时仍应返回已捕获的输出，实际: %q", out)
	}
}

// TestRunCommandStream 验证 logf 非空时 stdout / stderr 逐行回调，返回值仍是输出尾部
func TestRunCommandStream(t *testing.T) {
	var lines lineCollector
	out, err := runHelper(t, "ok", 30*time.Second, lines.add)
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	got := lines.joined()
	for _, want := range []string{"stdout-first", "stderr-second", "stdout-third"} {
		if !strings.Contains(got, want) {
			t.Errorf("回调缺少 %q，实际: %q", want, got)
		}
		if !strings.Contains(out, want) {
			t.Errorf("返回值缺少尾部行 %q，实际: %q", want, out)
		}
	}
}

// TestRunCommandStreamFailed 验证流式模式下失败：回调已收到 stderr 行，错误里带尾部
func TestRunCommandStreamFailed(t *testing.T) {
	var lines lineCollector
	out, err := runHelper(t, "fail", 30*time.Second, lines.add)
	if err == nil {
		t.Fatal("命令退出码非 0 时应返回错误")
	}
	if !strings.Contains(err.Error(), "boom-stderr") {
		t.Errorf("错误未附带输出尾部: %v", err)
	}
	if out == "" {
		t.Error("失败时仍应返回输出尾部")
	}
	got := lines.joined()
	if !strings.Contains(got, "boom-stderr") || !strings.Contains(got, "stdout-before-fail") {
		t.Errorf("回调未收到失败前的输出，实际: %q", got)
	}
}

// TestRunCommandStartFailed 验证命令不存在时两种模式的错误语义：捕获模式报执行失败，流式模式报启动失败
func TestRunCommandStartFailed(t *testing.T) {
	const missing = "definitely-not-exists-aigo-cmd"
	ctx := context.Background()

	if _, err := RunCommand(ctx, t.TempDir(), missing, nil, nil); err == nil || !strings.Contains(err.Error(), "执行失败") {
		t.Errorf("捕获模式应报执行失败，实际: %v", err)
	}
	if _, err := RunCommand(ctx, t.TempDir(), missing, nil, func(string) {}); err == nil || !strings.Contains(err.Error(), "启动命令") {
		t.Errorf("流式模式应报启动失败，实际: %v", err)
	}
}

// TestRunCommandTimeout 验证超时会终止命令并返回错误
func TestRunCommandTimeout(t *testing.T) {
	if _, err := runHelper(t, "sleep", 200*time.Millisecond, nil); err == nil {
		t.Fatal("超时应返回错误")
	}
}

// TestScanOutput 验证逐行读取：去掉行尾 \r，跳过空行，保留行内空格
func TestScanOutput(t *testing.T) {
	var lines []string
	if err := scanOutput(strings.NewReader("a\r\n\r\n b \nc\n"), func(line string) {
		lines = append(lines, line)
	}); err != nil {
		t.Fatalf("scanOutput 失败: %v", err)
	}
	want := []string{"a", " b ", "c"}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("scanOutput = %q, want %q", lines, want)
	}
}

// TestOutputTail 验证尾部只保留最近 tailLines 行，单行超长时按字符数截断并加省略号
func TestOutputTail(t *testing.T) {
	tail := &outputTail{}
	for i := 1; i <= tailLines+5; i++ {
		tail.add(fmt.Sprintf("line-%d", i))
	}
	kept := strings.Split(tail.String(), "\n")
	if len(kept) != tailLines {
		t.Fatalf("应保留 %d 行，实际 %d 行", tailLines, len(kept))
	}
	if kept[0] != "line-6" {
		t.Errorf("应丢弃最早的 5 行，首行为 %q", kept[0])
	}

	long := &outputTail{}
	long.add(strings.Repeat("汉", tailLineRune+50))
	line := long.String()
	if !strings.HasSuffix(line, "…") {
		t.Errorf("超长行应以省略号结尾: %q", line)
	}
	if n := utf8.RuneCountInString(line); n != tailLineRune+1 {
		t.Errorf("超长行应截断为 %d 个字符（含省略号），实际 %d", tailLineRune+1, n)
	}
}

// TestOutputSuffix 验证输出尾部的拼接形式
func TestOutputSuffix(t *testing.T) {
	if got := outputSuffix(""); got != "" {
		t.Errorf("空输出不应拼后缀，实际 %q", got)
	}
	if got := outputSuffix("boom"); got != ": boom" {
		t.Errorf("outputSuffix = %q, want %q", got, ": boom")
	}
}

// TestWebRemoveNoDepsSkipsPnpm 验证没有可移除依赖时不会执行 pnpm，也不产生日志
func TestWebRemoveNoDepsSkipsPnpm(t *testing.T) {
	var lines []string
	out, err := WebRemove("nonexistent_uid_for_test", nil, nil, nil, func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatalf("无依赖时不应报错: %v", err)
	}
	if out != "" || len(lines) != 0 {
		t.Errorf("无依赖时不应有输出或日志，out=%q lines=%v", out, lines)
	}
}

// TestGoModTidyLogsCommand 验证 go mod tidy 的命令行会先写进日志回调（在空的临时模块里跑，不触碰本仓库）
func TestGoModTidyLogsCommand(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("当前环境没有 go 可执行文件")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/plugin-tidy-test\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatalf("写入 go.mod 失败: %v", err)
	}
	t.Chdir(dir)

	var lines []string
	if _, err := GoModTidy(func(line string) { lines = append(lines, line) }); err != nil {
		t.Fatalf("GoModTidy 失败: %v", err)
	}
	if len(lines) == 0 || lines[0] != "$ go mod tidy" {
		t.Errorf("首行日志应为命令本身，实际: %q", lines)
	}
}
