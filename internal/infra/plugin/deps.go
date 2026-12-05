package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"sort"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
)

// HostWebDepVersions 读取宿主前端已声明依赖的包名 → 版本（dependencies + devDependencies）。
//
// 只能在插件安装之前调用：pnpm add 会把插件依赖写进同一个 package.json，之后再读就分不清
// 哪些是宿主自带的。同名包以 dependencies 为准。
func HostWebDepVersions() (map[string]string, error) {
	p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, "web/package.json")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("读取宿主前端 package.json 失败: %w", err)
	}
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("解析宿主前端 package.json 失败: %w", err)
	}
	out := make(map[string]string, len(pkg.Dependencies)+len(pkg.DevDependencies))
	maps.Copy(out, pkg.DevDependencies)
	maps.Copy(out, pkg.Dependencies)
	return out, nil
}

// HostWebDeps 读取宿主前端已声明的依赖包名。
//
// 用于安装前存档与禁用时的保护：插件安装会把自身依赖写进同一个 package.json，
// 届时再读已分不清来源，所以这份基准只能在安装前采样、随 .runtime 保存。
func HostWebDeps() ([]string, error) {
	versions, err := HostWebDepVersions()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(versions))
	for name := range versions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// WebDepArgs 把依赖 map（包名 → 版本，空版本不锁定）转成 pnpm 参数，排序保证输出稳定
func WebDepArgs(deps map[string]string) []string {
	var args []string
	for name, ver := range deps {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		ver = strings.TrimSpace(ver)
		if ver == "" {
			args = append(args, name)
		} else {
			args = append(args, name+"@"+ver)
		}
	}
	sort.Strings(args)
	return args
}

// webDepUsedBy 列出仍声明 pkg 的其它插件 uid（plugin/*/config.yaml，按 uid 排序）。
// 多个插件共享同一前端包时，禁用其中一个不得移除该包，避免破坏其它插件。
func webDepUsedBy(exceptUID, pkg string) []string {
	entries, err := os.ReadDir(RootDir)
	if err != nil {
		return nil
	}
	var used []string
	for _, e := range entries {
		if !e.IsDir() || e.Name() == exceptUID || e.Name() == "backups" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		cfg, err := LoadConfig(e.Name())
		if err != nil {
			continue
		}
		if _, ok := cfg.WebDependencies[pkg]; ok {
			used = append(used, e.Name())
			continue
		}
		if _, ok := cfg.WebDevDependencies[pkg]; ok {
			used = append(used, e.Name())
		}
	}
	sort.Strings(used)
	return used
}

// webDepStillUsed 判断 pkg 是否仍被其它插件声明为前端依赖
func webDepStillUsed(exceptUID, pkg string) bool {
	return len(webDepUsedBy(exceptUID, pkg)) > 0
}

// WebRemove 移除前端依赖（pnpm remove）。
//
// 两类包会跳过保留：
//   - hostDeps：插件安装前宿主前端就在用的依赖（.runtime 记录），系统自身要用，不能卸
//   - 仍被其它插件声明的共享包
//
// logf 非空时把命令行与 pnpm 输出逐行回调（供前端实时日志面板）。
func WebRemove(uid string, deps, devDeps map[string]string, hostDeps []string, logf func(string)) (string, error) {
	host := make(map[string]bool, len(hostDeps))
	for _, name := range hostDeps {
		host[strings.TrimSpace(name)] = true
	}
	// 读取 package.json 现存的依赖：安装中途失败已被回滚、或用户手动删掉的包不能再交给 pnpm remove，
	// 否则 pnpm 会以 ERR_PNPM_CANNOT_REMOVE_MISSING_DEPS 整体失败，禁用流程卡死在这一步
	installed, err := HostWebDepVersions()
	if err != nil {
		if logf != nil {
			logf("读取宿主前端 package.json 失败，跳过删除前端依赖：" + err.Error())
		}
		return "", nil
	}
	var args []string
	for name := range mergeWebDeps(deps, devDeps) {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if host[name] {
			if logf != nil {
				logf("跳过 " + name + "：宿主前端自身依赖")
			}
			continue
		}
		if webDepStillUsed(uid, name) {
			if logf != nil {
				logf("跳过 " + name + "：仍被其它插件声明")
			}
			continue
		}
		if _, ok := installed[name]; !ok {
			if logf != nil {
				logf("跳过 " + name + "：package.json 中不存在该依赖")
			}
			continue
		}
		args = append(args, name)
	}
	if len(args) == 0 {
		return "", nil
	}
	sort.Strings(args)
	if logf != nil {
		logf("$ pnpm remove " + strings.Join(args, " "))
	}
	return runPnpm(logf, append([]string{"remove"}, args...)...)
}

// mergeWebDeps 合并多个前端依赖 map（后者覆盖同包名）
func mergeWebDeps(deps ...map[string]string) map[string]string {
	out := make(map[string]string)
	for _, m := range deps {
		maps.Copy(out, m)
	}
	return out
}

// SplitGoDep 拆分 go_dependencies 的 "module@version" 写法；未锁定版本时 version 为空
func SplitGoDep(dep string) (string, string) {
	dep = strings.TrimSpace(dep)
	if dep == "" {
		return "", ""
	}
	if i := strings.LastIndex(dep, "@"); i > 0 {
		return strings.TrimSpace(dep[:i]), strings.TrimSpace(dep[i+1:])
	}
	return dep, ""
}

// GoModRequires 读取项目 go.mod 的 require 版本表（块写法与单行写法都支持）
func GoModRequires() (map[string]string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return nil, fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	out := make(map[string]string)
	inBlock := false
	for raw := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inBlock = true
			continue
		}
		if inBlock && line == ")" {
			inBlock = false
			continue
		}
		if after, ok := strings.CutPrefix(line, "require "); ok {
			line = strings.TrimSpace(after)
		} else if !inBlock {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "//") {
			continue
		}
		out[fields[0]] = fields[1]
	}
	return out, nil
}

// DepConflict 依赖版本冲突：项目现有版本与插件要求版本不一致。
// Type 标明依赖归属：go（go.mod）/ web（package.json dependencies）/ web_dev（devDependencies）
type DepConflict struct {
	Type           string `json:"type"`
	Module         string `json:"module"`
	ProjectVersion string `json:"project_version"`
	PluginVersion  string `json:"plugin_version"`
}

// DetectDepConflicts 汇总插件声明的依赖与项目现有版本的冲突，Go 与前端一并返回。
// 只报「插件锁定版本且与项目现有版本不同」的依赖；不锁版本时交给 go get / pnpm 决定。
func DetectDepConflicts(cfg *Config) ([]DepConflict, error) {
	out := make([]DepConflict, 0)

	requires, err := GoModRequires()
	if err != nil {
		return nil, err
	}
	for _, dep := range cfg.GoDependencies {
		mod, ver := SplitGoDep(dep)
		if mod == "" || ver == "" {
			continue
		}
		if cur, ok := requires[mod]; ok && cur != ver {
			out = append(out, DepConflict{Type: "go", Module: mod, ProjectVersion: cur, PluginVersion: ver})
		}
	}

	webVersions, err := HostWebDepVersions()
	if err != nil {
		return nil, err
	}
	for _, group := range []struct {
		typ  string
		deps map[string]string
	}{
		{"web", cfg.WebDependencies},
		{"web_dev", cfg.WebDevDependencies},
	} {
		for name, ver := range group.deps {
			name = strings.TrimSpace(name)
			ver = strings.TrimSpace(ver)
			if name == "" || ver == "" {
				continue
			}
			if cur, ok := webVersions[name]; ok && cur != ver {
				out = append(out, DepConflict{Type: group.typ, Module: name, ProjectVersion: cur, PluginVersion: ver})
			}
		}
	}

	// 排序让弹窗里服务端依赖在前、前端依赖在后，同类按包名排列
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Module < out[j].Module
	})
	return out, nil
}

// PluginDependency 插件声明的前端依赖。禁用会连同插件代码一并移除，
// 因此不需要用户逐项勾选；Host / SharedBy 标出禁用时会被 WebRemove 保留的包：
//   - Host：插件安装前宿主前端就在用，系统自身依赖，必定保留
//   - SharedBy：仍被其它插件声明
type PluginDependency struct {
	Name     string   `json:"name"`
	Version  string   `json:"version,omitempty"`
	SharedBy []string `json:"shared_by,omitempty"`
	Host     bool     `json:"host,omitempty"`
}

// Dependencies 汇总插件声明的前端依赖，供禁用前展示「将移除 / 将保留」。
// 服务端依赖不在其中：禁用会移除插件代码，import 随之消失，go mod tidy 的判断比人工勾选更准确。
func Dependencies(uid string) ([]PluginDependency, error) {
	cfg, err := LoadConfig(uid)
	if err != nil {
		return nil, err
	}
	host := make(map[string]bool)
	if rt, err := LoadRuntime(uid); err == nil {
		for _, name := range rt.HostWebDeps {
			host[strings.TrimSpace(name)] = true
		}
	}
	webDecls := mergeWebDeps(cfg.WebDependencies, cfg.WebDevDependencies)
	web := make([]PluginDependency, 0, len(webDecls))
	for name, ver := range webDecls {
		web = append(web, PluginDependency{Name: name, Version: ver, SharedBy: webDepUsedBy(uid, name), Host: host[name]})
	}
	sort.Slice(web, func(i, j int) bool { return web[i].Name < web[j].Name })
	return web, nil
}

// ModulePath 读取项目 go.mod 的 module 声明，供拼装插件包的 import 路径
func ModulePath() (string, error) {
	data, err := os.ReadFile("go.mod")
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	for raw := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if after, ok := strings.CutPrefix(line, "module "); ok {
			if mod := strings.TrimSpace(after); mod != "" {
				return mod, nil
			}
		}
	}
	return "", errors.New("go.mod 缺少 module 声明")
}
