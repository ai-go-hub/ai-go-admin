package plugin

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
)

// NormalizeVersion 归一化插件版本号：去首尾空白、统一小写，去掉前导 v 后统一补回 v 前缀。
// 支持 v1.0.0 与 1.0.0 两种写法，均归一化为 v1.0.0；空串保持为空（便于校验包内 version 是否缺失）。
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return ""
	}
	v = strings.TrimPrefix(v, "v")
	return "v" + v
}

// PluginDir 返回插件存档目录
func PluginDir(uid string) string {
	return filepath.Join(RootDir, uid)
}

// EnsureDirs 确保插件根目录、备份目录、日志目录与嵌套 go.mod 存在。
// plugin/ 下的嵌套 go.mod 让根模块的 go build ./... 与 go mod tidy 跳过该子树，
// 避免插件包内保留的 Go 源码副本被误编译或误纳入依赖解析（源码型插件的 Go 特有防护）。
func EnsureDirs() error {
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(LogDir, 0o755); err != nil {
		return err
	}
	nested := filepath.Join(RootDir, "go.mod")
	if _, err := os.Stat(nested); os.IsNotExist(err) {
		content := "// 此嵌套 go.mod 让 Go 工具链从根模块遍历时跳过本子树，避免插件包内保留的\n" +
			"// Go 源码副本被 go build ./... 或 go mod tidy 重复编译、误纳入依赖解析。\n" +
			"module github.com/ai-go-hub/ai-go-admin/plugin\n\n" +
			"go " + moduleGoVersion() + "\n"
		if err := os.WriteFile(nested, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// moduleGoVersion 读取根 go.mod 的 go 指令，作为嵌套 go.mod 的版本号。
// 不硬编码版本，避免宿主升级 Go 后两处声明长期漂移；读不到时回退到一个保守版本。
func moduleGoVersion() string {
	data, err := os.ReadFile("go.mod")
	if err == nil {
		for line := range strings.SplitSeq(string(data), "\n") {
			line = strings.TrimSpace(line)
			if after, ok := strings.CutPrefix(line, "go "); ok {
				if v := strings.TrimSpace(after); v != "" {
					return v
				}
				break
			}
		}
	}
	return "1.27.0"
}

// FileMD5 返回文件 md5 与字节数
func FileMD5(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := md5.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// webTop 包内规范路径中表示宿主前端的首段。
// 这是协议常量而不是配置项：插件包、.runtime、备份 zip 里的路径永远写成 web/...，
// 只有落盘时才按 app.web_dir 映射，历史数据因此不受部署目录改名影响。
const webTop = "web"

// WebDir 返回宿主前端目录的绝对路径（app.web_dir，可相对项目根或绝对路径）。
// pnpm 的 add / remove 都在这个目录执行；目录必须位于项目根内，否则返回错误。
func WebDir() (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	abs, _, err := filesystem.ResolveInRoot(root, config.Get().App.WebDir, webTop)
	return abs, err
}
