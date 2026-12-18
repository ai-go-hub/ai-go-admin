package plugin

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	routerreg "github.com/ai-go-hub/ai-go-admin/internal/router/registry"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
	"github.com/ai-go-hub/ai-go-admin/pkg/random"
)

// Snapshot 单个危险窗口（一次 air 暂停）内的文件快照：Files 中值为 nil 表示该文件在窗口开始时不存在。
// 每个 airWindow 必须新建独立 Snapshot；同一窗口内对同一路径只记录第一次捕获的内容，
// 因为回滚基准是「窗口开始时的状态」。安装窗口与卸载窗口语义不同，切勿共用快照。
type Snapshot struct {
	Files map[string][]byte
	order []string
}

// NewSnapshot 创建空快照
func NewSnapshot() *Snapshot {
	return &Snapshot{Files: make(map[string][]byte)}
}

// Capture 记录项目文件的原始内容；重复调用同一路径只记录第一次。
// rel 为包内规范路径（首段 web/ 表示宿主前端），读写都按 app.web_dir 映射到宿主位置，
// 快照键始终保留规范路径，保证同一个快照在不同目录配置下语义一致。
func (s *Snapshot) Capture(rel string) error {
	rel = filepath.ToSlash(rel)
	if _, ok := s.Files[rel]; ok {
		return nil
	}
	p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			s.Files[rel] = nil
			s.order = append(s.order, rel)
			return nil
		}
		return err
	}
	s.Files[rel] = data
	s.order = append(s.order, rel)
	return nil
}

// Restore 逆序恢复快照：原有文件写回，新建文件删除（并清理变空的目录）
func (s *Snapshot) Restore() error {
	for _, rel := range slices.Backward(s.order) {
		p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
		if err != nil {
			return err
		}
		data := s.Files[rel]
		if data == nil {
			filesystem.RemoveFileWithCleanup(p)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Captured 返回窗口开始时该文件的内容；ok=false 表示窗口开始时文件不存在或未被捕获
func (s *Snapshot) Captured(rel string) ([]byte, bool) {
	rel = filepath.ToSlash(rel)
	data, ok := s.Files[rel]
	if !ok || data == nil {
		return nil, false
	}
	return data, true
}

// Archive 将快照中原本存在的文件写入 zip 备份，便于人工恢复
func (s *Snapshot) Archive(zipPath string) error {
	if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, rel := range s.order {
		data := s.Files[rel]
		if data == nil {
			continue
		}
		w, err := zw.Create(rel)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}

// ToolchainFiles 危险窗口内会被安装器改写、但不属于「插件复制文件」的宿主文件。
// 这些文件统一纳入快照，安装/更新/卸载失败时原样回滚。
//
// 返回值是包内规范路径（首段 web/ 表示宿主前端）：实际落盘位置由 Snapshot 在读写时映射，
// 因此这里始终写 web/，不随 app.web_dir 改变。
func ToolchainFiles() []string {
	files := []string{"go.mod", "go.sum", routerreg.RouterFile, "web/package.json", "web/pnpm-lock.yaml", "web/pnpm-workspace.yaml"}
	for _, t := range bootstrapTargets {
		if !slices.Contains(files, t.path) {
			files = append(files, t.path)
		}
	}
	return files
}

// BackupPluginDir 把当前插件归档目录完整打包到 plugin/backups/{uid}-{action}-*.zip。
// 更新替换 plugin/{uid}/ 前调用，归档中保留的用户修改版本也会一并备份，更新后不自动合并、
// 由用户按需手工取回；备份失败时调用方应中止替换，确保旧归档不会无备份丢失。
func BackupPluginDir(uid, action string) (string, error) {
	src := PluginDir(uid)
	info, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("读取插件归档失败: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("插件归档路径不是目录: %s", src)
	}
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		return "", err
	}
	zipPath := BackupName(uid, action)
	tmp := zipPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmp)
		}
	}()

	zw := zip.NewWriter(f)
	walkErr := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, in)
		closeErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if walkErr != nil {
		_ = zw.Close()
		_ = f.Close()
		return "", fmt.Errorf("备份插件归档失败: %w", walkErr)
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("备份插件归档失败: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("备份插件归档失败: %w", err)
	}
	if err := replaceFile(tmp, zipPath); err != nil {
		return "", err
	}
	success = true
	return filepath.ToSlash(zipPath), nil
}

// BackupName 生成带时间戳与随机后缀的备份文件名。
// 后缀 8 位数字+大写字母（36^8 种取值），用于同一秒内多个备份文件名去重；
// Windows 文件名大小写不敏感，因此不使用小写字母混排。
func BackupName(uid, action string) string {
	return filepath.Join(BackupsDir, fmt.Sprintf("%s-%s-%s-%s.zip", uid, action, time.Now().Format("20060102150405"), random.String(8, random.CharsetAlnumUpper)))
}
