package plugin

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// 本文件集中插件系统的命令执行：通用执行器（不经过 shell）、实时流式执行、带超时快捷封装。

const (
	tailLines    = 30  // 流式执行失败时随错误返回的输出尾部行数
	tailLineRune = 500 // 单行保留的最大字符数，避免错误信息被超长日志淹没

	goCmdTimeout     = 300 * time.Second // go 子命令（go get / go build / go mod tidy）
	pnpmCmdTimeout   = 600 * time.Second // pnpm 子命令（add / remove）
	streamCmdTimeout = 10 * time.Minute  // 安装 / 更新 / 卸载时实时流式执行的命令
)

// RunCommand 在指定目录执行命令（不经 shell，name + args 直接执行，避免注入）。
// logf 非空时 stdout/stderr 逐行回调（实时日志），同时保留输出尾部，失败时随错误返回，
// 调用方无需再回读完整日志即可定位失败原因；
// logf 为空时一次性捕获全部输出并作为返回值交给调用方（不落日志，适合结果本身有用的场景）。
func RunCommand(ctx context.Context, dir, name string, args []string, logf func(string)) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if logf == nil {
		out, err := cmd.CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err != nil {
			return text, fmt.Errorf("%s %s 执行失败: %w%s", name, strings.Join(args, " "), err, outputSuffix(text))
		}
		return text, nil
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("打开标准输出失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", fmt.Errorf("打开标准错误失败: %w", err)
	}
	// 先启动命令再读管道：Start 失败时不会有 goroutine 阻塞在空管道上泄漏
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动命令 %s 失败: %w", name, err)
	}
	tail := &outputTail{}
	emit := func(line string) {
		tail.add(line)
		logf(line)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	for _, pipe := range []io.Reader{stdout, stderr} {
		go func(r io.Reader) {
			defer wg.Done()
			// 读取中断（如单行超过 Scanner 缓冲上限）不应静默：回调一条告警，便于对照失败原因
			if err := scanOutput(r, emit); err != nil {
				logf("读取命令输出失败: " + err.Error())
			}
		}(pipe)
	}
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		return tail.String(), fmt.Errorf("命令 %s 执行失败: %w%s", name, err, outputSuffix(tail.String()))
	}
	return tail.String(), nil
}

// RunCommandStream 在指定目录执行命令并实时回调输出，单命令超时 10 分钟。
// 供安装 / 更新 / 卸载时执行 go get、pnpm add、pnpm remove、go mod tidy 等耗时命令使用
// （stderr 也逐行回调，便于前端看进度）。
func RunCommandStream(dir, name string, args []string, logf func(string)) error {
	ctx, cancel := context.WithTimeout(context.Background(), streamCmdTimeout)
	defer cancel()
	_, err := RunCommand(ctx, dir, name, args, logf)
	return err
}

// runGo 在项目根执行 go 子命令，单命令超时 300s。
// logf 非空时 stdout/stderr 逐行回调（供前端实时日志面板），为空时只捕获输出尾部供错误信息使用。
func runGo(logf func(string), args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), goCmdTimeout)
	defer cancel()
	return RunCommand(ctx, ".", "go", args, logf)
}

// GoModTidy 让 Go 工具链自动清理不再被任何包 import 的依赖。
// 禁用 / 卸载共用，插件落位文件已移除，import 随之消失，tidy 能准确判断哪些模块还有用
// （仍被项目或其它插件 import 的模块会保留）。logf 非空时把命令行与 go 输出逐行回调。
func GoModTidy(logf func(string)) (string, error) {
	if logf != nil {
		logf("$ go mod tidy")
	}
	return runGo(logf, "mod", "tidy")
}

// runPnpm 在宿主前端目录（app.web_dir）执行 pnpm 子命令，单命令超时 600s。
// logf 非空时 stdout/stderr 逐行回调（供前端实时日志面板），为空时只捕获输出尾部供错误信息使用。
func runPnpm(logf func(string), args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pnpmCmdTimeout)
	defer cancel()
	dir, err := WebDir()
	if err != nil {
		return "", err
	}
	return RunCommand(ctx, dir, "pnpm", args, logf)
}

// scanOutput 逐行读取命令输出并回调（去掉行尾 \r，跳过空行）
func scanOutput(r io.Reader, logf func(string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line != "" {
			logf(line)
		}
	}
	return sc.Err()
}

// outputTail 保留最近若干行输出（并发安全），用于失败时拼进错误信息
type outputTail struct {
	mu    sync.Mutex
	lines []string
}

func (t *outputTail) add(line string) {
	if utf8.RuneCountInString(line) > tailLineRune {
		line = string([]rune(line)[:tailLineRune]) + "…"
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > tailLines {
		t.lines = t.lines[len(t.lines)-tailLines:]
	}
}

func (t *outputTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.Join(t.lines, "\n"))
}

func outputSuffix(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}
