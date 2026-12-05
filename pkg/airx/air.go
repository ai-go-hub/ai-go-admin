package airx

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// 进程操作的可替换引用，用它避开真正挂起 air
var (
	airPID     = AirPID
	pauseProc  = pauseProcess
	resumeProc = resumeProcess
)

// Pause 挂起 air 热重载进程，暂停期间写入代码不会触发重编译重启。
func Pause(module string) {
	pid, ok := airPID()
	if !ok {
		return
	}
	pauseProc(pid)
	logLine(fmt.Sprintf("air hot reload paused, requested by: %s", module))
}

// Resume 恢复 air 热重载进程
func Resume(module string) {
	pid, ok := airPID()
	if !ok {
		return
	}
	resumeProc(pid)
	logLine(fmt.Sprintf("air hot reload resumed, requested by: %s", module))
}

// logLine 输出一行带 [HH:MM:SS] 前缀的运行日志
func logLine(msg string) {
	fmt.Printf("[%s] %s\n", time.Now().Format("15:04:05"), msg)
}

// EnsureRebuild 主动制造一次写入事件，让 air 重新编译。
//
// 用于变更落在 air 监视范围之外的场景（例如运行期新建的目录，watcher 不会为其补挂监视）。
// 实现是把本包源文件原样写回：内容零改动，只产生事件。
func EnsureRebuild() error {
	const self = "pkg/airx/air.go"
	data, err := os.ReadFile(self)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(self, data, 0o644)
}

const (
	// defaultPrebuildTimeout 单次预编译的默认超时时间
	defaultPrebuildTimeout = 300 * time.Second
	// defaultPrebuildDir 默认产物目录，需位于 air 的 exclude_dir 内，不会触发重建
	defaultPrebuildDir = "tmp"
	// defaultPrebuildEntry 默认构建入口
	defaultPrebuildEntry = "./cmd/main.go"
	// defaultPrebuildName Name 缺省时的产物前缀
	defaultPrebuildName = "prebuild"
)

// PrebuildOptions 预编译校验参数。零值即最小可用配置：在 tmp/ 下构建 ./cmd/main.go，不落盘日志。
type PrebuildOptions struct {
	// Name 产物与日志的区分标识
	Name string
	// TmpDir 产物目录；为空时用 tmp
	TmpDir string
	// LogDir 构建日志目录；为空则不写日志，日志名固定为 {Name}-build.log
	LogDir string
	// Entry 构建入口；为空时用 ./cmd/main.go
	Entry string
	// Timeout 单次构建超时；<=0 时用 defaultPrebuildTimeout（5 分钟）
	Timeout time.Duration
}

// Prebuild 编译主程序做预编译校验，返回 go build 的输出（失败时同样返回，便于写进错误响应或日志）。
//
// 它是 air 暂停窗口的配套动作：坏代码会让 air 构建失败、服务下线，所以一般需在 Resume 之前验证，
// 是否回滚由调用方决定。产物按 Name + 纳秒命名并在结束时删除，并发构建不会互相覆盖，
// 也不会留下半成品二进制；Windows 自动补 .exe，其它平台不带后缀。
func Prebuild(opt PrebuildOptions) (string, error) {
	name := strings.TrimSpace(opt.Name)
	if name == "" {
		name = defaultPrebuildName
	}
	tmpDir := opt.TmpDir
	if tmpDir == "" {
		tmpDir = defaultPrebuildDir
	}
	entry := opt.Entry
	if entry == "" {
		entry = defaultPrebuildEntry
	}
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = defaultPrebuildTimeout
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return "", err
	}
	outFile := filepath.Join(tmpDir, fmt.Sprintf("%s-%d%s", name, time.Now().UnixNano(), binaryExt()))
	defer os.Remove(outFile)

	args := []string{"build", "-o", outFile, entry}
	out, err := runGoBuild(timeout, args...)
	if opt.LogDir != "" {
		// 日志只做留档，写失败不影响校验结论
		_ = os.MkdirAll(opt.LogDir, 0o755)
		_ = os.WriteFile(filepath.Join(opt.LogDir, name+"-build.log"), []byte("go "+strings.Join(args, " ")+"\n\n"+out), 0o644)
	}
	return out, err
}

// runGoBuild 执行 go build 并捕获全部输出；超时单独提示，其它失败把编译输出拼进错误便于定位
func runGoBuild(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	raw, err := cmd.CombinedOutput()
	out := strings.TrimSpace(string(raw))
	if err == nil {
		return out, nil
	}
	if ctx.Err() == context.DeadlineExceeded {
		return out, fmt.Errorf("go build 超时（%s）: %w", timeout, err)
	}
	return out, fmt.Errorf("go build 失败: %w%s", err, outputSuffix(out))
}

// outputSuffix 把命令输出拼到错误信息尾部，空输出不追加
func outputSuffix(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}
