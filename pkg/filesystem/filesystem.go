package filesystem

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// FormatGoFile 对 Go 文件执行 go fmt 格式化命令
func FormatGoFile(path string) error {
	cmd := exec.Command("go", "fmt", path)
	cmd.Dir, _ = os.Getwd()
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New("go fmt 命令执行失败，请自行格式化: " + path + ": " + err.Error() + ": " + strings.TrimSpace(string(out)))
	}
	return nil
}

// FormatWithPrettier 在指定前端目录执行 npx prettier --write <target>，target 可以是文件或目录。
func FormatWithPrettier(dir, target string) error {
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	cmd := exec.Command("npx", "prettier", "--write", abs)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New("prettier 格式化前端代码失败，请手动格式化: " + target + ": " + err.Error() + ": " + strings.TrimSpace(string(out)))
	}
	return nil
}

// TrimExt 返回去除了路径和扩展名的文件名
// path:文件路径或完整文件名
func TrimExt(path string) string {
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	return name[:len(name)-len(ext)]
}

// Exists 判断文件/目录是否存在
func Exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// Extension 返回文件扩展名（不含点、小写）
func Extension(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	return strings.TrimPrefix(ext, ".")
}

// IsImageExtension 判断扩展名是否为图片类型
func IsImageExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case "jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "avif":
		return true
	}
	return false
}

// FormatBytes 将字节大小格式化为易读单位（B/KB/MB/GB/TB/PB）
func FormatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return strconv.FormatInt(bytes, 10) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < len(units)-1; n /= unit {
		div *= unit
		exp++
	}
	// 保留 2 位小数并去掉末尾多余的 0 和小数点
	s := strconv.FormatFloat(float64(bytes)/float64(div), 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s + " " + units[exp]
}
