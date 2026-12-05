package airx

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// stubAir 用假实现替换 air 探测与进程挂起/恢复，避免测试真的挂起 air。
// 返回的切片记录被挂起 / 恢复的 PID。
func stubAir(t *testing.T, pid int, ok bool) (paused, resumed *[]int) {
	t.Helper()
	oldPID, oldPause, oldResume := airPID, pauseProc, resumeProc
	t.Cleanup(func() { airPID, pauseProc, resumeProc = oldPID, oldPause, oldResume })

	p, r := []int{}, []int{}
	airPID = func() (int, bool) { return pid, ok }
	pauseProc = func(pid int) { p = append(p, pid) }
	resumeProc = func(pid int) { r = append(r, pid) }
	return &p, &r
}

// captureStdout 捕获 fn 执行期间写入 os.Stdout 的内容
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = old
	if err := w.Close(); err != nil {
		t.Fatalf("关闭管道写入端失败: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("读取管道失败: %v", err)
	}
	_ = r.Close()
	return string(out)
}

// assertLogLine 断言输出恰好是一行带 [HH:MM:SS] 前缀的日志
func assertLogLine(t *testing.T, out, msg string) {
	t.Helper()
	re := regexp.MustCompile(`^\[\d{2}:\d{2}:\d{2}\] ` + regexp.QuoteMeta(msg) + "\n$")
	if !re.MatchString(out) {
		t.Fatalf("日志格式不符，期望匹配 %s，实际 %q", re, out)
	}
}

func TestPause(t *testing.T) {
	paused, _ := stubAir(t, 0, false)
	out := captureStdout(t, func() { Pause("CRUD") })
	if len(*paused) != 0 {
		t.Fatalf("未探测到 air 时不应挂起进程，实际挂起 %v", *paused)
	}
	if out != "" {
		t.Fatalf("未探测到 air 时不应输出日志，实际 %q", out)
	}

	paused, _ = stubAir(t, 4321, true)
	out = captureStdout(t, func() { Pause("CRUD") })
	if len(*paused) != 1 || (*paused)[0] != 4321 {
		t.Fatalf("应挂起 air(4321)，实际 %v", *paused)
	}
	assertLogLine(t, out, "air hot reload paused, requested by: CRUD")
}

func TestResume(t *testing.T) {
	_, resumed := stubAir(t, 0, false)
	out := captureStdout(t, func() { Resume("CRUD") })
	if len(*resumed) != 0 {
		t.Fatalf("未探测到 air 时不应恢复进程，实际恢复 %v", *resumed)
	}
	if out != "" {
		t.Fatalf("未探测到 air 时不应输出日志，实际 %q", out)
	}

	_, resumed = stubAir(t, 4321, true)
	out = captureStdout(t, func() { Resume("CRUD") })
	if len(*resumed) != 1 || (*resumed)[0] != 4321 {
		t.Fatalf("应恢复 air(4321)，实际 %v", *resumed)
	}
	assertLogLine(t, out, "air hot reload resumed, requested by: CRUD")
}

// TestEnsureRebuildRewritesFile 在仓库根执行：文件内容零改动，只产生一次写入事件
func TestEnsureRebuildRewritesFile(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	path := filepath.Join("pkg", "airx", "air.go")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 air.go 失败: %v", err)
	}
	if err := EnsureRebuild(); err != nil {
		t.Fatalf("EnsureRebuild: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("回读 air.go 失败: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("EnsureRebuild 不应改变文件内容")
	}
}

// TestEnsureRebuildMissingFile 文件不存在（编译后的部署目录没有源码）时静默跳过
func TestEnsureRebuildMissingFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := EnsureRebuild(); err != nil {
		t.Fatalf("文件不存在时应返回 nil，实际 %v", err)
	}
}

// TestEnsureRebuildReadError 读取失败（用目录占位，等价于非 NotExist 错误）时返回错误
func TestEnsureRebuildReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pkg", "airx", "air.go"), 0o755); err != nil {
		t.Fatalf("准备目录失败: %v", err)
	}
	t.Chdir(dir)
	if err := EnsureRebuild(); err == nil {
		t.Fatal("读取 air.go 失败时应返回错误")
	}
}

// TestEnsureRebuildWriteError 只读文件导致写回失败时返回错误
func TestEnsureRebuildWriteError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pkg", "airx", "air.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("准备目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte("package airx\n"), 0o644); err != nil {
		t.Fatalf("写入占位文件失败: %v", err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Skipf("无法设置只读属性，跳过: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	// root 等特权用户仍可写只读文件，此时该用例没有意义
	if err := os.WriteFile(path, []byte("probe"), 0o644); err == nil {
		t.Skip("当前用户可覆盖只读文件，跳过写失败用例")
	}

	t.Chdir(dir)
	if err := EnsureRebuild(); err == nil {
		t.Fatal("写回失败时应返回错误")
	}
}

// newPrebuildModule 创建一个最小的可编译 Go 模块（cmd/main.go 无外部依赖）
func newPrebuildModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module prebuildprobe\n\ngo 1.27.0\n")
	writeTestFile(t, filepath.Join(dir, "cmd", "main.go"), "package main\n\nfunc main() {}\n")
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s 失败: %v", path, err)
	}
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录 %s 失败: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("目录 %s 应清空，实际残留 %v", dir, entries)
	}
}

// TestPrebuildDefaults 零值配置：tmp/ + ./cmd/main.go，不落盘日志，产物即时清理
func TestPrebuildDefaults(t *testing.T) {
	t.Chdir(newPrebuildModule(t))
	out, err := Prebuild(PrebuildOptions{})
	if err != nil {
		t.Fatalf("Prebuild: %v", err)
	}
	if out != "" {
		t.Fatalf("构建成功时不应有输出，实际 %q", out)
	}
	assertEmptyDir(t, "tmp")
	if _, err := os.Stat("logs"); !os.IsNotExist(err) {
		t.Fatalf("LogDir 为空时不应创建目录，实际 err=%v", err)
	}
}

// TestPrebuildWithLog 自定义产物目录与日志目录：日志留档、产物清理
func TestPrebuildWithLog(t *testing.T) {
	t.Chdir(newPrebuildModule(t))
	out, err := Prebuild(PrebuildOptions{Name: "demo", TmpDir: "build-out", LogDir: "logs"})
	if err != nil {
		t.Fatalf("Prebuild: %v", err)
	}
	if out != "" {
		t.Fatalf("构建成功时不应有输出，实际 %q", out)
	}
	assertEmptyDir(t, "build-out")

	logPath := filepath.Join("logs", "demo-build.log")
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("读取构建日志失败: %v", err)
	}
	for _, want := range []string{"go build -o", "demo-", "./cmd/main.go"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("日志缺少 %q: %s", want, log)
		}
	}
}

// TestPrebuildFailure 坏代码：返回编译输出、错误里带输出、日志照常留档、产物清理
func TestPrebuildFailure(t *testing.T) {
	dir := newPrebuildModule(t)
	writeTestFile(t, filepath.Join(dir, "cmd", "main.go"), "package main\n\nfunc main() { undefinedFunc() }\n")
	t.Chdir(dir)

	out, err := Prebuild(PrebuildOptions{Name: "bad", LogDir: "logs"})
	if err == nil {
		t.Fatal("坏代码应返回错误")
	}
	if !strings.Contains(err.Error(), "go build 失败") {
		t.Fatalf("错误信息应包含 go build 失败，实际 %v", err)
	}
	if !strings.Contains(out, "undefined") {
		t.Fatalf("应返回编译器输出，实际 %q", out)
	}
	log, readErr := os.ReadFile(filepath.Join("logs", "bad-build.log"))
	if readErr != nil {
		t.Fatalf("读取构建日志失败: %v", readErr)
	}
	if !strings.Contains(string(log), "undefined") {
		t.Fatalf("日志应包含编译器输出，实际 %s", log)
	}
	assertEmptyDir(t, "tmp")
}

// TestPrebuildTimeout 超时单独提示
func TestPrebuildTimeout(t *testing.T) {
	t.Chdir(newPrebuildModule(t))
	_, err := Prebuild(PrebuildOptions{Timeout: time.Nanosecond})
	if err == nil {
		t.Fatal("超时应返回错误")
	}
	if !strings.Contains(err.Error(), "超时") {
		t.Fatalf("错误信息应提示超时，实际 %v", err)
	}
}

// TestPrebuildMkdirError 产物目录无法创建时直接失败
func TestPrebuildMkdirError(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "blocker"), "x")
	t.Chdir(dir)
	if _, err := Prebuild(PrebuildOptions{TmpDir: "blocker"}); err == nil {
		t.Fatal("产物目录创建失败时应返回错误")
	}
}

// TestPrebuildGoMissing go 不在 PATH 中时返回错误，同时覆盖「构建输出为空」的错误拼接
func TestPrebuildGoMissing(t *testing.T) {
	t.Chdir(newPrebuildModule(t))
	t.Setenv("PATH", t.TempDir())
	_, err := Prebuild(PrebuildOptions{})
	if err == nil {
		t.Fatal("go 不在 PATH 时应返回错误")
	}
	if !strings.Contains(err.Error(), "go build 失败") {
		t.Fatalf("错误信息应包含 go build 失败，实际 %v", err)
	}
}
