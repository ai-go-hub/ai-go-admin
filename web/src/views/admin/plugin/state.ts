import i18n from '@/lang/index'
import type { TagProps } from 'element-plus'

const t = i18n.global.t

/**
 * 插件状态值（与 internal/infra/plugin/state.go 对齐）
 */
export const PluginState = {
    Uninstalled: 0,
    Installed: 1,
    Disabled: 2,
    ConflictPending: 3,
    Rebuilding: 4,
    Installing: 5,
    Failed: 6,
    DirectoryOccupied: 7,
} as const

/**
 * 状态标签的视觉类型
 */
export const stateTagType = (state: number): 'success' | 'info' | 'warning' | 'danger' | 'primary' => {
    switch (state) {
        case PluginState.Installed:
            return 'success'
        case PluginState.Failed:
        case PluginState.DirectoryOccupied:
            return 'danger'
        case PluginState.Rebuilding:
        case PluginState.Installing:
            return 'primary'
        case PluginState.ConflictPending:
            return 'warning'
        default:
            return 'info'
    }
}

/**
 * 卡片 / 详情状态标签：视觉类型 + 文案
 */
export const moduleStatus = (value: number, failedOperation?: string): { type: TagProps['type']; text: string } => {
    // 失败态文案按 failed_operation 细分为禁用失败 / 卸载失败 / 初始化失败
    if (value === PluginState.Failed) {
        const text =
            failedOperation === 'disable'
                ? t('plugin.index.disableFailed')
                : failedOperation === 'uninstall'
                  ? t('plugin.index.uninstallFailed')
                  : failedOperation === 'install'
                    ? t('plugin.index.phaseFailed')
                    : t('plugin.store.failed')
        return { type: 'danger', text }
    }
    switch (value) {
        case PluginState.Uninstalled:
            return { type: 'info', text: t('plugin.store.notInstalled') }
        case PluginState.Installed:
            return { type: 'success', text: t('plugin.store.installed') }
        case PluginState.Disabled:
            return { type: 'info', text: t('plugin.store.disabled') }
        case PluginState.ConflictPending:
            return { type: 'warning', text: t('plugin.store.conflictPending') }
        case PluginState.Rebuilding:
        case PluginState.Installing:
            return { type: 'primary', text: t('plugin.store.initializing') }
        case PluginState.Failed:
            return { type: 'danger', text: t('plugin.store.failed') }
        case PluginState.DirectoryOccupied:
            return { type: 'danger', text: t('plugin.store.directoryOccupied') }
        default:
            return { type: 'info', text: t('plugin.store.unknownState') }
    }
}

/**
 * 状态文案
 */
export const stateLabel = (state: number, failedOperation?: string): string => moduleStatus(state, failedOperation).text

/**
 * 只有冲突待处理需要用户先做决策再继续安装
 */
export const canInstall = (value: number): boolean => value === PluginState.ConflictPending

/**
 * 仅未完成初始化的状态（Rebuilding / Installing / Failed）可继续或重试；
 * 已安装（Installed）后不再提供重复初始化入口
 */
export const canInitialize = (value: number): boolean =>
    value === PluginState.Rebuilding || value === PluginState.Installing || value === PluginState.Failed

/**
 * 可禁用的状态：已安装、失败，以及卡在初始化中途的 Rebuilding / Installing。
 * 后两者通常是插件代码不可用导致重试无效，禁用是把已落位文件清掉的唯一出路
 */
export const canDisable = (value: number): boolean =>
    value === PluginState.Installed || value === PluginState.Failed || value === PluginState.Rebuilding || value === PluginState.Installing
