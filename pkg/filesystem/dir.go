package filesystem

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// removeRetryDelay 删除重试的间隔：Windows 下文件/目录句柄可能被短暂占用
const removeRetryDelay = 20 * time.Millisecond

// Dir 返回路径所在目录（统一 / 分隔）
func Dir(path string) string {
	return filepath.ToSlash(filepath.Dir(strings.ReplaceAll(path, `\`, `/`)))
}

// ReadDir 递归读取目录下所有文件，返回完整路径列表
func ReadDir(dir string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

// AbsInProject 将路径规范化为项目根目录下的绝对路径
func AbsInProject(rel string) (string, bool) {
	abs, err := filepath.Abs(rel)
	if err != nil {
		return "", false
	}

	root, err := os.Getwd()
	if err != nil {
		return "", false
	}

	// 仅允许位于项目根目录内，防止越界
	if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return "", false
	}
	return abs, true
}

// RemoveFileWithRetry 删除文件并返回是否删除成功；Windows 下句柄可能被短暂占用，故重试数次
func RemoveFileWithRetry(path string) bool {
	for range 5 {
		if err := os.Remove(path); err == nil {
			return true
		}
		time.Sleep(removeRetryDelay)
	}
	return false
}

// RemoveDirWithRetry 删除空目录；Windows 下目录句柄可能被短暂占用，故重试数次
func RemoveDirWithRetry(dir string) bool {
	for range 5 {
		if err := os.Remove(dir); err == nil {
			return true
		}
		time.Sleep(removeRetryDelay)
	}
	return false
}

// RemoveAllWithRetry 删除 root 之下的所有子项；path 必须是 root 的严格子路径
func RemoveAllWithRetry(path, root string) bool {
	path, err := filepath.Abs(path)
	if err != nil {
		return false
	}

	if root == "" {
		root, err = os.Getwd()
	} else {
		root, err = filepath.Abs(root)
	}
	if err != nil {
		return false
	}

	if path == root || !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return false
	}
	for range 5 {
		if err := os.RemoveAll(path); err == nil {
			return true
		}
		time.Sleep(removeRetryDelay)
	}
	return false
}

// RemoveEmptyParents 从文件所在目录向上删除已为空的目录，遇非空目录或项目根目录时停止
func RemoveEmptyParents(path string) {
	root, err := os.Getwd()
	if err != nil {
		return
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			return
		}
		if !RemoveDirWithRetry(dir) {
			return
		}
	}
}

// RemoveFileWithCleanup 删除项目内的文件，并清理因删除而变空的目录
func RemoveFileWithCleanup(rel string) {
	path, ok := AbsInProject(rel)
	if !ok {
		return
	}
	if !RemoveFileWithRetry(path) {
		return
	}
	RemoveEmptyParents(path)
}

// ResolveInRoot 以 root 为根解析目录 dir：空值回落 fallback，相对路径按 root 展开，
// 绝对路径原样；结果必须位于 root 内，否则报错。
// 返回绝对路径与根相对路径（斜杠分隔，形如 web、packages/web）。
func ResolveInRoot(root, dir, fallback string) (abs, rel string, err error) {
	d := strings.TrimSpace(dir)
	if d == "" {
		d = fallback
	}
	if !filepath.IsAbs(d) {
		d = filepath.Join(root, d)
	}
	abs = filepath.Clean(d)
	rel, err = filepath.Rel(root, abs)
	if err != nil {
		return "", "", fmt.Errorf("解析目录 %s 失败: %w", abs, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("目录 %s 必须位于根目录 %s 内", abs, root)
	}
	return abs, filepath.ToSlash(rel), nil
}

// RewriteTop 把规范路径 rel 的首段 top 换成 dirRel，其余部分原样保留。
// rel 为绝对路径、或首段不是 top 时原样返回（webapp/x、internal/web/x 不会被误伤）。
func RewriteTop(rel, top, dirRel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	p := filepath.ToSlash(rel)
	if p != top && !strings.HasPrefix(p, top+"/") {
		return filepath.FromSlash(p)
	}
	dir := filepath.ToSlash(filepath.Clean(dirRel))
	if p == top {
		return filepath.FromSlash(dir)
	}
	return filepath.FromSlash(dir + "/" + p[len(top)+1:])
}

// ResolveDir 以当前工作目录为根解析目录 dir（空值回落 fallback），
// 返回绝对路径与项目相对路径（斜杠分隔）。目录必须位于项目根内。
func ResolveDir(dir, fallback string) (abs, rel string, err error) {
	root, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	return ResolveInRoot(root, dir, fallback)
}

// ResolvePath 把规范路径 rel 映射为宿主路径：首段 top 换成 configured 解析出的目录，
// 其余路径（go.mod、internal/...）原样返回。
// 返回值可能是项目相对路径，是否落在项目内由调用方按需用 AbsInProject 判定。
func ResolvePath(top, configured, rel string) (string, error) {
	_, dirRel, err := ResolveDir(configured, top)
	if err != nil {
		return "", err
	}
	return RewriteTop(rel, top, dirRel), nil
}
