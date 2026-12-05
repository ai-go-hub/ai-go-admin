package plugin

import (
	"context"
	"fmt"
	"log"
	"sync"
)

// 初始化钩子类型：一次初始化只执行其中一个，执行完由 Initialize 清空。
// 与插件的钩子接口一一对应:install → Install、enable→Enable、update→Update，
// 禁用/卸载钩子不经过初始化（在 disableRun 里执行）。
const (
	// InitOperationInstall 首次安装：执行 Install 钩子
	InitOperationInstall = "install"
	// InitOperationEnable 禁用后重新启用：执行 Enable 钩子，迁移跳过（版本未变）
	InitOperationEnable = "enable"
	// InitOperationUpdate 版本更新：执行 Update(ctx, from, to) 钩子
	InitOperationUpdate = "update"
)

// initMu 防止同一插件被并发初始化
var initMu sync.Mutex

// resolveInitOperation 解析本次初始化该执行的钩子：
// 优先取 info.InitializeOperation；缺失时（手工改 info.yaml、未写入该字段的路径）按 from_version 兜底推断。
func resolveInitOperation(info *Info) string {
	switch info.InitializeOperation {
	case InitOperationInstall, InitOperationEnable, InitOperationUpdate:
		return info.InitializeOperation
	}
	if info.FromVersion != "" {
		return InitOperationUpdate
	}
	return InitOperationInstall
}

// enableAfterChange 安装/更新完成后紧接着执行 Enable 钩子。
// 调用前先把 initialize_operation 推进成 enable：Enable 失败后的重试只重跑启用，
// 不会第二次执行 Install / Update（前端「重试初始化」走的仍是同一个 Initialize）。
func enableAfterChange(ctx context.Context, uid string, reg registration, logf func(string)) error {
	if reg.stateChanger == nil {
		logf("插件未实现 Enable 钩子，跳过")
		return nil
	}
	if _, err := Mutate(uid, func(i *Info) error {
		i.InitializeOperation = InitOperationEnable
		i.Phase = PhaseEnable
		return nil
	}); err != nil {
		return err
	}
	logf("执行 Enable 钩子 ...")
	if err := safeCallHook(func() error { return reg.stateChanger.Enable(ctx) }); err != nil {
		return err
	}
	logf("Enable 钩子执行完成")
	return nil
}

// Initialize 执行初始化（安装 / 启用 / 更新后由前端弹窗触发，共用同一段代码）：
// ① 迁移（install / update 时执行，enable 跳过）→ ② 按 initialize_operation 分发钩子 → ③ 原子写回状态并清空字段。
//
// 安装与更新在对应钩子成功后还要补跑 Enable 钩子。
// logf 把每一步动作写进安装窗口之后的同一份进度日志。
func Initialize(ctx context.Context, uid string, logf func(string)) error {
	if logf == nil {
		logf = func(string) {}
	}
	initMu.Lock()
	defer initMu.Unlock()

	info, err := LoadInfo(uid)
	if err != nil {
		return err
	}
	if info.State == StateInstalled {
		return nil
	}
	if info.State != StateRebuilding && info.State != StateFailed && info.State != StateInstalling {
		return fmt.Errorf("插件 %s 当前状态(%s)不允许初始化", uid, StateName(info.State))
	}

	op := resolveInitOperation(info)
	logf("✨开始初始化：本次操作为" + initializeOperationLabel(op))

	// 统一清掉上一轮的错误（失败重试时不残留旧文案）；install/update 同时把阶段推进到 migrating。
	// enable 是同一版本的重新落位，迁移早已应用，跳过以免每次启用都空转一次；
	// 失败重试时 phase 可能停在 failed，这里一并纠正成 enable，进度展示才不会串阶段。
	if _, err := Mutate(uid, func(i *Info) error {
		i.State = StateRebuilding
		i.Error = ""
		i.FailedOperation = ""
		if op == InitOperationEnable {
			i.Phase = PhaseEnable
		} else {
			i.Phase = PhaseMigrating
		}
		return nil
	}); err != nil {
		return err
	}
	if op != InitOperationEnable {
		logf("执行数据库迁移 ...")
		if err := RunMigrations(uid); err != nil {
			logf("数据库迁移失败：" + err.Error())
			_, _ = Mutate(uid, func(i *Info) error {
				i.State, i.Phase, i.Error = StateFailed, PhaseFailed, err.Error()
				i.FailedOperation = FailedOperationInstall
				return nil
			})
			return err
		}
		logf("数据库迁移完成")
	}

	if _, err := Mutate(uid, func(i *Info) error {
		i.State, i.Phase = StateInstalling, PhaseHook
		return nil
	}); err != nil {
		return err
	}

	reg, registered := lookup(uid)
	var hookErr error
	if registered {
		switch op {
		case InitOperationUpdate:
			if reg.updater != nil {
				logf(fmt.Sprintf("执行 Update 钩子（%s → %s）...", info.FromVersion, info.Version))
				hookErr = safeCallHook(func() error { return reg.updater.Update(ctx, info.FromVersion, info.Version) })
				if hookErr != nil {
					logf("Update 钩子执行失败：" + hookErr.Error())
				} else {
					logf("Update 钩子执行完成")
				}
			} else {
				logf("插件未实现 Update 钩子，跳过")
			}
			// Update 之后补跑 Enable 钩子
			if hookErr == nil {
				hookErr = enableAfterChange(ctx, uid, reg, logf)
			}
		case InitOperationEnable:
			if reg.stateChanger != nil {
				logf("执行 Enable 钩子 ...")
				hookErr = safeCallHook(func() error { return reg.stateChanger.Enable(ctx) })
				if hookErr != nil {
					logf("Enable 钩子执行失败：" + hookErr.Error())
				}
			} else {
				logf("插件未实现 Enable 钩子，跳过")
			}
		default:
			if reg.installer != nil {
				logf("执行 Install 钩子 ...")
				hookErr = safeCallHook(func() error { return reg.installer.Install(ctx) })
				if hookErr != nil {
					logf("Install 钩子执行失败：" + hookErr.Error())
				} else {
					logf("Install 钩子执行完成")
				}
			} else {
				logf("插件未实现 Install 钩子，跳过")
			}
			// Install 之后补跑 Enable 钩子
			if hookErr == nil {
				hookErr = enableAfterChange(ctx, uid, reg, logf)
			}
		}
	} else if HookFileExists(uid) {
		msg := fmt.Sprintf("插件 %s 的钩子实现文件已就位但钩子未注册：插件代码可能尚未编译进当前二进制（请重新编译并重启后再初始化）", uid)
		logf(msg)
		_, _ = Mutate(uid, func(i *Info) error {
			i.State, i.Phase, i.Error = StateFailed, PhaseFailed, msg
			i.FailedOperation = FailedOperationInstall
			return nil
		})
		return fmt.Errorf("%s", msg)
	} else {
		log.Printf("[plugin] 插件 %s 未声明钩子实现文件，跳过钩子", uid)
		logf("插件未声明钩子实现文件，跳过钩子执行")
	}
	if hookErr != nil {
		_, _ = Mutate(uid, func(i *Info) error {
			i.State, i.Phase, i.Error = StateFailed, PhaseFailed, hookErr.Error()
			i.FailedOperation = FailedOperationInstall
			return nil
		})
		return fmt.Errorf("插件 %s 安装代码执行失败: %w", uid, hookErr)
	}

	_, err = Mutate(uid, func(i *Info) error {
		i.State, i.Phase, i.Error = StateInstalled, "", ""
		i.FromVersion = ""
		i.InitializeOperation = ""
		i.FailedOperation = ""
		return nil
	})
	if err != nil {
		return err
	}
	logf("🎉🎉 初始化完成，插件已安装并启用")
	return nil
}

// initializeOperationLabel 本次初始化执行的钩子（写进进度弹窗日志）
func initializeOperationLabel(op string) string {
	switch op {
	case InitOperationUpdate:
		return "更新（Update → Enable 钩子）"
	case InitOperationEnable:
		return "启用（Enable 钩子）"
	default:
		return "安装（Install → Enable 钩子）"
	}
}
