package plugin

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Installer 插件安装/卸载钩子。
// 菜单入库、种子数据等完全由插件作者自定义，安装器不做限制；须保证幂等。
type Installer interface {
	Install(ctx context.Context) error
	Uninstall(ctx context.Context) error
}

// Updater 插件更新钩子
type Updater interface {
	Update(ctx context.Context, from, to string) error
}

// StateChanger 插件启用/禁用钩子
type StateChanger interface {
	Enable(ctx context.Context) error
	Disable(ctx context.Context) error
}

type registration struct {
	installer    Installer
	updater      Updater
	stateChanger StateChanger
}

var (
	registryMu sync.RWMutex
	registry   = make(map[string]registration)
)

// Register 插件源码在 init() 中调用，把钩子实现登记到运行时注册表。
// impl 可同时实现 Installer / Updater / StateChanger 中的任意组合。
func Register(uid string, impl any) {
	registryMu.Lock()
	defer registryMu.Unlock()
	r := registration{}
	if v, ok := impl.(Installer); ok {
		r.installer = v
	}
	if v, ok := impl.(Updater); ok {
		r.updater = v
	}
	if v, ok := impl.(StateChanger); ok {
		r.stateChanger = v
	}
	registry[uid] = r
}

func lookup(uid string) (registration, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	r, ok := registry[uid]
	return r, ok
}

// HookPanicError 钩子实现发生 panic 时返回的错误。
//
// 与钩子主动返回的 error 区分开：后者是插件的业务拒绝（如校验不通过），应中止操作并回滚；
// 前者说明插件代码本身不可用，禁用/卸载这类清理流程应跳过该钩子继续执行，
// 否则一个坏钩子会把服务带崩、或让插件永远停不下来。
type HookPanicError struct {
	Value any
}

func (e *HookPanicError) Error() string {
	return fmt.Sprintf("钩子执行发生 panic: %v", e.Value)
}

// IsHookPanic 判断错误是否来自钩子 panic
func IsHookPanic(err error) bool {
	var pe *HookPanicError
	return errors.As(err, &pe)
}

// safeCallHook 执行钩子并捕获 panic，把「插件代码崩溃」转成可处理的 error
func safeCallHook(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &HookPanicError{Value: r}
		}
	}()
	return fn()
}

// UninstallHook 调用插件 Uninstall 钩子（未注册时跳过）。
//
// 禁用只移除插件代码，钩子实现文件（internal/plugin/{uid}.go）会保留到卸载阶段：
// 卸载前的重建会把它编进当前二进制，于是这里能在「插件包已不在项目树」的情况下
// 调用钩子完成最后一次清理。钩子 import 的插件包由 HookDependencyDirs 一并保留，
// 禁用后的预编译因此仍然通过。
func UninstallHook(ctx context.Context, uid string) error {
	reg, ok := lookup(uid)
	if !ok || reg.installer == nil {
		return nil
	}
	return safeCallHook(func() error { return reg.installer.Uninstall(ctx) })
}

// StateHook 调用插件 Enable / Disable 钩子（未注册时跳过）
func StateHook(ctx context.Context, uid string, enable bool) error {
	reg, ok := lookup(uid)
	if !ok || reg.stateChanger == nil {
		return nil
	}
	return safeCallHook(func() error {
		if enable {
			return reg.stateChanger.Enable(ctx)
		}
		return reg.stateChanger.Disable(ctx)
	})
}

// HookDir 插件钩子包的目录。
//
// 插件自带的钩子实现直接以 {uid}.go 落在该目录（1:1 复制），随 cmd/serve 的固定
// 空白导入进入二进制，init() 完成注册。
const HookDir = "internal/plugin"

// HookFile 返回插件的钩子实现文件路径
func HookFile(uid string) string {
	return filepath.Join(HookDir, uid+".go")
}

// HookFileExists 判断插件是否带钩子实现文件（供诊断「有文件但没编译进来」）
func HookFileExists(uid string) bool {
	_, err := os.Stat(HookFile(uid))
	return err == nil
}

// hookScanRels 返回供钩子依赖分析使用的插件文件路径集合。
// 优先读 .runtime：它记录插件当前落位的全部文件，纯净安装重新启用后归档源文件已被移走，
// 不能用归档目录反推文件集合；仅在 .runtime 尚未生成（如手工放置的插件包）时回退包清单。
func hookScanRels(uid string) ([]string, error) {
	rt, err := LoadRuntime(uid)
	if err != nil {
		return nil, err
	}
	if len(rt.Files) > 0 {
		rels := make([]string, 0, len(rt.Files))
		for _, f := range rt.Files {
			rels = append(rels, f.Path)
		}
		return rels, nil
	}
	files, err := PackageFiles(uid)
	if err != nil {
		return nil, err
	}
	rels := make([]string, 0, len(files))
	for _, f := range files {
		rels = append(rels, f.Rel)
	}
	return rels, nil
}

// HookDependencyDirs 返回禁用时必须一并保留的插件包目录（相对项目根，含钩子自身所在目录）。
//
// 禁用会移除插件全部落位文件，只留钩子实现 internal/plugin/{uid}.go 与迁移 SQL 到卸载阶段。
// 钩子文件里 Install / Enable / Disable 等钩子通常都会 import 随包落位的包，这些包一旦被移除，
// 禁用后的预编译就会编译失败——等于插件永远禁用不了。因此这里按 import 关系算出这些目录，
// 由调用方连同钩子文件一起保留，卸载阶段再统一清理（它们只参与编译，不注册路由、不注入前端）。
//
// 实现：只解 import 声明（parser.ImportsOnly），按 Go「import 路径 ↔ 目录」一一对应的规则
// 换成项目内目录后做 BFS。插件文件集合取自 .runtime（未生成时回退归档包清单），
// 不再要求归档源文件仍存在：纯净安装启用期间归档不保留业务文件副本，钩子实现、
// 钩子依赖包与迁移 SQL 均只落在项目树中。项目内包目录集合限定为插件自己的文件，
// 所以宿主包（internal/infra、pkg 等）天然不会进结果，也不会被顺着遍历下去。
// 不解析 build tags：跨平台分支里的 import 一并收进来，方向是多留而不是漏留。
func HookDependencyDirs(uid string) ([]string, error) {
	rels, err := hookScanRels(uid)
	if err != nil {
		return nil, err
	}
	// 插件的包目录 → 该目录下的 .go 文件；import 路径 → 包目录
	goFiles := make(map[string][]string, len(rels))
	importDir := make(map[string]string, len(rels))
	for _, rel := range rels {
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			continue
		}
		if _, err := os.Stat(filepath.FromSlash(rel)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		dir := path.Dir(rel)
		if dir == "." || dir == "" {
			continue
		}
		goFiles[dir] = append(goFiles[dir], rel)
	}
	mod, err := ModulePath()
	if err != nil {
		return nil, err
	}
	for dir := range goFiles {
		importDir[mod+"/"+dir] = dir
	}

	// 起点是钩子自身：钩子文件 + 同包落在钩子目录里的其它文件
	seeds := append([]string{}, goFiles[HookDir]...)
	if hook := path.Join(HookDir, uid+".go"); len(seeds) == 0 {
		seeds = []string{hook}
	}

	dirs := make([]string, 0, len(goFiles))
	seenDir := make(map[string]bool, len(goFiles))
	seenFile := make(map[string]bool, len(seeds))
	if len(goFiles[HookDir]) > 0 {
		seenDir[HookDir] = true
		dirs = append(dirs, HookDir)
	}
	for i := 0; i < len(seeds); i++ {
		seenFile[seeds[i]] = true
		imports, err := importsOf(seeds[i])
		if err != nil {
			return nil, err
		}
		for _, p := range imports {
			dir, ok := importDir[p]
			if !ok || seenDir[dir] {
				continue
			}
			seenDir[dir] = true
			dirs = append(dirs, dir)
			for _, rel := range goFiles[dir] {
				if !seenFile[rel] {
					seeds = append(seeds, rel)
				}
			}
		}
	}
	sort.Strings(dirs)
	return dirs, nil
}

// importsOf 读取一个 Go 文件里的 import 路径（只解 import 声明，不建完整语法树）。
func importsOf(rel string) ([]string, error) {
	src, err := os.ReadFile(rel)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ImportsOnly)
	if err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", rel, err)
	}
	out := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}
