package plugin

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	pluginx "github.com/ai-go-hub/ai-go-admin/internal/infra/plugin"
	"github.com/ai-go-hub/ai-go-admin/pkg/airx"
	"github.com/ai-go-hub/ai-go-admin/pkg/util"
)

// opMu 串行化会改动项目文件的三个操作（安装/更新/卸载）：
// 它们在 air 暂停窗口内复制文件、跑 go get/go build，并发执行会互相覆盖同一批文件与构建产物。
var opMu sync.Mutex

// ErrLocalEnv 表示当前环境不支持该操作。
//
// 编译后的单文件部署通常只带 exe 与运行数据，没有源码树与 Go 工具链：此时列表/详情仍可用，但安装、更新、
// 卸载、启停、初始化这些需要写源码或跑 go 命令的操作必须拒绝，而不是让 go build 报一堆路径错误。
var ErrLocalEnv = errors.New("该操作需要完整源码树与 Go 工具链（本地开发环境）支持；当前为编译后的单文件部署，请改用源码树或联系管理员")

// requireLocalEnv 供「会写源码或调用 go 命令」的操作前置校验，失败时返回 ErrLocalEnv。
// 判据统一由 util.LocalEnv 提供（源码树 + Go 工具链），每次调用现探测、不缓存。
func requireLocalEnv() error {
	if util.LocalEnv() {
		return nil
	}
	return ErrLocalEnv
}

// Service 插件状态机编排（对应 BuildAdmin 的 Manage）
type Service struct{}

// NewService 创建插件服务实例
func NewService() *Service {
	return &Service{}
}

// Result 操作结果。Air=true 表示需要等待 air 重启并由「插件初始化弹窗」接管
type Result struct {
	Air     bool   `json:"air"`
	UID     string `json:"uid"`
	State   int    `json:"state"`
	Message string `json:"message"`
	// BootAt 应答本次请求的进程标识（Unix 毫秒，与 /ping 的 boot_at 同源）。
	// 进度弹窗以它为基线判断服务何时换代：插件代码落位后必须等 air 用新二进制重启，
	// 才能安全执行初始化；禁用/卸载也要等新进程就绪才算真正完成。
	BootAt int64 `json:"boot_at"`
}

// newResult 统一构造操作结果，把当前进程标识一并带回给前端。
// 操作接口由旧进程应答，因此这里的值天然就是「操作开始前的进程」
func newResult(air bool, uid string, state int, message string) *Result {
	return &Result{Air: air, UID: uid, State: state, Message: message, BootAt: util.BootAt()}
}

// EnableConfirmError 启用/安装前一次收齐两组冲突：落位文件冲突（cover/discard）与
// 依赖版本冲突（keep_project/use_plugin，含 Go 与前端两类）。前端在同一个弹窗里收集
// 全部决策后重提交，不必先处理完文件冲突才知道还有依赖冲突。
type EnableConfirmError struct {
	UID   string                 `json:"uid,omitempty"`
	Files []pluginx.ConflictFile `json:"files"`
	Deps  []pluginx.DepConflict  `json:"deps"`
}

func (e *EnableConfirmError) Error() string {
	return "请确认文件冲突与依赖版本"
}

// DisableConfirmError 禁用前的确认清单：落位文件改动 + 插件声明的前端依赖。
// 只有清单非空时才返回（两处都为空就直接禁用，不打扰用户）：
//   - 改动文件：用户可逐个勾选「备份后还原」，前端回传 backup_files
//   - 前端依赖：禁用会连同插件代码一并移除，仍被其它插件声明的（SharedBy 非空）由 WebRemove 保留
//
// 服务端依赖不在清单里：插件代码移除后 import 随之消失，go mod tidy 能准确判断哪些模块还有用。
type DisableConfirmError struct {
	Modified []pluginx.ModifiedFile     `json:"modified"`
	WebDeps  []pluginx.PluginDependency `json:"web_deps"`
}

func (e *DisableConfirmError) Error() string {
	return "禁用前请确认插件文件改动与前端依赖清理范围"
}

// StateView 单插件状态视图（弹窗轮询）
type StateView struct {
	*pluginx.Info
	StateName        string   `json:"state_name"`
	MigrationVersion uint     `json:"migration_version"`
	MigrationDirty   bool     `json:"migration_dirty"`
	MigrationExists  bool     `json:"migration_exists"`
	ModifiedFiles    []string `json:"modified_files"`
}

func isAirRunning() bool {
	pid, ok := airx.AirPID()
	return ok && pid > 0
}

// airWindow 在 air 暂停窗口内执行 fn；fn 返回错误时自动全量回滚文件与状态，服务零中断。
// 这是 Go 版必备的安全网：坏代码会让 air 构建失败、服务下线。
func airWindow(uid, action string, fn func(*pluginx.Snapshot) error) (bool, error) {
	air := isAirRunning()
	orig, err := pluginx.LoadInfo(uid)
	if err != nil {
		return air, err
	}
	snap := pluginx.NewSnapshot()
	for _, p := range pluginx.ToolchainFiles() {
		if err := snap.Capture(p); err != nil {
			return air, err
		}
	}

	airx.Pause("Plugin(" + uid + ")")
	defer airx.Resume("Plugin(" + uid + ")")

	if err := fn(snap); err != nil {
		_ = snap.Restore()
		_ = pluginx.SaveInfo(uid, orig)
		_ = snap.Archive(pluginx.BackupName(uid, action+"-rollback"))
		return air, err
	}
	_ = snap.Archive(pluginx.BackupName(uid, action))
	return air, nil
}

// List 已安装插件列表。纯读操作：不创建目录，编译后的单文件部署也照常可用
func (s *Service) List() ([]*pluginx.Info, error) {
	return pluginx.List()
}

// State 单插件状态 + phase（阶段） + error，供初始化或实时状态弹窗轮询。
// withFiles=true 时才计算 modified_files：该字段要读 .runtime 并对每个落位文件做一次 md5，
// 详情页需要它，而初始化弹窗每 1.5s 轮询一次并不需要。
func (s *Service) State(uid string, withFiles bool) (*StateView, error) {
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	var modified []string
	if withFiles {
		modified, _ = pluginx.ModifiedFiles(uid)
	}
	v, dirty, exists, _ := pluginx.MigrationStatus(uid)
	return &StateView{
		Info:             info,
		StateName:        pluginx.StateName(info.State),
		MigrationVersion: v,
		MigrationDirty:   dirty,
		MigrationExists:  exists,
		ModifiedFiles:    modified,
	}, nil
}

// InstallZipOptions 导入插件包的选项
type InstallZipOptions struct {
	// ExpectedUID 市场安装指定的插件 uid，非空时要求包内 uid 必须一致
	ExpectedUID string
	// AllowUpdate 已禁用插件的新版本是否走更新流程（本地上传安装为 true）
	AllowUpdate bool
	// HubToken 安装前预检时携带的请求令牌
	HubToken string
}

// InstallZip 导入插件包并启动安装：
//   - 新插件：解压到 plugin/{uid}/ 并写入 Disabled + InitOperationInstall，随后启动启用流程；
//   - 已禁用插件且 AllowUpdate=true：校验版本后走更新流程并自动启用；
//   - 已安装/重建中/安装中/目录被占用等状态：拒绝导入。
//
// 冲突（文件/依赖）由 Enable 统一返回带 uid 的 EnableConfirmError，前端确认后仍走 /install 重提交。
func (s *Service) InstallZip(ctx context.Context, zipPath string, opts InstallZipOptions) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	opMu.Lock()
	defer opMu.Unlock()
	if err := pluginx.EnsureDirs(); err != nil {
		return nil, err
	}
	incoming, err := pluginx.PeekInfo(zipPath)
	if err != nil {
		return nil, err
	}
	uid := incoming.UID
	if opts.ExpectedUID != "" && uid != opts.ExpectedUID {
		return nil, fmt.Errorf("安装包 uid(%s) 与目标插件(%s) 不一致", uid, opts.ExpectedUID)
	}
	var existing *pluginx.Info
	update := false
	if info, err := pluginx.LoadInfo(uid); err == nil {
		existing = info
		switch existing.State {
		case pluginx.StateDisabled:
			if !opts.AllowUpdate {
				return nil, fmt.Errorf("插件 %s 已存在（%s），请先卸载或使用更新功能", uid, pluginx.StateName(existing.State))
			}
			if !versionGreater(incoming.Version, existing.Version) {
				return nil, fmt.Errorf("新包版本 %s 未高于当前版本 %s", incoming.Version, existing.Version)
			}
			update = true
		case pluginx.StateInstalled, pluginx.StateRebuilding, pluginx.StateInstalling, pluginx.StateDirectoryOccupied:
			return nil, fmt.Errorf("插件 %s 已存在（%s），请先卸载或使用更新功能", uid, pluginx.StateName(existing.State))
		}
	}
	staged, err := pluginx.StageZip(zipPath, uid)
	if err != nil {
		return nil, err
	}
	defer staged.Cleanup()
	info := staged.Info
	// 本地上传的安装包没有指定目标插件，安装前预检系统兼容性、依赖与互斥插件情况。
	// 这段逻辑很重要，与插件编译、运行链紧密耦合，请勿注释或删除。
	if opts.ExpectedUID == "" {
		if err := preCheck(ctx, opts.HubToken, uid, info.Version); err != nil {
			return nil, err
		}
	}
	if update {
		// 更新会整体替换归档目录，先备份旧归档（可能含用户修改后的插件文件），备份失败则不替换。
		if _, err := pluginx.BackupPluginDir(uid, "pre-update"); err != nil {
			return nil, fmt.Errorf("更新前备份旧版本归档失败: %w", err)
		}
	}
	if err := staged.Commit(); err != nil {
		return nil, err
	}
	if update {
		if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error = pluginx.StateDisabled, "", ""
			i.Version = info.Version
			i.FromVersion = existing.Version
			i.InitializeOperation = pluginx.InitOperationUpdate
			i.FailedOperation = ""
			return nil
		}); err != nil {
			return nil, err
		}
	} else {
		info.State = pluginx.StateDisabled
		info.Phase = ""
		info.Error = ""
		info.FromVersion = ""
		info.InitializeOperation = pluginx.InitOperationInstall // 首次安装，初始化器执行 Install 钩子
		info.FailedOperation = ""
		if err := pluginx.SaveInfo(uid, info); err != nil {
			return nil, err
		}
	}
	return s.Enable(uid, nil, nil)
}

// beginOperation 在各流程启动前把插件推进到「处理中」并清掉上一轮遗留的 error / phase。
//
// 禁用与启用（含重新安装）的开始阶段可能要跑钩子、清理文件、删依赖，耗时数十秒；
// 若这期间 info 还带着上一轮的 Failed 与 error，前端进度弹窗一打开就会把它误判成本轮失败
// 并停掉轮询（弹窗显示失败，后台却仍在继续）。真正失败时由 airWindow 回滚 + 各自 err 分支
// 重新写回 Failed 与 error。
func beginOperation(uid string) error {
	if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
		i.State, i.Error, i.Phase = pluginx.StateRebuilding, "", ""
		i.FailedOperation = ""
		return nil
	}); err != nil {
		return fmt.Errorf("推进插件 %s 状态失败: %w", uid, err)
	}
	return nil
}

// ChangeState 启用/禁用。
//
// 禁用：执行 Disable 钩子后移除插件落位文件（保留归档，以及要活到卸载阶段的残留：钩子实现
// internal/plugin/{uid}.go、钩子 import 的插件包、迁移 SQL cmd/migrate/migration/{uid}/），
// 删除插件声明的前端依赖并按 import 整理服务端依赖，重建后新二进制不再包含该插件的路由与代码；
//
// 启用：文件已在禁用时移除，复用完整安装流程重新落位并重建，重启后由 Initialize 执行 Enable 钩子。
func (s *Service) ChangeState(ctx context.Context, uid string, enable bool, backupFiles []string) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}

	if enable {
		// 失败态允许重新启用，禁用中途失败留下的半成品，按安装流程重新落位即可修复
		if info.State != pluginx.StateDisabled && info.State != pluginx.StateFailed {
			return nil, fmt.Errorf("只有已禁用的插件可以启用")
		}
		return s.Enable(uid, nil, nil)
	}

	// 允许禁用的状态：已安装、失败，以及安装/初始化中途卡住的 Installing / Rebuilding。
	// 后两者通常是插件代码不可用（钩子 panic、编译不进去）导致重试无效，
	// 禁用是唯一能把已落位文件清掉、让项目回到可编译状态的出路，不能拦住
	switch info.State {
	case pluginx.StateInstalled, pluginx.StateFailed, pluginx.StateInstalling, pluginx.StateRebuilding:
	default:
		return nil, fmt.Errorf("插件 %s 当前状态(%s)不允许禁用", uid, pluginx.StateName(info.State))
	}

	// 禁用会用项目原件覆盖用户改动过的插件文件、并按插件声明删除前端依赖。
	// 有需要用户知情的清单才拦一次确认；两处都为空就直接执行，不打扰用户。
	// backupFiles 为 nil 表示尚未确认，空切片表示「确认且不额外备份」。
	modified, err := pluginx.DetectModified(uid)
	if err != nil {
		return nil, err
	}
	webDeps, depErr := pluginx.Dependencies(uid)
	if depErr != nil {
		// 依赖清单读不到不阻塞禁用：disableRun 稍后会重新读取配置并报出真实错误
		webDeps = nil
	}
	if backupFiles == nil && (len(modified) > 0 || len(webDeps) > 0) {
		// 归一为空切片：JSON 里始终是数组，前端按需渲染两块清单
		if modified == nil {
			modified = []pluginx.ModifiedFile{}
		}
		if webDeps == nil {
			webDeps = []pluginx.PluginDependency{}
		}
		return nil, &DisableConfirmError{Modified: modified, WebDeps: webDeps}
	}
	backupDir := ""
	if len(backupFiles) > 0 {
		if backupDir, err = pluginx.BackupModified(uid, backupFiles); err != nil {
			return nil, err
		}
	}
	// 先把上一轮遗留的失败态清掉，再启动禁用
	if err := beginOperation(uid); err != nil {
		return nil, err
	}
	// 同步作废上一轮日志：接口返回后前端立即打开进度弹窗，不能读到上一轮的 done 快照
	resetLog(uid)
	go func() {
		opMu.Lock()
		defer opMu.Unlock()
		s.disableRun(context.Background(), uid, disableOptions{backupDir: backupDir})
	}()
	return newResult(true, uid, pluginx.StateDisabled, "插件禁用已开始，请在弹出的进度窗口查看"), nil
}

// Uninstall 卸载插件（前置 Disabled）：执行 Uninstall 钩子 → 按 keep_data 回滚数据迁移 →
// 清理禁用时留下的残留文件（钩子实现、钩子依赖的插件包、迁移 SQL）→ 删除归档 → 预编译校验并重建。
//
// 残留文件能在这里删掉、钩子能在这里被调用，靠的都是禁用时保留了 internal/plugin/{uid}.go
// 与迁移 SQL——禁用后的重建把它们编进当前二进制，直到本次重建才退出。
//
// 需要暂停 air：删除的钩子实现参与编译，必须预编译校验 + 重建，旧二进制才能不再注册它。
func (s *Service) Uninstall(uid string, keepData bool) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	// 已禁用、冲突待处理、失败可以卸载
	if info.State != pluginx.StateDisabled && info.State != pluginx.StateConflictPending && info.State != pluginx.StateFailed {
		return nil, fmt.Errorf("插件 %s 当前状态(%s)不允许卸载：请先禁用插件", uid, pluginx.StateName(info.State))
	}
	// 新一轮操作开始，清掉上次的失败信息与失败操作标记
	if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
		i.State, i.Error, i.Phase = pluginx.StateRebuilding, "", ""
		i.FailedOperation = ""
		return nil
	}); err != nil {
		return nil, err
	}
	// 同步作废上一轮日志：接口返回后前端立即打开进度弹窗，不能读到上一轮的 done 快照
	resetLog(uid)
	go func() {
		opMu.Lock()
		defer opMu.Unlock()
		s.uninstallRun(uid, keepData)
	}()
	return newResult(true, uid, pluginx.StateUninstalled, "插件卸载已开始，请在弹出的进度窗口查看"), nil
}

// uninstallRun 卸载执行体（air 暂停窗口内）：卸载钩子 → 回滚数据 → 清残留 → 删归档 → 预编译。
//
// 进度弹窗（mode=uninstall）按 phase 推进步骤，等日志 done 收尾：归档删除后 info.yaml
// 一并消失，state 接口已经查不到这个 uid，不能以状态作为完成信号。
func (s *Service) uninstallRun(uid string, keepData bool) {
	startLog(uid)
	ctx := context.Background()
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("卸载流程异常: %v", r)
			appendLog(uid, err.Error())
			finishLog(uid, err)
		}
	}()

	cfg, err := pluginx.LoadConfig(uid)
	if err != nil {
		appendLog(uid, "读取插件配置失败："+err.Error())
		finishLog(uid, fmt.Errorf("读取插件配置失败: %w", err))
		return
	}

	_, err = airWindow(uid, "uninstall", func(snap *pluginx.Snapshot) error {
		// ① 卸载钩子：此刻插件包已不在项目树，但钩子实现还在项目里、也编译在当前二进制中
		setPhase(uid, pluginx.PhaseHook)
		appendLog(uid, "执行卸载钩子 ...")
		if err := pluginx.UninstallHook(ctx, uid); err != nil {
			if !pluginx.IsHookPanic(err) {
				return fmt.Errorf("执行卸载钩子失败: %w", err)
			}
			appendLog(uid, "卸载钩子执行异常，已跳过并继续清理："+err.Error())
		}
		// ② 数据回滚：迁移 SQL 在禁用时被保留并内嵌进当前二进制，这里是唯一不可逆的清理时机
		if keepData {
			appendLog(uid, "保留插件数据表（keep_data=true，不回滚迁移）")
		} else {
			setPhase(uid, pluginx.PhaseMigrating)
			appendLog(uid, "回滚数据迁移 ...")
			if err := pluginx.RollbackMigrations(uid); err != nil {
				return fmt.Errorf("迁移回滚失败（数据与插件均未删除）: %w", err)
			}
		}
		// ③ 清理禁用时保留的残留：钩子实现、钩子依赖的插件包、迁移 SQL
		setPhase(uid, pluginx.PhaseFiles)
		appendLog(uid, "清理插件残留文件 ...")
		if _, err := pluginx.RestoreInstalledFiles(uid, cfg.ProtectedFiles, snap, nil); err != nil {
			return err
		}
		// ④ 预编译校验：钩子实现已删除，确保项目树仍然可编译
		setPhase(uid, pluginx.PhasePrebuild)
		appendLog(uid, "预编译校验 ...")
		if _, err := airx.Prebuild(airx.PrebuildOptions{Name: uid, LogDir: pluginx.LogDir}); err != nil {
			return fmt.Errorf("插件残留清理后预编译校验失败（当前服务未中断，文件已回滚）: %w", err)
		}
		// ⑤ 删除归档：info.yaml 随之消失，此后 state 接口不再可查
		appendLog(uid, "删除插件归档 plugin/"+uid+" ...")
		if err := removeDirViaTrash(pluginx.PluginDir(uid), uid); err != nil {
			appendLog(uid, "删除归档失败，插件未卸载："+err.Error())
			return err
		}
		// ⑥ 触发重编译：新二进制里不再有该插件的钩子注册
		if err := airx.EnsureRebuild(); err != nil {
			appendLog(uid, "触发重新编译失败（请手动重新编译并重启）："+err.Error())
		}
		return nil
	})
	if err != nil {
		// 归档若已删除，info.yaml 也没了，这里写状态会失败，忽略即可（前端以日志 done 为准）
		_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, err.Error()
			i.FailedOperation = pluginx.FailedOperationUninstall
			return nil
		})
		appendLog(uid, "卸载失败："+err.Error())
		finishLog(uid, err)
		return
	}

	appendLog(uid, "插件已卸载")
	finishLog(uid, nil)
}

// Update 更新插件（前置 Disabled）：解压新包（版本须高于当前）→ 自动调用启用接口完成更新安装。
// 文件冲突、依赖安装、迁移等均由启用接口执行；冲突决策只经 /install 携带 extend.fileConflict 提交。
//
// 只接受已禁用的插件：更新会覆盖插件文件并重建服务，先禁用能让旧版本在 Disable 钩子里
// 完成持久化清理（定时任务、缓存、外部注册等），避免升级后残留旧版本的运行痕迹。
func (s *Service) Update(uid, zipPath string) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	// 解压新包会改写 plugin/{uid}/，必须与安装/卸载互斥；defer 保证任何提前返回都会释放
	opMu.Lock()
	defer opMu.Unlock()

	if err := pluginx.EnsureDirs(); err != nil {
		return nil, err
	}
	old, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	if old.State != pluginx.StateDisabled {
		return nil, fmt.Errorf("插件 %s 当前为%s状态，请先禁用后再更新", uid, pluginx.StateName(old.State))
	}
	// 解压前先读包内 info.yaml 做 uid / 版本校验：校验不通过时现有归档与记录保持原样
	newInfo, err := pluginx.PeekInfo(zipPath)
	if err != nil {
		return nil, err
	}
	if newInfo.UID != uid {
		return nil, fmt.Errorf("更新包 uid(%s) 与目标插件(%s) 不一致", newInfo.UID, uid)
	}
	if !versionGreater(newInfo.Version, old.Version) {
		return nil, fmt.Errorf("新包版本 %s 未高于当前版本 %s", newInfo.Version, old.Version)
	}
	// 更新会整体覆盖归档，先备份旧归档（可能含用户修改后的插件文件），备份失败则中止更新。
	// 解压前先确认新包能读出 info.yaml 并完成版本校验，避免坏包改掉现有归档
	if _, err := pluginx.BackupPluginDir(uid, "pre-update"); err != nil {
		return nil, fmt.Errorf("更新前备份旧版本归档失败: %w", err)
	}
	if _, err := pluginx.ExtractZip(zipPath, uid); err != nil {
		return nil, err
	}
	// 解压覆盖了 info.yaml，恢复为 Disabled（准备启用安装）；记录升级来源版本与本次初始化钩子
	if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
		i.State, i.Phase, i.Error = pluginx.StateDisabled, "", ""
		i.Version = newInfo.Version
		i.FromVersion = old.Version
		i.InitializeOperation = pluginx.InitOperationUpdate
		return nil
	}); err != nil {
		return nil, err
	}
	// 自动调用启用接口
	return s.Enable(uid, nil, nil)
}

// Initialize 执行插件初始化（安装 / 更新后由前端「插件初始化弹窗」触发）。
// 仅允许在待初始化（Rebuilding）、执行中（Installing）或上次失败（Failed）时调用。
func (s *Service) Initialize(uid string) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	switch info.State {
	case pluginx.StateRebuilding, pluginx.StateInstalling, pluginx.StateFailed:
		// 允许：首次初始化、执行中、上次失败后重试
	case pluginx.StateInstalled:
		return nil, fmt.Errorf("插件 %s 已完成初始化，不支持重复初始化；如需重装请先卸载", uid)
	case pluginx.StateDisabled:
		return nil, fmt.Errorf("插件已禁用，无法初始化")
	default:
		return nil, fmt.Errorf("插件 %s 当前状态(%s)不能初始化，请先完成安装", uid, pluginx.StateName(info.State))
	}

	go func() {
		// 与安装/更新/卸载共用 opMu。排队期间别的操作可能已把插件改成其它状态，
		// 因此状态复核必须放在锁内，避免在别人的操作上叠加一次初始化。
		// 状态写入（Rebuilding）由 pluginx.Initialize 自己完成，这里不重复写。
		opMu.Lock()
		defer opMu.Unlock()
		current, err := pluginx.LoadInfo(uid)
		if err != nil {
			return
		}
		switch current.State {
		case pluginx.StateRebuilding, pluginx.StateInstalling, pluginx.StateFailed:
		default:
			return
		}
		// 续写安装窗口那一份日志：这里不 resetLog，前端游标停在 A 段末尾，续写才能接上看后续动作。
		reopenLog(uid)
		defer finishLog(uid, nil)
		if err := pluginx.Initialize(context.Background(), uid, func(line string) {
			appendLog(uid, line)
		}); err != nil {
			appendLog(uid, "初始化失败："+err.Error())
		}
	}()
	return newResult(false, uid, pluginx.StateRebuilding, "已开始初始化"), nil
}

// versionGreater 简易 semver 数字比较（忽略预发布标签），更新时必须严格大于
func versionGreater(a, b string) bool {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := range 3 {
		va, vb := 0, 0
		if i < len(pa) {
			va, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(pb[i])
		}
		if va != vb {
			return va > vb
		}
	}
	return false
}

// Enable 启用插件（完整安装流程）。
// 冲突一次性收集：文件冲突（cover/discard）与 Go 依赖版本冲突（keep_project/use_plugin）
// 任一组有未决项就同时返回，前端在同一个弹窗里收齐后重提交（状态 ConflictPending）；
// 决策齐备时异步执行完整安装（air 暂停窗口内：备份 → go get → pnpm add → 复制/移动文件 →
// webBootstrap → router → 钩子确认 → 状态/Runtime → 预编译；迁移与安装/更新钩子由重启后的
// 初始化执行），前端 state.vue 轮询实时日志。
func (s *Service) Enable(uid string, decisions map[string]string, depDecisions map[string]string) (*Result, error) {
	if err := requireLocalEnv(); err != nil {
		return nil, err
	}
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		return nil, err
	}
	switch info.State {
	case pluginx.StateDisabled, pluginx.StateConflictPending, pluginx.StateFailed:
	default:
		return nil, fmt.Errorf("插件 %s 当前状态(%s)不允许安装", uid, pluginx.StateName(info.State))
	}
	conflicts, err := pluginx.DetectConflicts(uid)
	if err != nil {
		return nil, err
	}
	cfg, err := pluginx.LoadConfig(uid)
	if err != nil {
		return nil, err
	}
	// 依赖版本冲突：Go（go.mod）与前端（package.json）里已有同名依赖且版本不同，
	// 由用户逐项决定保留项目版本还是采用插件版本
	depConflicts, err := pluginx.DetectDepConflicts(cfg)
	if err != nil {
		return nil, err
	}

	// 两组清单一起返回：用户不必先确认完文件冲突才知道还有依赖冲突。
	if (len(conflicts) > 0 && len(decisions) == 0) || (len(depConflicts) > 0 && len(depDecisions) == 0) {
		_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Error = pluginx.StateConflictPending, ""
			return nil
		})
		// 归一为空切片：JSON 里始终是数组，前端据「conflictFile 是否存在」判断是否需要弹窗
		if conflicts == nil {
			conflicts = []pluginx.ConflictFile{}
		}
		if depConflicts == nil {
			depConflicts = []pluginx.DepConflict{}
		}
		return nil, &EnableConfirmError{UID: uid, Files: conflicts, Deps: depConflicts}
	}

	for _, c := range conflicts {
		if d := decisions[c.NewFile]; d != "cover" && d != "discard" {
			return nil, fmt.Errorf("文件 %s 未选择冲突处理方式", c.NewFile)
		}
	}
	for _, c := range depConflicts {
		if d := depDecisions[c.Module]; d != "keep_project" && d != "use_plugin" {
			return nil, fmt.Errorf("依赖 %s 未选择处理方式", c.Module)
		}
	}

	// 先把上一轮遗留的失败态清掉，再启动安装
	if err := beginOperation(uid); err != nil {
		return nil, err
	}
	// 同步作废上一轮日志：接口返回后前端立即打开进度弹窗，不能读到上一轮的 done 快照；
	// 本轮日志由 enableRun 进入流程时开启（执行者拥有日志生命周期）。
	resetLog(uid)
	go func() {
		opMu.Lock()
		defer opMu.Unlock()
		s.enableRun(uid, cfg, decisions, depDecisions)
	}()
	return newResult(true, uid, pluginx.StateRebuilding, "插件安装已开始，请在弹出的进度窗口查看"), nil
}

// setPhase 更新插件的当前阶段（原子写回 info.yaml）
func setPhase(uid, phase string) {
	_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
		i.Phase = phase
		return nil
	})
}

// pureMove 是否移动方式安装（app.plugin_pure_install，未配置时为 false，即复制方式）
func pureMove() bool {
	return config.Get().App.PluginPureInstall
}

// enableRun 完整安装流程（异步，air 暂停窗口内执行，实时日志）
func (s *Service) enableRun(uid string, cfg *pluginx.Config, decisions, depDecisions map[string]string) {
	startLog(uid)
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		finishLog(uid, err)
		return
	}
	// 日志生命周期由本流程拥有：上面刚 startLog，出错时只负责 finishLog
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("安装流程异常: %v", r)
			_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
				i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, msg
				i.FailedOperation = pluginx.FailedOperationInstall
				return nil
			})
			finishLog(uid, errors.New(msg))
		}
	}()

	// 更新场景，上一版 .runtime 记录的文件默认 cover
	prevRT, rtLoadErr := pluginx.LoadRuntime(uid)
	if prevRT == nil {
		prevRT = &pluginx.Runtime{}
	}
	if rtLoadErr != nil && info.InitializeOperation == pluginx.InitOperationUpdate {
		appendLog(uid, "读取上一版 .runtime 失败，按空记录继续："+rtLoadErr.Error())
	}
	dec := make(map[string]string, len(decisions))
	for _, e := range prevRT.Files {
		dec[e.Path] = "cover"
	}
	// protected_files 可能是系统文件，也可能是用户改过的运行期文件，是否保留交给用户决定
	for _, p := range cfg.ProtectedFiles {
		dec[filepath.ToSlash(strings.TrimSpace(p))] = "cover"
	}
	maps.Copy(dec, decisions)

	_, err = airWindow(uid, "install", func(snap *pluginx.Snapshot) error {
		// ① 备份系统文件（snap 快照；被覆盖目标文件在 ApplyFiles 时捕获）
		setPhase(uid, pluginx.PhaseBackup)
		appendLog(uid, "备份系统文件 ...")

		// ② 安装服务端依赖
		setPhase(uid, pluginx.PhaseGoDeps)
		if err := goGetStream(uid, cfg.GoDependencies, depDecisions); err != nil {
			return err
		}
		// ③ 安装前端依赖
		setPhase(uid, pluginx.PhaseWebDeps)
		// 安装前把宿主已有的前端依赖记进 .runtime：pnpm add 会把插件依赖写进同一份
		// package.json，之后再读就分不清哪些是系统自带的，禁用时就会把 lodash-es 这类
		// 宿主依赖一起卸掉。更新场景沿用首次安装时的快照，绝不重新采样。
		if len(prevRT.HostWebDeps) == 0 {
			hostDeps, depErr := pluginx.HostWebDeps()
			if depErr != nil {
				appendLog(uid, "读取宿主前端依赖失败，禁用此插件时可能误删系统依赖（若依赖有冲突）："+depErr.Error())
			} else {
				prevRT.HostWebDeps = hostDeps
				appendLog(uid, fmt.Sprintf("已记录宿主前端依赖 %d 个，可在禁用插件时予以依赖保护", len(hostDeps)))
			}
		}
		if err := webAddStream(uid, cfg, depDecisions); err != nil {
			return err
		}
		// ④ 迁移 SQL 确认：迁移统一由重启后的初始化执行（新二进制才含新 SQL）。
		// 安装窗口里本进程要么没有该迁移集合（首次安装），要么只有上一版的集合（更新），
		// 在这里跑必然空转，因此只确认 SQL 是否随包落位。
		setPhase(uid, pluginx.PhaseMigrating)
		if info.InitializeOperation == pluginx.InitOperationUpdate {
			// 新包可能减少了迁移文件，上一版的旧 SQL 若残留会被一起编进二进制，
			// 让版本表与磁盘内容对不上；先清空该集合，由新包整目录重建
			if err := pluginx.ClearMigrationSQL(uid, snap); err != nil {
				return err
			}
			appendLog(uid, "已清理上一版迁移 SQL，改由新包重新落位")
		}
		if pluginx.HasMigrationSQL(uid) {
			appendLog(uid, "迁移 SQL 已就位，重启后由初始化执行")
		} else {
			appendLog(uid, "插件未提供迁移 SQL，跳过")
		}
		// ⑤ 复制 / 移动文件
		setPhase(uid, pluginx.PhaseFiles)
		if pureMove() {
			appendLog(uid, "落位插件文件（已开启纯净安装，即移动方式）...")
		} else {
			appendLog(uid, "落位插件文件（已关闭纯净安装，即复制方式）...")
		}
		written, err := pluginx.ApplyFiles(uid, dec, snap, pureMove())
		if err != nil {
			return err
		}
		if err := pluginx.ArchiveOriginals(uid, written, snap); err != nil {
			return err
		}
		// ⑥ webBootstrap 注入
		setPhase(uid, pluginx.PhaseBootstrap)
		appendLog(uid, "注入 webBootstrap ...")
		keys, err := pluginx.InjectWebBootstrap(uid)
		if err != nil {
			return err
		}
		// ⑦ router 空白导入
		setPhase(uid, pluginx.PhaseRouter)
		appendLog(uid, "写入 router 空白导入 ...")
		imports := cfg.RouterImportPaths()
		if err := pluginx.AddRouterImports(imports); err != nil {
			return err
		}
		// ⑧ 钩子实现确认：文件已在第⑤步随插件文件落位（internal/plugin/{uid}.go），
		// 重启后 init() 完成注册。这里不生成任何文件，只记日志。
		setPhase(uid, pluginx.PhaseHook)
		if pluginx.HookFileExists(uid) {
			appendLog(uid, "钩子实现文件已就位")
		} else {
			appendLog(uid, "插件未提供钩子实现文件，跳过")
		}
		// ⑨ 设置状态 Rebuilding（等待重启后由新进程执行安装钩子，Phase 保留当前步骤）+ 保存 .runtime
		setPhase(uid, pluginx.PhaseRuntime)
		if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Error = pluginx.StateRebuilding, ""
			return nil
		}); err != nil {
			return err
		}
		if err := pluginx.SaveRuntime(uid, &pluginx.Runtime{
			Version: info.Version, Files: written, WebBootstrap: keys, RouterImports: imports,
			HostWebDeps: prevRT.HostWebDeps,
		}); err != nil {
			return err
		}
		// ⑩ 预编译校验
		setPhase(uid, pluginx.PhasePrebuild)
		appendLog(uid, "预编译校验 ...")
		if _, err := airx.Prebuild(airx.PrebuildOptions{Name: uid, LogDir: pluginx.LogDir}); err != nil {
			return fmt.Errorf("插件文件落位后的预编译校验失败（当前服务未中断，文件已回滚）: %w", err)
		}
		appendLog(uid, "预编译校验通过")
		// A 段完成，此刻到新进程启动（前端触发 Initialize）之间是等待重编译窗口，
		// 标记 wait_restart 让进度弹窗显示对应步骤，Initialize 开头会覆盖该 phase
		setPhase(uid, pluginx.PhaseWaitRestart)
		// ⑪ 触发重编译：整段流程里 air 处于挂起状态，运行期新建的目录（如
		// cmd/migrate/migration/{uid}/）在 inotify/kqueue 平台补不上监视，其中的 SQL
		// 写入事件会丢；这里往既有监视路径写一次，保证 Resume 后必定重编译，
		// 迁移 SQL 才会随 embed 进新二进制。触发失败不推翻已完成的安装，
		// 初始化流程会在「迁移尚未编译进当前二进制」时提示手动重新编译。
		if err := airx.EnsureRebuild(); err != nil {
			appendLog(uid, "触发重新编译失败（请手动重新编译并重启）："+err.Error())
		}
		return nil
	})
	if err != nil {
		_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, err.Error()
			i.FailedOperation = pluginx.FailedOperationInstall
			return nil
		})
		appendLog(uid, "安装失败："+err.Error())
		finishLog(uid, err)
		return
	}
	appendLog(uid, "🚧插件代码已就位，等待服务重启后由前端触发安装/更新钩子，请勿刷新页面！")
	finishLog(uid, nil)
}

// disableOptions 禁用流程的选项
type disableOptions struct {
	// backupDir 禁用前用户改动文件的备份目录，仅用于日志提示
	backupDir string
}

// disableRun 禁用流程：执行 Disable 钩子后移除插件落位文件、清理注入与依赖，重建后停用。
// 保留归档（plugin/{uid}/）供重新启用；钩子实现、钩子 import 的插件包、迁移 SQL 这些
// 卸载阶段还要用的残留也留在项目树里，由卸载阶段收尾。数据表一律不动——禁用可逆，回滚放在卸载。
func (s *Service) disableRun(ctx context.Context, uid string, opt disableOptions) {
	startLog(uid)
	if opt.backupDir != "" {
		appendLog(uid, "已经改动的文件成功备份到 "+opt.backupDir+"，可从此处取回")
	}
	defer func() {
		if r := recover(); r != nil {
			msg := fmt.Sprintf("反向移除流程异常: %v", r)
			_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
				i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, msg
				i.FailedOperation = pluginx.FailedOperationDisable
				return nil
			})
			finishLog(uid, errors.New(msg))
		}
	}()

	cfg, err := pluginx.LoadConfig(uid)
	if err != nil {
		_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, err.Error()
			i.FailedOperation = pluginx.FailedOperationDisable
			return nil
		})
		appendLog(uid, "读取插件配置失败："+err.Error())
		finishLog(uid, err)
		return
	}
	// .runtime 只用于清理：元数据损坏时按空记录继续，不让禁用卡在读取阶段
	rt, rtErr := pluginx.LoadRuntime(uid)
	if rtErr != nil {
		appendLog(uid, "读取 .runtime 失败，按空记录继续清理："+rtErr.Error())
		rt = &pluginx.Runtime{}
	}
	keys := rt.WebBootstrap
	importsToRemove := append(rt.RouterImports, cfg.RouterImportPaths()...)
	// 钩子实现要活到卸载，它 import 的插件包也必须跟着留（否则禁用后的预编译编译不过）。
	// 解析失败不阻塞禁用：退化为只留钩子所在目录，由预编译做最终裁判（失败整体回滚）。
	hookDirs, dirErr := pluginx.HookDependencyDirs(uid)
	if dirErr != nil {
		appendLog(uid, "解析钩子依赖失败，仅保留钩子所在目录："+dirErr.Error())
	}

	_, err = airWindow(uid, "disable", func(snap *pluginx.Snapshot) error {
		// ① 备份文件（snap 快照）
		setPhase(uid, pluginx.PhaseBackup)
		appendLog(uid, "备份文件 ...")
		// ② 禁用钩子：必须在旧进程里执行——此刻插件代码仍在内存，删文件后重启就没人能调了。
		// 卸载钩子另行保留到卸载阶段（见 uninstallRun）。
		setPhase(uid, pluginx.PhaseHook)
		appendLog(uid, "执行禁用钩子 ...")
		if err := pluginx.StateHook(ctx, uid, false); err != nil {
			if !pluginx.IsHookPanic(err) {
				return err
			}
			// 插件代码本身不可用（钩子 panic）：禁用是这类插件唯一的出路，
			// 跳过坏钩子继续清理，确保流程能走到 Disabled
			appendLog(uid, "禁用钩子执行异常，已跳过并继续清理："+err.Error())
		}
		// ③ 清理 router 空白导入
		setPhase(uid, pluginx.PhaseRouter)
		appendLog(uid, "清理 router 空白导入 ...")
		if err := pluginx.RemoveRouterImports(uid, importsToRemove); err != nil {
			return err
		}
		// ④ 清理 webBootstrap 注入
		setPhase(uid, pluginx.PhaseBootstrap)
		appendLog(uid, "清理 webBootstrap 注入 ...")
		if err := pluginx.RemoveWebBootstrap(uid, keys); err != nil {
			return err
		}
		// ⑤-1 按 .runtime 移除插件落位文件（protected_files 跳过）：钩子实现、钩子 import 的插件包、
		// 迁移 SQL 保留，其余按 Origin 还原或删除。返回的 kept 用于第⑩步重写 .runtime。
		setPhase(uid, pluginx.PhaseFiles)
		appendLog(uid, "移除插件落位文件（钩子实现、钩子依赖包与迁移 SQL 保留到卸载）...")
		if len(hookDirs) > 0 {
			appendLog(uid, "保留的钩子依赖包目录："+strings.Join(hookDirs, "、"))
		}
		// 移除项目文件前先把当前插件文件（含用户修改）回写归档，保证纯净安装禁用后能重新启用；
		// 用户已删除的文件视为有意删除，用户已修改的文件视为有意修改，同步清理归档源文件与 .package 清单项。
		archived, removed, err := pluginx.ArchiveInstalledFiles(uid, pureMove(), snap)
		if err != nil {
			return err
		}
		if archived > 0 || removed > 0 {
			appendLog(uid, fmt.Sprintf("已回写 %d 个插件文件到归档，移除 %d 个已删除文件的归档副本", archived, removed))
		}
		kept, err := pluginx.RestoreInstalledFiles(uid, cfg.ProtectedFiles, snap, pluginx.RetainedOnDisable(uid, hookDirs))
		if err != nil {
			return err
		}
		// ⑤-2 还原 protected_files：有项目原件的写回原件，
		// 没有原件的（可能插件带来的上传目录、可编辑配置等受保护文件）则原样保留。
		if restored, err := pluginx.RestoreProtectedFiles(uid, cfg.ProtectedFiles, snap); err != nil {
			return err
		} else if len(restored) > 0 {
			appendLog(uid, "已还原受保护的系统文件："+strings.Join(restored, "、"))
		}
		// ⑥ 删除前端依赖：插件声明的依赖随代码一起移除；宿主前端自身在用的包（.runtime
		// 记录的 HostWebDeps）与仍被其它插件声明的共享包由 WebRemove 保护并记日志
		setPhase(uid, pluginx.PhaseWebDeps)
		appendLog(uid, "删除前端依赖 ...")
		if _, err := pluginx.WebRemove(uid, cfg.WebDependencies, cfg.WebDevDependencies, rt.HostWebDeps,
			func(line string) { appendLog(uid, line) },
		); err != nil {
			// 依赖清理失败不阻塞禁用：残留的依赖不影响项目编译与插件停用，
			// 卡在这里反而会让插件永远无法禁用
			appendLog(uid, "删除前端依赖失败（继续清理）："+err.Error())
		}
		// ⑦ 服务端依赖：插件代码已移除，go mod tidy 按 import 自动清理，无需用户决策
		setPhase(uid, pluginx.PhaseGoDeps)
		appendLog(uid, "整理服务端依赖 ...")
		if _, err := pluginx.GoModTidy(func(line string) { appendLog(uid, line) }); err != nil {
			// 同理：tidy 失败不阻塞，由后面的预编译校验做最终裁判（编译不过会整体回滚）
			appendLog(uid, "整理服务端依赖失败（继续清理）："+err.Error())
		}
		// ⑧ 标记重建中（前端据此继续等待），真正的 Disabled 在预编译通过后才写：
		// 预编译失败会回滚 info.yaml，若此刻已写 Disabled，前端会误判禁用成功。
		if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Error = pluginx.StateRebuilding, ""
			return nil
		}); err != nil {
			return err
		}
		// ⑨ 预编译校验
		setPhase(uid, pluginx.PhasePrebuild)
		appendLog(uid, "预编译校验 ...")
		if _, err := airx.Prebuild(airx.PrebuildOptions{Name: uid, LogDir: pluginx.LogDir}); err != nil {
			return fmt.Errorf("插件文件移除后预编译校验失败（当前服务未中断，文件已回滚）: %w", err)
		}
		// ⑩ 写终态并重写 .runtime。放在预编译之后：失败时 airWindow 只回滚 info.yaml，
		// .runtime 若已前移就丢了落位清单，再禁用/启用都读不到记录。
		// 只保留两个残留条目：它们继续由安装器管理，卸载时据此删除。
		if _, err := pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error, i.FromVersion = pluginx.StateDisabled, "", "", ""
			i.FailedOperation = ""
			// 下次启用重新落位后只走 Enable 钩子，不重复跑 Install
			i.InitializeOperation = pluginx.InitOperationEnable
			return nil
		}); err != nil {
			return err
		}
		if err := pluginx.SaveRuntime(uid, &pluginx.Runtime{Version: rt.Version, Files: kept}); err != nil {
			return err
		}
		appendLog(uid, "插件已禁用")
		// ⑪ 触发重编译：新二进制里不再包含该插件的空白导入与业务代码（钩子实现仍注册）
		// （Resume 前不重建，旧二进制仍会继续注册它的路由）。
		if err := airx.EnsureRebuild(); err != nil {
			appendLog(uid, "触发重新编译失败（请手动重新编译并重启）："+err.Error())
		}
		return nil
	})
	if err != nil {
		_, _ = pluginx.Mutate(uid, func(i *pluginx.Info) error {
			i.State, i.Phase, i.Error = pluginx.StateFailed, pluginx.PhaseFailed, err.Error()
			i.FailedOperation = pluginx.FailedOperationDisable
			return nil
		})
		appendLog(uid, "操作失败："+err.Error())
		finishLog(uid, err)
		return
	}

	finishLog(uid, nil)
}

// removeDirViaTrash 先改名到 tmp 再删：改名是原子的，且 tmp 不在 air 的监视范围（exclude_dir），
// 改名成功后目录已脱离监控，后续逐个删除不会再与构建/热更新抢文件句柄；
// 即便删除仍有残留，也只是临时目录，不影响插件状态，给出提示即可。
// 改名失败（目录内有别的进程持有的句柄）时退回直接删除，两者都失败才报错。
func removeDirViaTrash(dir, uid string) error {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil
	}
	if err := os.MkdirAll("tmp", 0o755); err != nil {
		return err
	}
	trash := filepath.Join("tmp", fmt.Sprintf("plugin-trash-%s-%d", uid, time.Now().UnixNano()))
	if err := os.Rename(dir, trash); err != nil {
		if rmErr := os.RemoveAll(dir); rmErr != nil {
			return fmt.Errorf("删除插件归档失败（目录仍被其他进程占用，通常是 air 在监视 plugin 目录，重启 air 后可重试），重命名错误信息: %v；直接删除错误信息: %w", err, rmErr)
		}
		return nil
	}
	if err := os.RemoveAll(trash); err != nil {
		appendLog(uid, "临时归档未完全清理（可手动删除 "+filepath.ToSlash(trash)+"）："+err.Error())
	}
	return nil
}

// Log 增量读取插件操作日志（state.vue 轮询）
func (s *Service) Log(uid string, cursor int64) ReadLogResult {
	return readLog(uid, cursor)
}

// goGetStream 流式执行 go get 安装服务端依赖，输出写入实时日志。
//
// 这里不能顺手执行 go mod tidy：本步骤在第⑤步 ApplyFiles 之前，插件代码还没落位到
// 项目树（归档目录 plugin/{uid}/ 有嵌套 go.mod，被根模块排除），tidy 看不到任何 import，
// 会把刚 go get 进去的 require 全部删掉，导致第⑨步预编译报
// "no required module provides package ...; to add it: go get ..."。
// go mod tidy 只在卸载流程（disableRun）里执行，用于清理不再使用的依赖。
func goGetStream(uid string, deps []string, depDecisions map[string]string) error {
	for _, dep := range deps {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		// 用户选择保留项目版本：不执行 go get，插件的 import 由项目现有版本提供
		if mod, _ := pluginx.SplitGoDep(dep); depDecisions[mod] == "keep_project" {
			appendLog(uid, "保留项目依赖版本，跳过 go get "+dep)
			continue
		}
		appendLog(uid, "$ go get "+dep)
		if err := pluginx.RunCommandStream(".", "go", []string{"get", dep}, func(line string) { appendLog(uid, line) }); err != nil {
			return fmt.Errorf("安装服务端依赖 %s 失败: %w", dep, err)
		}
	}
	return nil
}

type pnpmRunner func(dir string, args []string, logf func(string)) error

// pnpmLogCheck 执行 pnpm 命令并检查输出日志。
//
// 命中未授权的依赖构建脚本错误（ERR_PNPM_IGNORED_BUILDS / Ignored build scripts）时，
// 自动执行一次 pnpm approve-builds --all 授权构建脚本，再重试一次原命令；
// 仅自动重试一次，重试仍失败或 approve-builds 本身失败时直接返回错误。
func pnpmLogCheck(uid, dir string, args []string, run pnpmRunner) error {
	if run == nil {
		run = func(dir string, args []string, logf func(string)) error {
			return pluginx.RunCommandStream(dir, "pnpm", args, logf)
		}
	}

	var ignoredBuilds atomic.Bool
	logLine := func(line string) {
		if isPnpmIgnoredBuildsOutput(line) {
			ignoredBuilds.Store(true)
		}
		appendLog(uid, line)
	}
	appendLog(uid, "$ pnpm "+strings.Join(args, " "))
	err := run(dir, args, logLine)
	if err == nil {
		return nil
	}
	if !ignoredBuilds.Load() && !isPnpmIgnoredBuildsOutput(err.Error()) {
		return fmt.Errorf("安装前端依赖失败: %w", err)
	}

	appendLog(uid, "检测到 pnpm 未授权的依赖构建脚本，自动执行 pnpm approve-builds --all 后重试 ...")
	appendLog(uid, "$ pnpm approve-builds --all")
	if approveErr := run(dir, []string{"approve-builds", "--all"}, func(line string) {
		appendLog(uid, line)
	}); approveErr != nil {
		return fmt.Errorf("安装前端依赖失败: %w；自动执行 pnpm approve-builds --all 失败，请手动重试: %v", err, approveErr)
	}

	appendLog(uid, "$ pnpm "+strings.Join(args, " "))
	if retryErr := run(dir, args, func(line string) {
		appendLog(uid, line)
	}); retryErr != nil {
		return fmt.Errorf("安装前端依赖失败（已自动执行 pnpm approve-builds --all 并重试）: %w", retryErr)
	}
	return nil
}

// isPnpmIgnoredBuildsOutput 判断 pnpm 输出是否表示存在未授权的依赖构建脚本。
func isPnpmIgnoredBuildsOutput(text string) bool {
	return strings.Contains(text, "ERR_PNPM_IGNORED_BUILDS") ||
		strings.Contains(text, "Ignored build scripts")
}

// webAddStream 在宿主前端目录（app.web_dir）流式执行 pnpm add / add -D，输出写入实时日志
func webAddStream(uid string, cfg *pluginx.Config, depDecisions map[string]string) error {
	if len(cfg.WebDependencies) == 0 && len(cfg.WebDevDependencies) == 0 {
		return nil
	}

	dir, err := pluginx.WebDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("宿主前端目录 %s 不存在，无法安装前端依赖: %w", filepath.ToSlash(dir), err)
	}

	if args := webAddArgs(uid, cfg.WebDependencies, depDecisions); len(args) > 0 {
		if err := pnpmLogCheck(uid, dir, append([]string{"add"}, args...), nil); err != nil {
			return err
		}
	}
	if args := webAddArgs(uid, cfg.WebDevDependencies, depDecisions); len(args) > 0 {
		if err := pnpmLogCheck(uid, dir, append([]string{"add", "-D"}, args...), nil); err != nil {
			return err
		}
	}
	return nil
}

// webAddArgs 过滤掉用户选择「保留项目版本」的包，其余转成 pnpm 参数。
// 与 goGetStream 的 depDecisions 判定一致，key 都是依赖名（Go 是模块路径，前端是包名）。
func webAddArgs(uid string, deps map[string]string, depDecisions map[string]string) []string {
	if len(depDecisions) == 0 {
		return pluginx.WebDepArgs(deps)
	}
	kept := make(map[string]string, len(deps))
	for name, ver := range deps {
		if depDecisions[strings.TrimSpace(name)] == "keep_project" {
			appendLog(uid, "保留项目依赖版本，跳过 pnpm add "+strings.TrimSpace(name))
			continue
		}
		kept[name] = ver
	}
	return pluginx.WebDepArgs(kept)
}
