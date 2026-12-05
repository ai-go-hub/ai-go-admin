package plugin

import (
	"archive/zip"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// 插件覆盖过的项目文件原件保存在 plugin/backups/{uid}-originals.zip：
// 卸载/更新时按 .runtime 的 Origin 从这里还原，避免「插件卸载后核心文件被删掉」。
// 用 zip 而不是散落目录，便于随备份一起归档与人工查看。

// originalsPath 返回插件原件备份的 zip 路径
func originalsPath(uid string) string {
	return filepath.Join(BackupsDir, uid+"-originals.zip")
}

// loadOriginals 读取原件备份；文件不存在时返回空表
func loadOriginals(uid string) (map[string][]byte, error) {
	files := make(map[string][]byte, 8)
	r, err := zip.OpenReader(originalsPath(uid))
	if err != nil {
		if os.IsNotExist(err) {
			return files, nil
		}
		return nil, fmt.Errorf("读取插件原件备份失败: %w", err)
	}
	defer r.Close()
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("读取插件原件备份条目 %s 失败: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("读取插件原件备份条目 %s 失败: %w", f.Name, err)
		}
		files[f.Name] = data
	}
	return files, nil
}

// saveOriginals 原子写入原件备份（先写 tmp 再 rename）
func saveOriginals(uid string, files map[string][]byte) error {
	if len(files) == 0 {
		return nil
	}
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		return err
	}
	path := originalsPath(uid)
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	// 任一步失败都清掉半成品，避免留下损坏的备份
	success := false
	defer func() {
		if !success {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(files[name]); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	success = true
	return replaceFile(tmp, path)
}

// ArchiveOriginals 把本次窗口快照里「确属项目原文件」的内容并入原件备份。
//
// 判定条件：条目 Origin 非空，且快照中该路径的内容 md5 恰好等于 Origin。
// 更新时同名文件此刻是上一版插件内容，md5 与 Origin 不符，因此不会被误当成原文件；
// 这类文件的原始内容已在上一次安装时归档，继续沿用即可。
func ArchiveOriginals(uid string, entries []RuntimeEntry, snap *Snapshot) error {
	if snap == nil {
		return nil
	}
	files, err := loadOriginals(uid)
	if err != nil {
		return err
	}
	changed := false
	for _, e := range entries {
		if e.Origin == "" {
			continue
		}
		data, ok := snap.Captured(e.Path)
		if !ok || md5Hex(data) != e.Origin {
			continue
		}
		if prev, ok := files[e.Path]; ok && md5Hex(prev) == e.Origin {
			continue
		}
		files[e.Path] = data
		changed = true
	}
	if !changed {
		return nil
	}
	return saveOriginals(uid, files)
}

// md5Hex 计算内容 md5（与 FileMD5 的十六进制格式一致，便于直接比对）
func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}
