package plugin

import (
	"fmt"
	"slices"

	routerreg "github.com/ai-go-hub/ai-go-admin/internal/router/registry"
)

// AddRouterImports 把插件声明的导入路径写入路由注册入口（已存在时忽略，可重复调用）。
func AddRouterImports(paths []string) error {
	for _, p := range paths {
		if err := routerreg.AddRouterImport(p); err != nil {
			return fmt.Errorf("注册路由包 %s 失败: %w", p, err)
		}
	}
	return nil
}

// RemoveRouterImports 从路由注册入口移除插件声明的导入路径。
//
// 仍被其它已安装插件声明时保留：多个插件可能共用同一个包，先卸载的那个不该把别人的
// 入口一起删掉（留着只会多一行编译产物，删错则会让对方的 init() 不再执行）。
func RemoveRouterImports(uid string, paths []string) error {
	for _, p := range paths {
		if routerImportShared(uid, p) {
			continue
		}
		if err := routerreg.RemoveRouterImport(p); err != nil {
			return fmt.Errorf("移除路由包 %s 失败: %w", p, err)
		}
	}
	return nil
}

// routerImportShared 判断该导入路径是否仍被其它已安装（或待初始化）的插件声明
func routerImportShared(uid, importPath string) bool {
	infos, err := List()
	if err != nil {
		// 读不到插件列表时保守保留：多留一行导入会以编译错误的形式立刻暴露，
		// 而误删别人的入口只会在运行时表现为「钩子没注册」，更难排查
		return true
	}
	for _, info := range infos {
		if info.UID == uid {
			continue
		}
		switch info.State {
		case StateUninstalled, StateDirectoryOccupied:
			continue
		}
		cfg, err := LoadConfig(info.UID)
		if err != nil {
			continue
		}
		if slices.Contains(cfg.RouterImportPaths(), importPath) {
			return true
		}
	}
	return false
}

// StaleRouterImports 返回 old 中存在、new 中已删除的路径。
// 更新时据此清理「新版本不再声明」的导入，避免 router.go 里残留指向已删除包的空白导入。
func StaleRouterImports(old, new []string) []string {
	keep := make(map[string]bool, len(new))
	for _, p := range new {
		keep[p] = true
	}
	var stale []string
	for _, p := range old {
		if !keep[p] {
			stale = append(stale, p)
		}
	}
	return stale
}
