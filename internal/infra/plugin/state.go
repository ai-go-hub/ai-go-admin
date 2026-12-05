package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

// 插件状态；
// 重排编号时需同步前端 PluginState
const (
	StateUninstalled       = 0 // 未安装
	StateInstalled         = 1 // 已安装（迁移 + 安装代码均完成）
	StateDisabled          = 2 // 已禁用（更新/卸载前置）
	StateConflictPending   = 3 // 冲突待处理
	StateRebuilding        = 4 // 等待 air 重启 / 初始化
	StateInstalling        = 5 // 执行插件安装代码中
	StateFailed            = 6 // 迁移或安装代码失败
	StateDirectoryOccupied = 7 // 目录被非合法包占用
)

// StateName 返回状态码的中文名
func StateName(state int) string {
	switch state {
	case StateUninstalled:
		return "未安装"
	case StateInstalled:
		return "已安装"
	case StateDisabled:
		return "已禁用"
	case StateConflictPending:
		return "冲突待处理"
	case StateRebuilding:
		return "重启中"
	case StateInstalling:
		return "初始化中"
	case StateFailed:
		return "初始化失败"
	case StateDirectoryOccupied:
		return "目录被占用"
	default:
		return "未知状态"
	}
}

// 阶段（供「插件操作弹窗」展示进度）
const (
	PhaseBackup      = "backup"       // 备份系统文件
	PhaseGoDeps      = "go_deps"      // 安装服务端依赖
	PhaseWebDeps     = "web_deps"     // 安装前端依赖
	PhaseMigrating   = "migrating"    // 执行数据迁移
	PhaseFiles       = "files"        // 复制/移动文件
	PhaseBootstrap   = "bootstrap"    // webBootstrap 注入
	PhaseRouter      = "router"       // router 空白导入
	PhaseHook        = "hook"         // 安装/卸载钩子
	PhaseEnable      = "enable"       // 启用钩子（安装/更新完成后紧接执行）
	PhaseRuntime     = "runtime"      // 保存 .runtime
	PhasePrebuild    = "prebuild"     // 预编译校验
	PhaseWaitRestart = "wait_restart" // 等待服务重编译
	PhaseFailed      = "failed"
)

// 失败操作类型（Info.FailedOperation）区分失败来自哪次操作
const (
	FailedOperationInstall   = "install"
	FailedOperationDisable   = "disable"
	FailedOperationUninstall = "uninstall"
)

// 目录与文件名常量
const (
	RootDir        = "plugin"
	BackupsDir     = "plugin/backups" // BackupsDir 操作快照、上传/市场包留档与插件覆盖过的项目文件原件备份
	LogDir         = "plugin/.logs"   // LogDir 构建与运行日志：纯派生数据，随 plugin/.gitignore 排除在版本控制之外
	InfoFileName   = "info.yaml"
	ConfigFileName = "config.yaml"
	StubFileName   = "webBootstrap.stub"
	RuntimeName    = ".runtime"
)

// stateMu 保护 info.yaml 的读取-修改-写入序列（单机部署下的并发锁）
var stateMu sync.Mutex

// Info info.yaml：插件元信息与唯一状态源
type Info struct {
	UID       string `yaml:"uid" json:"uid"`
	Title     string `yaml:"title" json:"title"`
	Intro     string `yaml:"intro" json:"intro"`
	Author    string `yaml:"author" json:"author"`
	Version   string `yaml:"version" json:"version"`
	State     int    `yaml:"state" json:"state"`
	UpdatedAt string `yaml:"updated_at" json:"updated_at"`

	// Phase / Error / InitializeOperation / FromVersion 都是运行期字段：空值不写入 info.yaml，
	// 任务结束或失败恢复后对应字段自动从文件中消失。
	Phase               string `yaml:"phase,omitempty" json:"phase"`
	Error               string `yaml:"error,omitempty" json:"error"`
	InitializeOperation string `yaml:"initialize_operation,omitempty" json:"initialize_operation"`
	FromVersion         string `yaml:"from_version,omitempty" json:"from_version"`

	// FailedOperation 记录失败来自哪次操作（install/disable/uninstall），前端据此展示对应的重试动作；
	// 操作重新开始或成功时清空。空值按安装失败处理。
	FailedOperation string `yaml:"failed_operation,omitempty" json:"failed_operation"`
}

// LoadInfo 读取插件 info.yaml
func LoadInfo(uid string) (*Info, error) {
	path := filepath.Join(PluginDir(uid), InfoFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("插件 %s 缺少 %s，目录可能被非插件文件占用", uid, InfoFileName)
		}
		return nil, err
	}
	var info Info
	if err := yaml.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if info.UID == "" {
		info.UID = uid
	}
	// 版本号提前归一化（v1.0.0 / 1.0.0 → v1.0.0），列表、更新比较、.runtime 等均使用归一化结果
	info.Version = NormalizeVersion(info.Version)
	return &info, nil
}

// IsEnabled 查询插件是否处于可用状态
func IsEnabled(uid string) bool {
	info, err := LoadInfo(uid)
	return err == nil && info.State == StateInstalled
}

// SaveInfo 原子写入 info.yaml（先写 tmp 再 rename，保证 Rebuilding 在 Resume 之前落盘）
func SaveInfo(uid string, info *Info) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	return saveInfoLocked(uid, info)
}

func saveInfoLocked(uid string, info *Info) error {
	dir := PluginDir(uid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	info.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	data, err := yaml.Marshal(info)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, InfoFileName), data, 0o644)
}

// writeFileAtomic 先写同目录临时文件再改名，避免进程中途退出留下半截内容。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return replaceFile(tmp, path)
}

// replaceFile 用临时文件覆盖目标；Windows 上目标被占用导致 rename 失败时，退回「先删再改名」。
func replaceFile(tmp, path string) error {
	if err := os.Rename(tmp, path); err == nil {
		return nil
	}
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("原子写入 %s 失败: %w", path, err)
	}
	return nil
}

// Mutate 在锁内完成「读取 → 修改 → 原子写回」，供状态流转统一使用
func Mutate(uid string, fn func(*Info) error) (*Info, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	info, err := LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	if err := fn(info); err != nil {
		return nil, err
	}
	if err := saveInfoLocked(uid, info); err != nil {
		return nil, err
	}
	return info, nil
}

// List 扫描 plugin 目录返回全部插件；目录存在但缺少 info.yaml 时标记为 DirectoryOccupied
func List() ([]*Info, error) {
	entries, err := os.ReadDir(RootDir)
	if os.IsNotExist(err) {
		return []*Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := make([]*Info, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "backups" {
			continue
		}
		uid := e.Name()
		info, err := LoadInfo(uid)
		if err != nil {
			info = &Info{UID: uid, Title: uid, State: StateDirectoryOccupied, Phase: PhaseFailed, Error: err.Error()}
		}
		list = append(list, info)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UID < list[j].UID })
	return list, nil
}
