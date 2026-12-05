package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
)

// ModifiedFile 插件落位文件中与 .runtime 记录不一致的条目（被用户改动或删除）。
// 禁用/卸载会用项目原件覆盖或直接删除这些文件，因此必须先向用户列出。
type ModifiedFile struct {
	Path string `json:"path"`
	// Origin 非空表示该文件覆盖过项目原文件，禁用时会用原件还原
	Origin string `json:"origin,omitempty"`
	// Exists=false 表示文件已被删除，禁用时无需覆盖
	Exists bool `json:"exists"`
}

// DetectModified 对比 .runtime 记录与磁盘现状，返回被改动/被删除的插件文件。
func DetectModified(uid string) ([]ModifiedFile, error) {
	rt, err := LoadRuntime(uid)
	if err != nil {
		// .runtime 缺失或损坏时没有可对比的清单：按「无改动」继续，disableRun 会按空记录兜底清理
		return nil, nil
	}
	out := make([]ModifiedFile, 0)
	for _, e := range rt.Files {
		exists, sum, err := StatMD5(e.Path)
		if err != nil {
			return nil, err
		}
		if !exists {
			out = append(out, ModifiedFile{Path: e.Path, Origin: e.Origin})
			continue
		}
		if sum != e.MD5 {
			out = append(out, ModifiedFile{Path: e.Path, Origin: e.Origin, Exists: true})
		}
	}
	return out, nil
}

// BackupModified 把用户改动过的插件文件复制到 plugin/backups/{uid}-modified-{时间戳}/。
// 禁用会移除项目中的插件文件，先留一份便于随时取回；返回备份目录（项目相对路径）。
func BackupModified(uid string, paths []string) (string, error) {
	dir := filepath.Join(BackupsDir, uid+"-modified-"+time.Now().Format("20060102150405"))
	saved := 0
	for _, rel := range paths {
		rel = filepath.ToSlash(strings.TrimSpace(rel))
		if rel == "" {
			continue
		}
		src, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("备份插件文件 %s 失败: %w", rel, err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return "", fmt.Errorf("备份插件文件 %s 失败: %w", rel, err)
		}
		saved++
	}
	if saved == 0 {
		return "", nil
	}
	return filepath.ToSlash(dir), nil
}
