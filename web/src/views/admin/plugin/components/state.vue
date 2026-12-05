<template>
    <el-dialog
        v-model="visible"
        :title="title"
        width="680px"
        :close-on-click-modal="false"
        :close-on-press-escape="false"
        :show-close="false"
        append-to-body
    >
        <div class="plugin-state">
            <div class="plugin-state-status">
                <span v-if="running" class="plugin-state-spinner"></span>
                <Icon v-else-if="result.finished" name="el-success-filled" size="22" color="var(--el-color-success)" />
                <Icon v-else name="el-circle-close-filled" size="22" color="var(--el-color-danger)" />
                <span class="plugin-state-text">{{ statusText }}</span>
            </div>

            <!-- 步骤进度 -->
            <div class="plugin-state-steps">
                <div
                    v-for="(s, idx) in steps"
                    :key="s.key"
                    class="plugin-step"
                    :class="{
                        active: idx === activeIdx && running,
                        done: stepDone(idx),
                        error: isFailed && failedIdx !== null && idx === failedIdx,
                    }"
                >
                    <Icon v-if="isFailed && failedIdx !== null && idx === failedIdx" class="plugin-step-icon" name="el-close" size="14" />
                    <Icon v-else-if="stepDone(idx)" class="plugin-step-icon" name="el-check" size="14" />
                    <Icon
                        v-else-if="idx === activeIdx && running"
                        class="plugin-step-icon is-loading"
                        name="el-loading"
                        size="14"
                        color="var(--el-color-primary)"
                    />
                    <span v-else class="plugin-step-icon" />
                    <span class="plugin-step-label">{{ s.label }}</span>
                </div>
            </div>

            <!-- 实时命令日志 -->
            <div class="plugin-state-log" ref="logRef">
                <div v-for="(l, i) in logData.entries" :key="i" class="plugin-log-line" :class="{ cmd: l.line.startsWith('$ ') }">
                    <span class="plugin-log-time">{{ l.time }}</span>
                    <span class="plugin-log-text">{{ l.line }}</span>
                </div>
                <div v-if="logData.entries.length === 0" class="plugin-log-empty">{{ t('plugin.index.logEmpty') }}</div>
            </div>

            <el-alert v-if="progress.error" type="error" :closable="false" show-icon class="plugin-state-alert">
                <template #title>{{ progress.error }}</template>
            </el-alert>

            <div class="plugin-state-options">
                <el-checkbox v-model="autoReload" :disabled="closing">{{ t('plugin.index.autoReloadAfterClose') }}</el-checkbox>
            </div>
        </div>

        <template #footer>
            <el-button v-if="!running && !result.finished" @click="retry">{{ retryLabel }}</el-button>
            <el-button type="primary" :disabled="running" :loading="closing" @click="close">
                {{ result.finished ? t('plugin.index.finishAndReload') : t('plugin.index.close') }}
            </el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { enablePlugin, initializePlugin, pluginLog, pluginState } from '@/api/admin/plugin'
import { ping } from '@/api/common'
import { reloadServer } from '@/utils/vite'
import { computed, nextTick, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { disablePlugin, openUninstall } from '../index'
import { PluginState } from '../state'
import type { PluginInfo } from '../types'

const { t } = useI18n()

// ========================== 弹窗入参与选项 ==========================

const props = defineProps<{
    modelValue: boolean
    uid: string
    mode?: 'install' | 'uninstall' | 'disable'

    // 仅卸载使用，保留数据表则不出现「回滚数据」这一步
    keepData?: boolean

    // 操作接口响应里带回的进程标识（boot_at，Unix 毫秒）。0 表示基线未知——「继续初始化」
    // 之类的恢复入口拿不到它，此时无从比较换代，只能尽力而为
    baseline?: number
}>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; done: [] }>()

const visible = computed({
    get: () => props.modelValue,
    set: (v: boolean) => emit('update:modelValue', v),
})

// 关闭弹窗后是否重启 Vite 并整体刷新页面
const autoReload = ref(true)
// 正在等待 Vite 重启（弹窗保持打开、按钮 loading，由整页刷新收尾）
const closing = ref(false)

// ========================== 响应式状态 ==========================

/**
 * 失败阶段：install=安装/更新 A 段，init=安装 B 段初始化，disable=禁用，uninstall=卸载。
 * 写入 result.failureStage 与 progress.pendingFailure.stage，同时决定失败后是否等待重编译
 * （只有 init 是 B 段失败，不改文件、不触发 air 重新编译，直接落终态）
 */
type FailureStage = 'install' | 'init' | 'disable' | 'uninstall'

/**
 * 运行结果
 * 决定弹窗的终态展示（spinner / ✓ / !）与 close 的收尾行为
 */
const result = reactive({
    finished: false,
    failed: false,

    // 失败发生在何时
    failureStage: '' as '' | FailureStage,
})
const running = computed(() => !result.finished && !result.failed)

// 服务端上报的执行进度与前端编排标记（来自 state 轮询 / 日志 / 收尾阶段）
const progress = reactive({
    phase: '', // 后端 phase，驱动步骤条
    error: '', // info.yaml 的 error，失败时展示在弹窗
    initOperation: '', // 本次初始化执行的钩子类型（install/update/enable），用于把「钩子」步骤显示成对应文案
    retryPending: false, // 初始化请求失败后的退避重试等待
    waitingRestart: false, // 是否收尾等待，禁用/卸载的最后一步是触发 air 重编译，等待服务重启完成
    reachedIdx: 0, // 步骤推进水位，进度只前进不后退
    pendingFailure: null as { message: string; stage: FailureStage } | null, // 失败等待重编译时暂存的失败信息：A 段失败后先跳到 wait_restart，就绪才落到失败终态
    failedIdx: null as number | null, // 失败停在哪一步（reachedIdx 快照），步骤条在该格显示错误图标，之前的保持已完成、之后的保持未执行
})

// 实时日志（按游标增量拉取）
const logData = reactive({
    entries: [] as { seq: number; line: string; time: string }[],
    cursor: 0,
    done: false,
    error: '',
})
const logRef = ref<HTMLElement>()

// ========================== 轮询常量与循环内部状态 ==========================

const POLL_INTERVAL_MS = 1500
const MAX_INIT_RETRY = 20
const INIT_RETRY_DELAY_MS = 3000
const START_TIMEOUT_MS = 10 * 60 * 1000
const RESTART_WAIT_MAX_MS = 60 * 1000 // 收尾等待上限
const RELOAD_WAIT_MAX_MS = 8000 // 点击完成后等待 Vite 重启刷新的兜底超时（正常 1~3 秒）；超时仍无刷新则恢复弹窗并走常规关闭
const INIT_WATCHDOG_MS = 60 * 1000 // 初始化静默上限

// 等待 Vite 重启的兜底定时器
let reloadFallbackTimer: number | undefined

// 轮询循环的非响应式内部状态（不参与渲染，无需 ref/reactive）
const loop = {
    timer: undefined as number | undefined,
    stopped: false,
    startedAt: 0,
    // 操作开始前的进程标识（Unix 毫秒）。大于 0 时「已换代」= 标识发生变化；0 表示基线未知
    base: 0,
    // A 段结束后只触发一次初始化，其后由 state 轮询驱动 B 段收尾，
    // 避免每轮 tick 都重复调用 /initialize（后端对已完成插件会报错）
    initStarted: false,
    initAttempts: 0,
    // 下次允许重试初始化 / 重走安装的时间戳（失败退避）
    retryAt: 0,
    // 收尾等待的起始时间戳
    waitStart: 0,
}

// 三组状态的初始值：复位统一走它们，后续新增字段不会漏掉复位
const initialResult = () => ({ finished: false, failed: false, failureStage: '' as '' | FailureStage })
const initialProgress = () => ({
    phase: '',
    error: '',
    initOperation: '',
    retryPending: false,
    waitingRestart: false,
    reachedIdx: 0,
    pendingFailure: null as { message: string; stage: FailureStage } | null,
    failedIdx: null as number | null,
})
const initialLoop = () => ({
    timer: undefined as number | undefined,
    stopped: false,
    startedAt: 0,
    base: 0,
    initStarted: false,
    initAttempts: 0,
    retryAt: 0,
    waitStart: 0,
})

/**
 * 服务是否已换代：当前进程标识与操作开始前不同。
 * 只有基线已知（> 0）时才可能为真——基线未知说明我们不知道操作前是哪个进程，无从比较
 */
const processChanged = (cur: number): boolean => loop.base > 0 && cur > 0 && cur !== loop.base

// ========================== 派生视图（标题 / 步骤 / 文案） ==========================

const mode = computed(() => props.mode ?? 'install')

const title = computed(() => {
    if (mode.value === 'uninstall') return t('plugin.index.uninstallingTitle')
    if (mode.value === 'disable') return t('plugin.index.disablingTitle')
    return t('plugin.index.initializingTitle')
})

/**
 * 步骤列表，key 与后端 phase 对应
 */
const steps = computed(() => {
    const hookLabel = progress.initOperation === 'update' ? t('plugin.index.stepUpdateHook') : t('plugin.index.stepHook')

    const common = [
        { key: 'backup', label: t('plugin.index.stepBackup') },
        { key: 'go_deps', label: t('plugin.index.stepGoDeps') },
        { key: 'web_deps', label: t('plugin.index.stepWebDeps') },
        { key: 'migrating', label: t('plugin.index.stepMigrate') },
        { key: 'files', label: t('plugin.index.stepFiles') },
        { key: 'bootstrap', label: t('plugin.index.stepBootstrap') },
        { key: 'router', label: t('plugin.index.stepRouter') },
        { key: 'hook', label: hookLabel },
        { key: 'runtime', label: t('plugin.index.stepRuntime') },
        { key: 'prebuild', label: t('plugin.index.stepPrebuild') },
        { key: 'wait_restart', label: t('plugin.index.stepWaitRestart') },
        { key: 'enable', label: t('plugin.index.stepEnableHook') },
    ]
    if (mode.value === 'uninstall') {
        return [
            { key: 'hook', label: t('plugin.index.stepUninstallHook') },
            ...(props.keepData === false ? [{ key: 'migrating', label: t('plugin.index.stepMigrateRollback') }] : []),
            { key: 'files', label: t('plugin.index.stepResidualClean') },
            { key: 'prebuild', label: t('plugin.index.stepPrebuild') },
            { key: 'archive', label: t('plugin.index.stepUninstallArchive') },
            { key: 'wait_restart', label: t('plugin.index.stepWaitRestart') },
        ]
    }
    if (mode.value === 'disable') {
        return [
            { key: 'backup', label: t('plugin.index.stepBackup') },
            { key: 'hook', label: t('plugin.index.stepDisableHook') },
            { key: 'router', label: t('plugin.index.stepRouterClean') },
            { key: 'bootstrap', label: t('plugin.index.stepBootstrapClean') },
            { key: 'files', label: t('plugin.index.stepFilesClean') },
            { key: 'web_deps', label: t('plugin.index.stepWebDepsClean') },
            { key: 'go_deps', label: t('plugin.index.stepGoDepsClean') },
            { key: 'prebuild', label: t('plugin.index.stepPrebuild') },
            { key: 'wait_restart', label: t('plugin.index.stepWaitRestart') },
        ]
    }
    return common
})

const stepIndex = (key: string): number => {
    const idx = steps.value.findIndex((s) => s.key === key)
    return idx === -1 ? 0 : idx
}

/**
 * 当前步骤位置。水位只前进不后退——B 段初始化会再次把 phase 设为 migrating，
 * 若直接按 phase 计算，已完成到 prebuild 的步骤会被重新标成未完成，看起来像回滚；
 * 正常收尾与失败后等待重编译都临时点亮 wait_restart（禁用/卸载在末位，安装在 enable 之前），
 * 失败终态时 waitingRestart 被清、activeIdx 回到 reachedIdx（出错步骤），不会停在 wait_restart。
 */
const activeIdx = computed(() => (progress.waitingRestart ? stepIndex('wait_restart') : progress.reachedIdx))

/**
 * 失败终态，或者失败后正在等待服务重编译
 */
const isFailed = computed(() => result.failed || !!progress.pendingFailure)

/**
 * 出错步骤的索引（null 表示没有失败），步骤条停在这一格并显示错误图标
 */
const failedIdx = computed(() => progress.failedIdx)

/**
 * 步骤是否已完成
 * 失败时只认出错步骤之前的部分，出错步骤及之后的保持未完成
 */
const stepDone = (idx: number): boolean =>
    result.finished || (isFailed.value ? failedIdx.value !== null && idx < failedIdx.value : idx < activeIdx.value)

const statusText = computed(() => {
    if (result.failed) {
        if (mode.value === 'uninstall') return t('plugin.index.uninstallFailed')
        if (mode.value === 'disable') return t('plugin.index.disableFailed')
        return t('plugin.index.phaseFailed')
    }
    if (result.finished) {
        if (mode.value === 'uninstall') return t('plugin.index.uninstallDone')
        if (mode.value === 'disable') return t('plugin.index.disableDone')
        return t('plugin.index.phaseDone')
    }

    // 失败后等待重编译：错误已展示，状态文案回到「等待服务重编译」；
    // 正常收尾则是操作已完成、只差重编译就绪
    if (progress.waitingRestart) {
        return progress.pendingFailure ? t('plugin.index.stepWaitRestart') : t('plugin.index.phaseWaitingReady')
    }
    if (mode.value === 'uninstall') return t('plugin.index.uninstalling')
    if (mode.value === 'disable') return t('plugin.index.disabling')
    if (progress.retryPending) return t('plugin.index.phaseWaitingRestart')
    if (progress.phase === 'migrating') return t('plugin.index.phaseMigrating')
    if (progress.phase === 'files') return t('plugin.index.phaseFiles')
    if (progress.phase === 'prebuild') return t('plugin.index.phasePrebuild')
    if (progress.phase === 'wait_restart') return t('plugin.index.phaseWaitingRestart')
    if (progress.phase === 'hook') return t('plugin.index.phaseHook')
    if (progress.phase === 'enable') return t('plugin.index.phaseEnable')
    return t('plugin.index.phaseWaiting')
})

const retryLabel = computed(() => {
    switch (result.failureStage) {
        case 'install':
            return t('plugin.index.retryInstall')
        case 'disable':
            return t('plugin.index.retryDisable')
        case 'uninstall':
            return t('plugin.index.retryUninstall')
        default:
            return t('plugin.index.retry')
    }
})

// ========================== 工具函数 ==========================

/**
 * 读取当前服务进程标识（/ping 的 boot_at，Unix 毫秒）。
 * 只在需要判断「换代」时才调用：A 段已结束待初始化，以及禁用/卸载的收尾等待。
 * 失败返回 0，调用方按「不可达/未知」处理。
 */
async function pingBootAt(): Promise<number> {
    try {
        const res = await ping()
        return Number(res.data.data?.boot_at ?? 0)
    } catch {
        return 0
    }
}

const errorText = (e: any): string => e?.data?.message ?? e?.response?.data?.message ?? e?.message ?? ''

/**
 * 代码/迁移尚未编译进当前二进制的错误
 * 等待 air 用新二进制重启后自动重试初始化
 */
const isRestartPendingError = (msg: string): boolean => msg.includes('尚未编译进当前二进制') || msg.includes('钩子未注册')

/**
 * 初始化请求本身的瞬时错误（服务正在重启/网络抖动）同样允许有限次自动重试
 */
const isTransientInitError = (msg: string): boolean =>
    isRestartPendingError(msg) || /Network Error|timeout|ECONNREFUSED|socket|Failed to fetch/i.test(msg)

// ========================== 轮询控制 ==========================

function stopTimer() {
    loop.stopped = true
    if (loop.timer !== undefined) {
        window.clearTimeout(loop.timer)
        loop.timer = undefined
    }
}

/**
 * 轮询是否应当停下：已关闭弹窗，或已到终态
 */
const halted = (): boolean => loop.stopped || result.finished || result.failed

function scheduleNext() {
    if (halted()) return
    loop.timer = window.setTimeout(tick, POLL_INTERVAL_MS)
}

// ========================== 数据拉取 ==========================

async function fetchLogs() {
    try {
        const res = await pluginLog(props.uid, logData.cursor)
        const data = res.data.data ?? {}
        const entries: { seq: number; line: string; time: string }[] = data.entries ?? []
        entries.forEach((e) => logData.entries.push(e))
        logData.cursor = data.cursor ?? logData.cursor
        logData.done = !!data.done
        logData.error = data.error ?? ''
        await nextTick()
        if (logRef.value) logRef.value.scrollTop = logRef.value.scrollHeight
    } catch {
        // 服务重启期间接口不可用，忽略
    }
}

async function fetchState(): Promise<PluginInfo | null> {
    try {
        const res = await pluginState(props.uid)
        const s = res.data.data as PluginInfo
        progress.phase = s.phase || ''
        // 只记录首个非空值：安装/更新在 Enable 前会把 initialize_operation 推进成 enable，
        // 不能让它覆盖「本次是 install 还是 update」的显示
        if (!progress.initOperation) progress.initOperation = s.initialize_operation || ''
        progress.error = s.error || ''
        // 步骤水位只进不退，收尾等待以外的推进都收敛到这一处
        progress.reachedIdx = Math.max(progress.reachedIdx, stepIndex(progress.phase))
        return s
    } catch {
        // air 重启期间接口不可用，下一次轮询继续
        return null
    }
}

// ========================== 收尾与失败 ==========================

async function finish() {
    result.finished = true
    progress.retryPending = false
    stopTimer()
    emit('done')
}

/**
 * 收尾等待
 * 禁用/卸载时等待新进程启动完毕；安装不需要等待，它的终态 Installed 本来就是新进程在 B 段写的。
 */
async function waitRestart() {
    if (!progress.waitingRestart) {
        progress.waitingRestart = true
        loop.waitStart = Date.now()
    }
    const cur = await pingBootAt()
    // 基线已知时以「进程标识变化」为准（ping 免登录、不依赖插件归档，卸载后仍可用）；
    // 基线未知时退化为「服务可达」——重启窗口内 ping 必然失败，能通即说明新进程已在监听。
    // 超时兜底放行，避免永远挂着。
    const ready = loop.base > 0 ? processChanged(cur) : cur > 0
    if (ready || Date.now() - loop.waitStart > RESTART_WAIT_MAX_MS) {
        // 失败后等待重编译，此步就绪即落失败终态，不走收尾（不补日志、不 finish）
        if (progress.pendingFailure) {
            const { message, stage } = progress.pendingFailure
            markFailed(message, stage)
            return
        }
        // 收尾阶段已停止轮询日志，而「插件已禁用 / 已卸载」这类末行往往在进入收尾之后才写入，
        // 结束前补拉一次把日志补齐（服务仍在重启时请求失败，静默忽略）
        await fetchLogs()
        await finish()
        return
    }
    scheduleNext()
}

function markFailed(message: string, stage: FailureStage) {
    result.failed = true
    result.failureStage = stage
    progress.error = message || t('plugin.index.phaseFailed')
    progress.retryPending = false
    progress.waitingRestart = false
    progress.pendingFailure = null

    // 兜底，禁用/卸载等失败未走 failOrWait 的，用当前水位作为出错步骤
    if (progress.failedIdx === null) progress.failedIdx = progress.reachedIdx
    stopTimer()
}

/**
 * 失败入口
 * 失败（文件已回滚）会触发 air 重编译，错误立即展示，步骤临时跳到 wait_restart
 * 等重编译就绪后再落到失败终态；安装 B 段失败不重启、无基线（继续初始化入口）无法判换代，直接失败。
 */
async function failOrWait(message: string, stage: FailureStage = 'install') {
    progress.error = message || t('common.operationFailed')
    // 记下出错步骤（reachedIdx 快照），步骤条在该格显示错误图标并停留，之前的保持已完成、之后的保持未执行
    progress.failedIdx = progress.reachedIdx
    // 所有模式（安装/禁用/卸载）的失败都会回滚文件并触发 air 重编译，
    // 先临时点亮 wait_restart 等重编译就绪，再落失败终态；安装有 B 段，该段初始化失败不重启、无基线无法判换代
    if (stage === 'install' && loop.base > 0) {
        progress.pendingFailure = { message, stage }
        progress.retryPending = false
        progress.waitingRestart = false // 让 waitRestart 重新起算 waitStart
        await waitRestart()
        return
    }
    markFailed(message, stage)
}

// ========================== B 段初始化 ==========================

/**
 * 触发 B 段初始化（失败后按 retryAt 退避重试）
 */
async function requestInitialize() {
    progress.retryPending = false
    loop.initStarted = true
    loop.initAttempts += 1
    // 发出请求即占用一个退避窗口：状态可能还没被异步流程改写，
    // 下一个 tick 看到旧状态时不会立刻重复请求
    loop.retryAt = Date.now() + INIT_RETRY_DELAY_MS
    try {
        await initializePlugin(props.uid)
    } catch (e: any) {
        loop.initStarted = false
        const msg = errorText(e)
        // 另一个并发轮询已经完成初始化：让下一轮 state 轮询收敛到已完成
        if (msg.includes('已完成初始化')) {
            loop.initStarted = true
            return
        }
        if (isTransientInitError(msg) && loop.initAttempts < MAX_INIT_RETRY) {
            progress.retryPending = true
            return
        }
        markFailed(msg, logData.done && !!logData.error ? 'install' : 'init')
    }
}

// ========================== 主循环 ==========================

/**
 * 每一轮只做三件事：读增量日志、读插件状态、在需要判断换代时 ping 一次。
 * 换代判定只有一条：当前进程标识 != 发起操作时的标识（见 processChanged）。
 */
async function tick() {
    if (loop.stopped) return
    if (running.value && Date.now() - loop.startedAt > START_TIMEOUT_MS) {
        markFailed(t('plugin.index.initTimeout'), result.failureStage || 'init')
        return
    }
    // 收尾等待阶段：日志已收尾不会再有新增，只发心跳探测服务是否重编译就绪
    if (progress.waitingRestart) {
        await waitRestart()
        return
    }
    await fetchLogs()
    if (halted()) return

    if (mode.value === 'uninstall') {
        // 卸载会删除归档，info.yaml 随之消失，state 接口查不到该 uid：
        // 归档删除前照常轮询以推进步骤条，完成信号只认日志 done
        if (!logData.done) {
            await fetchState()
            scheduleNext()
            return
        }
        if (logData.error) {
            await failOrWait(logData.error, 'uninstall')
            return
        }
        await waitRestart()
        return
    }

    const current = await fetchState()
    if (halted()) return
    // 服务不可达 = air 重启的中间态，下一轮继续
    if (!current) {
        scheduleNext()
        return
    }

    const doneState = mode.value === 'disable' ? PluginState.Disabled : PluginState.Installed
    if (current.state === doneState) {
        if (mode.value === 'install') {
            await finish()
            return
        }
        await waitRestart()
        return
    }

    if (mode.value === 'disable' && current.state === PluginState.Installed && logData.done) {
        // 禁用失败会被 airWindow 回滚成 Installed（info.yaml 原样还原），日志里带失败原因
        await failOrWait(logData.error || current.error || t('plugin.index.disableFailed'), 'disable')
        return
    }

    if (current.state === PluginState.Failed) {
        const msg = current.error || ''
        // 只有安装/更新会跑 B 段初始化；禁用与卸载不触发 initialize，
        // 「尚未编译进当前二进制」的自动重试仅适用于安装
        if (mode.value === 'install' && isRestartPendingError(msg) && loop.initAttempts < MAX_INIT_RETRY) {
            if (Date.now() < loop.retryAt) {
                progress.retryPending = true
                scheduleNext()
                return
            }
            loop.initStarted = false
            await requestInitialize()
            scheduleNext()
            return
        }
        // 安装/更新按 A 段/B 段区分（重试策略不同）
        const stage: FailureStage = mode.value === 'install' ? (logData.done && !!logData.error ? 'install' : 'init') : mode.value
        await failOrWait(msg, stage)
        return
    }

    // 看门狗：防止 B 段执行期间服务被重启会腰斩初始化（finishLog 没来得及执行），状态停在
    // 重启中/初始化中、日志永远不 done，而 initStarted 已置真拦住重试，只能干等到超时。
    // 这里释放它并重新下发初始化：后端 initMu 全局串行，且对已安装插件直接返回，重入是安全的。
    if (
        mode.value === 'install' &&
        loop.initStarted &&
        !logData.done &&
        (current.state === PluginState.Rebuilding || current.state === PluginState.Installing) &&
        Date.now() - loop.retryAt > INIT_WATCHDOG_MS
    ) {
        loop.initStarted = false
        await requestInitialize()
        scheduleNext()
        return
    }

    if (logData.done && logData.error) {
        // 失败发生在 air 暂停窗口内，文件已回滚，air 恢复后会重编译，统一走「等待重编译」再落终态
        await failOrWait(logData.error, mode.value)
        return
    }

    // 安装途中插件被禁用
    if (mode.value === 'install' && current.state === PluginState.Disabled && logData.done) {
        markFailed(t('plugin.index.disabledDuringInstall'), 'init')
        return
    }

    if (mode.value === 'install' && logData.done && !loop.initStarted) {
        // A 段已完成，但插件代码只落到了磁盘：必须等 air 用新二进制重启后才能初始化，
        // 否则旧进程会拿旧 embed 跑迁移、并因钩子未注册把状态写成 Failed。
        // 基线未知（恢复场景）时无从比较，直接尝试，失败由退避重试兜底。
        const cur = await pingBootAt()
        if (loop.base > 0 && !processChanged(cur)) {
            scheduleNext()
            return
        }
        if (Date.now() < loop.retryAt) {
            progress.retryPending = true
            scheduleNext()
            return
        }
        await requestInitialize()
        if (!result.failed) scheduleNext()
        return
    }

    scheduleNext()
}

// ========================== 生命周期（启动 / 重试 / 关闭） ==========================

function start() {
    stopTimer()
    // 状态一次性复位
    Object.assign(result, initialResult())
    Object.assign(progress, initialProgress())
    Object.assign(logData, { entries: [], cursor: 0, done: false, error: '' })
    Object.assign(loop, initialLoop())
    closing.value = false

    // 基线由操作接口的响应传入；0 即「无从比较」，全程走尽力而为分支
    loop.base = props.baseline ?? 0
    loop.startedAt = Date.now()
    tick()
}

watch(
    [() => props.modelValue, () => props.uid, () => props.mode],
    ([visible]) => {
        if (visible && props.uid) start()
        else stopTimer()
    },
    { immediate: true }
)
onUnmounted(() => {
    stopTimer()
    if (reloadFallbackTimer !== undefined) {
        window.clearTimeout(reloadFallbackTimer)
        reloadFallbackTimer = undefined
    }
})

const retrying = ref(false)

/**
 * 失败重试：A 段失败重走完整安装；B 段初始化失败只重试初始化
 */
async function retry() {
    if (retrying.value) return
    const stage = result.failureStage
    // 状态一次性复位
    Object.assign(result, { failed: false, failureStage: '' })
    Object.assign(progress, { error: '', retryPending: false, waitingRestart: false, failedIdx: null })
    loop.stopped = false
    loop.initAttempts = 0
    loop.retryAt = 0
    loop.startedAt = Date.now()
    retrying.value = true
    try {
        // 重试禁用/卸载：关闭本弹窗并重新发起对应操作；入口函数内部会重新 openState
        // （visible false→true 触发 start 重置一切，后端也已清空 info.error，弹窗不会再显示旧错误）
        if (stage === 'disable') {
            visible.value = false
            emit('done')
            await disablePlugin(props.uid)
            return
        }
        if (stage === 'uninstall') {
            visible.value = false
            emit('done')
            openUninstall(props.uid)
            return
        }
        if (stage === 'install') {
            // 重走完整安装，进度与日志从第一步重新开始
            Object.assign(progress, { phase: '', reachedIdx: 0 })
            Object.assign(logData, { entries: [], cursor: 0, done: false, error: '' })
            loop.initStarted = false
            // 重走安装的是当前进程，A 段结束后会再次换代；基线取自本次响应的 boot_at
            const res = await enablePlugin(props.uid)
            loop.base = Number(res.data.data?.boot_at ?? 0)
            scheduleNext()
            return
        }

        // B 段初始化失败，只重试初始化
        loop.initStarted = false
        await requestInitialize()
        if (!result.failed) scheduleNext()
    } catch (e: any) {
        markFailed(errorText(e), stage === 'init' ? 'init' : 'install')
        return
    } finally {
        retrying.value = false
    }
}

function close() {
    // 勾选自动刷新且处于 Vite 热更新环境：不关闭弹窗，按钮进 loading，
    // 由 Vite 重启后的整页刷新来「清掉」弹窗——否则关掉后页面会有一秒左右的空白等待，
    // 像是点了没反应
    if (result.finished && autoReload.value && import.meta.hot) {
        if (closing.value) return
        closing.value = true
        reloadServer('plugin')
        // 兜底 Vite 重启失败或过慢时不能让弹窗永远停在 loading
        reloadFallbackTimer = window.setTimeout(() => {
            reloadFallbackTimer = undefined
            if (!closing.value) return
            closing.value = false
            emit('update:modelValue', false)
            emit('done')
        }, RELOAD_WAIT_MAX_MS)
        return
    }

    emit('update:modelValue', false)
    // 走接口刷新插件列表
    emit('done')
}
</script>

<style scoped lang="scss">
.plugin-state {
    .plugin-state-status {
        display: flex;
        align-items: center;
        gap: 12px;
        margin-bottom: 16px;
    }
    .plugin-state-text {
        font-size: 15px;
    }
    .plugin-state-spinner {
        width: 22px;
        height: 22px;
        border: 3px solid var(--el-color-primary-light-7);
        border-top-color: var(--el-color-primary);
        border-radius: 50%;
        animation: plugin-spin 0.8s linear infinite;
    }
    .plugin-state-steps {
        display: flex;
        flex-wrap: wrap;
        gap: 8px 16px;
        padding: 12px;
        background: var(--el-fill-color-light);
        border-radius: 6px;
        margin-bottom: 12px;
    }
    .plugin-step {
        display: inline-flex;
        align-items: center;
        gap: 4px;
        font-size: 13px;
        color: var(--el-text-color-secondary);
        .plugin-step-icon {
            width: 14px;
            color: var(--el-color-success);
        }
        &.active {
            color: var(--el-color-primary);
            font-weight: 600;
        }
        &.error {
            color: var(--el-color-danger);
            font-weight: 600;
            .plugin-step-icon {
                color: var(--el-color-danger);
            }
        }
    }
    .plugin-state-log {
        height: 220px;
        overflow-y: auto;
        background: #1e1e1e;
        color: #d4d4d4;
        border-radius: 6px;
        padding: 10px 12px;
        font-family: Consolas, Menlo, monospace;
        font-size: 12px;
        line-height: 1.7;
        .plugin-log-line {
            white-space: pre-wrap;
            word-break: break-all;
            &.cmd {
                color: #569cd6;
            }
        }
        .plugin-log-time {
            color: #6a9955;
            margin-right: 8px;
        }
        .plugin-log-empty {
            color: #6a9955;
        }
    }
    .plugin-state-alert {
        margin-top: 12px;
    }
    .plugin-state-options {
        margin-top: 12px;
    }
}
@keyframes plugin-spin {
    to {
        transform: rotate(360deg);
    }
}
</style>
