import {
    changePluginState,
    installPlugin,
    pluginList,
    pluginState,
    storeInfo,
    storeInstall,
    storeModules,
    storeOrder,
    storePay,
    storePayCheck,
    storePreDownload,
    storeUpdate,
    uninstallPlugin,
    uploadPlugin,
} from '@/api/admin/plugin'
import i18n from '@/lang/index'
import { useHubUserInfo } from '@/stores/hubUserInfo'
import { ElLoading, ElMessage, ElNotification, type TagProps } from 'element-plus'
import { PluginState, moduleStatus, stateLabel } from './state'
import { state } from './store'
import type {
    DepConflict,
    GoodsInfo,
    MarketPlugin,
    PluginInfo,
    PreDownloadResult,
    StoreCategory,
    StoreInfo,
    StoreModule,
    StoreOrder,
    StorePayCheckResult,
    StorePayResult,
} from './types'

const t = i18n.global.t

/**
 * 简易 semver 比较，与服务端的 versionGreater 保持一致
 */
const compareVersion = (a: string, b: string): number => {
    const pa = String(a || '')
        .replace(/^v/i, '')
        .split('.')
    const pb = String(b || '')
        .replace(/^v/i, '')
        .split('.')
    for (let i = 0; i < 3; i++) {
        const va = Number.parseInt(pa[i] || '0', 10) || 0
        const vb = Number.parseInt(pb[i] || '0', 10) || 0
        if (va !== vb) return va > vb ? 1 : -1
    }
    return 0
}

/**
 * 市场操作需要 Hub 用户登录，未登录时打开登录弹窗并提示
 */
export const ensureHubLogin = (): boolean => {
    if (useHubUserInfo().token) return true
    state.dialog.hubAccount = true
    ElMessage.warning(t('common.hubAccount.loginRequired'))
    return false
}

/**
 * 判断是否为 Hub 用户令牌失效（Hub 业务码 4010 + data.type = need_login）
 */
export const isHubAuthError = (e: any): boolean => {
    const body = e?.data ?? e?.response?.data ?? e
    return body?.code === 4010 && body?.data?.type === 'need_login'
}

/**
 * Hub 用户令牌失效，清理本地令牌并打开登录弹窗，避免重复报错
 */
export const handleHubAuthError = (e: any, notify = true): boolean => {
    if (!isHubAuthError(e)) return false
    const body = e?.data ?? e?.response?.data ?? e
    useHubUserInfo().removeToken()
    state.dialog.hubAccount = true
    if (notify) ElMessage.warning(body?.message || t('common.hubAccount.loginRequired'))
    return true
}

/**
 * 本地插件占位图
 */
const localPluginLogo = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="200"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#79bbff"/><stop offset="1" stop-color="#409eff"/></linearGradient></defs><rect width="300" height="200" fill="url(#g)"/><text x="150" y="116" font-size="48" text-anchor="middle" fill="#ffffff" font-family="sans-serif" font-weight="bold">本地插件</text></svg>'
)}`

/**
 * 组装已安装插件列表请求参数
 */
const installedParams = () => state.installedModule.map((item) => ({ uid: item.uid, version: item.version }))

/**
 * 市场列表请求序号
 * 快速切分类/搜索/刷新时只接受最后一次响应，避免旧响应覆盖新列表
 */
let moduleRequestSeq = 0

/**
 * 加载插件数据，先拉取本地插件列表，再组装市场列表
 */
export const loadData = () => {
    state.busy.table = true
    if (!state.table.cache.loaded) {
        loadIndex().finally(() => getModules())
    } else {
        getModules()
    }
}

export const onRefreshTableData = () => {
    // 作废刷新前仍在途的市场请求，否则旧响应可能先落缓存，新的 getModules 直接读缓存
    moduleRequestSeq += 1
    state.table.cache.loaded = false
    state.table.cache.data = {}
    loadData()
}

const loadIndex = async () => {
    return pluginList().then((res) => {
        const data = res.data.data ?? {}
        // local_env=false 表示当前环境是编译后的单文件部署，只展示列表，隐藏所有写操作入口
        state.localEnv = data.local_env !== false
        state.sysVersion = data.version ?? ''
        state.installedModule = (data.list ?? []) as PluginInfo[]
        state.installedModuleUids = state.installedModule.map((item) => item.uid)
        state.table.cache.loaded = true
    })
}

/**
 * 组装当前分类 + 搜索条件下的市场列表，并与本地安装状态合并
 */
const getModules = async () => {
    const seq = ++moduleRequestSeq
    const cachedTab = state.table.params.activeTab
    const cache = state.table.cache.data[cachedTab]
    if (typeof cache != 'undefined') {
        state.table.modules[cachedTab] = modulesOnlyLocalHandle(cache)
        state.busy.table = false
        return
    }

    const keyword = state.table.params.quickSearch.trim()
    let activeTab = state.table.params.activeTab
    const rows: MarketPlugin[] = []
    let categories: StoreCategory[] = []

    // 远程市场列表；市场不可用时仅展示本地插件
    try {
        const res = await storeModules({
            quick_search: keyword,
            active_tab: activeTab,
            sys_version: state.sysVersion,
            installed: installedParams(),
        })
        if (seq !== moduleRequestSeq) return
        const data = res.data.data ?? {}
        categories = (data.category ?? []) as StoreCategory[]
        const modules = (data.rows ?? []) as StoreModule[]
        modules.forEach((item) => rows.push(marketShell(item)))
    } catch (e: any) {
        if (seq !== moduleRequestSeq) return
        // Hub 用户令牌失效时打开登录弹窗
        handleHubAuthError(e)
        // 市场不可用时分类会退化为「全部」，当前分类随之回落，避免停在空白页
        activeTab = 'all'
        state.table.params.activeTab = 'all'
    }
    if (seq !== moduleRequestSeq) return
    state.table.category = categories.length > 0 ? categories : [{ id: 'all', name: t('plugin.store.allCategory') }]

    // 全部页补上市场列表中没有的本地插件（已上传/安装）
    if (activeTab === 'all') {
        const marketUids = rows.map((item) => item.uid)
        state.installedModule.forEach((item) => {
            if (marketUids.indexOf(item.uid) !== -1) return
            if (keyword && !item.title.includes(keyword) && !item.uid.includes(keyword)) return
            rows.push(localShell(item))
        })
    }

    state.table.cache.data[activeTab] = rows.map((item) => mergeInstalled(item))
    state.table.modules[activeTab] = modulesOnlyLocalHandle(state.table.cache.data[activeTab])
    state.busy.table = false
}

/**
 * 市场条目补成市场插件壳
 */
const marketShell = (item: StoreModule): MarketPlugin => ({
    uid: item.uid,
    title: item.title,
    intro: '',
    author: '',
    author_url: '',
    version: '',
    logo: item.logo,
    images: [item.logo],
    downloads: item.downloads,
    tags: (item.tags || []).map((tag) => ({ name: tag.name, type: 'primary' as TagProps['type'] })),
    category_id: item.category_id,
    category_name: '',
    updated_at: '',
    last_updated_at: '',
    update_log: [],
    present_price: item.present_price,
    original_price: item.original_price,
    currency: item.currency,
    new_version: item.new_version,
})

/**
 * 本地插件补成市场条目壳（用于卡片与详情展示）
 */
const localShell = (item: Pick<PluginInfo, 'uid' | 'title' | 'version' | 'intro' | 'author' | 'updated_at'>): MarketPlugin => ({
    uid: item.uid,
    title: item.title || item.uid,
    intro: item.intro || '',
    author: item.author || '',
    author_url: '',
    version: item.version,
    logo: localPluginLogo,
    images: [localPluginLogo],
    downloads: 0,
    tags: [],
    category_id: 'all',
    category_name: '',
    updated_at: item.updated_at || '',
    last_updated_at: item.updated_at || '',
    update_log: [],
})

/**
 * 归一化展示用的版本号
 * 版本号统一带 v 前缀展示，避免与模板里的 v 叠成 vv1.0.0
 */
export const formatVersion = (version?: string): string => {
    const value = (version ?? '').trim()
    if (!value) return ''
    return /^v/i.test(value) ? value : `v${value}`
}

/**
 * 给标签列表追加安装态角标：已安装版本（primary）与有新版本（danger）。
 * 市场列表（mergeInstalled）与详情弹窗（goodsInfo）共用
 */
const appendInstallTags = (
    tags: { name: string; type: TagProps['type'] }[],
    installedVersion?: string,
    hasNewVersion?: boolean
): { name: string; type: TagProps['type'] }[] => {
    const list = [...tags]
    if (installedVersion) {
        list.push({ name: `${t('plugin.store.installed')} ${formatVersion(installedVersion)}`, type: 'primary' })
    }
    if (hasNewVersion) {
        list.push({ name: t('plugin.store.newVersion'), type: 'danger' })
    }
    return list
}

/**
 * 把安装状态合并进市场条目
 * 状态、标题、版本、状态标签、已安装/新版本角标
 */
const mergeInstalled = (item: MarketPlugin): MarketPlugin => {
    const idx = state.installedModuleUids.indexOf(item.uid)
    let installedVersion = ''
    if (idx !== -1) {
        const installed = state.installedModule[idx]
        item.state = installed.state
        item.title = installed.title || item.title
        item.version = installed.version
        item.stateTag = moduleStatus(installed.state, installed.failed_operation)
        installedVersion = installed.version
    } else {
        item.state = 0
        item.stateTag = moduleStatus(0)
    }
    item.tags = appendInstallTags(Array.isArray(item.tags) ? item.tags : [], installedVersion, item.new_version)
    return item
}

/**
 * 本地插件筛选
 * 仅显示已上传/安装的插件
 */
const modulesOnlyLocalHandle = (modules: MarketPlugin[] | undefined) => {
    if (!state.table.onlyLocal) return modules ?? []
    return (modules ?? []).filter((item) => state.installedModuleUids.indexOf(item.uid) !== -1)
}

/**
 * 打开插件操作进度弹窗（state.vue）
 * install=安装/启用,disable=禁用,uninstall=卸载
 * keepData 仅卸载使用，决定步骤里有没有「回滚数据」
 * baseline 为操作接口响应里带回的进程标识（boot_at，Unix 毫秒），用于判断进程是否已经重启过
 */
export const openState = (mode: 'install' | 'uninstall' | 'disable', uid: string, baseline = 0, keepData = true) => {
    state.progress.mode = mode
    state.progress.uid = uid
    state.progress.baseline = baseline
    state.progress.keepData = keepData
    state.dialog.state = true
}

/**
 * 更新日志
 */
const toUpdateLog = (logs?: StoreInfo['version_log']): GoodsInfo['update_log'] =>
    (logs || []).map((v) => ({
        version: v.version,
        content: v.introduction,
        detailed_introduction: v.detailed_introduction,
        date: v.created_at,
    }))

/**
 * 市场详情转 GoodsInfo
 */
const marketToGoods = (info: StoreInfo): GoodsInfo => ({
    id: info.id,
    uid: info.uid,
    title: info.title,
    intro: info.introduction,
    author: info.developer?.nickname || '',
    author_url: info.author_url,
    version: info.version_log?.[0]?.version || '',
    logo: info.logo,
    images: info.images?.length ? info.images : info.logo ? [info.logo] : [],
    downloads: info.downloads,
    tags: appendInstallTags(
        (info.tags || []).map((tag) => ({ name: tag.name, type: 'primary' as TagProps['type'] })),
        undefined,
        info.new_version
    ),
    category_id: info.category_id,
    category_name: info.category_name,
    updated_at: info.updated_at || '',
    last_updated_at: info.last_updated_at || '',
    update_log: toUpdateLog(info.version_log),
    state: 0,
    state_name: stateLabel(0),
    type: 'online',
    enable: false,
    present_price: info.present_price,
    original_price: info.original_price,
    currency: info.currency,
    purchased: info.purchased ?? null,
    new_version: info.new_version,
    developer_id: info.developer_id,
    detailed_introduction: info.detailed_introduction,
})

/**
 * 打开插件详情
 * 本地插件走本地状态接口，市场插件走远程市场详情
 */
export const showInfo = async (uid: string) => {
    state.dialog.goodsInfo = true
    state.busy.goodsInfo = true
    try {
        const localItem = state.installedModule.find((item) => item.uid === uid)
        if (localItem) {
            let detail: Partial<PluginInfo> = {}
            try {
                const res = await pluginState(uid, true)
                detail = (res.data.data ?? {}) as PluginInfo
            } catch {
                detail = localItem
            }
            state.detail.info = detail as PluginInfo
            const mergedState = detail.state ?? localItem.state

            let marketInfo: StoreInfo | null = null
            try {
                const res = await storeInfo({ uid, local_version: localItem.version })
                marketInfo = (res.data.data?.info ?? null) as StoreInfo
            } catch (e: any) {
                handleHubAuthError(e)
                marketInfo = null
            }
            state.goodsInfo = {
                ...(marketInfo ? marketToGoods(marketInfo) : localShell(localItem)),
                state: mergedState,
                state_name: detail.state_name ?? localItem.state_name,
                title: detail.title || localItem.title || localItem.uid,
                intro: detail.intro || marketInfo?.introduction || '',
                author: detail.author || marketInfo?.developer?.nickname || '',
                version: detail.version || localItem.version,
                type: 'online',
                enable: mergedState !== PluginState.Disabled,
                // 上次失败的操作（install/disable/uninstall）
                failed_operation: detail.failed_operation || localItem.failed_operation || '',
                tags: appendInstallTags(
                    marketInfo ? (marketInfo.tags || []).map((tag) => ({ name: tag.name, type: 'primary' as TagProps['type'] })) : [],
                    detail.version || localItem.version,
                    marketInfo?.new_version
                ),
                update_log: toUpdateLog(marketInfo?.version_log),
                purchased: marketInfo?.purchased ?? null,
                new_version: marketInfo?.new_version ?? false,
            } as GoodsInfo
        } else {
            state.detail.info = null
            const res = await storeInfo({ uid })
            const info = (res.data.data?.info ?? null) as StoreInfo
            if (!info) {
                ElMessage.error(t('plugin.store.notFound'))
                state.dialog.goodsInfo = false
                return
            }
            state.goodsInfo = { ...marketToGoods(info) } as GoodsInfo
        }
    } catch (e: any) {
        if (!handleHubAuthError(e)) {
            ElMessage.error(errorText(e, t('plugin.store.notFound')))
        }
        state.dialog.goodsInfo = false
    } finally {
        state.busy.goodsInfo = false
    }
}

// ========================== 市场购买 / 支付 ==========================

/**
 * 价格展示文案
 */
export const priceText = (price: number | null | undefined, currency?: string): string => {
    if (price === undefined || price === null) return ''
    if (price <= 0) return t('plugin.store.free')
    if (currency === 'score') return `${price} ${t('plugin.store.score')}`
    return `¥${price}`
}

/**
 * 创建订单，授权已过期时同样可下单，用于续费
 */
export const createOrder = async (goodsID: number): Promise<StoreOrder | null> => {
    if (!ensureHubLogin()) return null
    state.busy.order = true
    try {
        const res = await storeOrder({ goods_id: goodsID })
        const order = (res.data.data?.info ?? null) as StoreOrder | null
        if (!order?.id) {
            ElMessage.error(t('plugin.store.orderFailed'))
            return null
        }
        return order
    } catch (e: any) {
        if (!handleHubAuthError(e)) {
            ElMessage.error(errorText(e, t('plugin.store.orderFailed')))
        }
        return null
    } finally {
        state.busy.order = false
    }
}

const PAY_CHECK_INTERVAL_MS = 3000
let payCheckTimer: number | undefined

/**
 * 停止支付状态轮询
 */
export const stopPayCheck = () => {
    if (payCheckTimer !== undefined) {
        window.clearInterval(payCheckTimer)
        payCheckTimer = undefined
    }
}

/**
 * 订单已支付后的收尾：更新「已购买」标记，续费订单带着新订单号重新预检版本列表
 */
const finishOrder = (order: StoreOrder, renew: boolean) => {
    stopPayCheck()
    state.dialog.pay = false
    if (state.goodsInfo && order.id) {
        state.goodsInfo = {
            ...state.goodsInfo,
            purchased: order.id,
        } as GoodsInfo
    }
    if (renew) {
        openVersionDialog(state.version.mode, state.version.uid, order.id)
    }
}

/**
 * 打开订单支付弹窗
 */
export const openPay = (order: StoreOrder, renew = false) => {
    state.pay.order = order
    state.pay.renew = renew
    state.pay.payType = ''
    state.pay.payInfo = null
    state.dialog.pay = true
}

export type PayType = 'score' | 'wechat' | 'alipay' | 'user-money'

/**
 * 发起支付
 * 积分 / 余额支付直接完成
 * 微信 / 支付宝展示二维码或支付页并轮询支付状态
 */
export const onPay = (payType: PayType) => {
    const order = state.pay.order
    if (!order?.id) return
    if (!ensureHubLogin()) return
    stopPayCheck()
    state.busy.pay = true
    state.pay.payType = payType
    storePay({ order_id: order.id, pay_type: payType })
        .then((res) => {
            const data = (res.data.data ?? {}) as StorePayResult
            const paidOrder = data.info ?? order
            // 积分 / 余额支付（或订单已支付）直接完成
            if (payType === 'score' || payType === 'user-money' || paidOrder.pay_status === 'paid') {
                ElNotification({ type: 'success', message: t('plugin.store.paySuccess') })
                finishOrder(paidOrder, state.pay.renew)
                return
            }

            // 微信 / 支付宝：展示二维码或支付页，轮询支付状态
            if (!state.dialog.pay) return
            if (!data.pay?.code_url) {
                ElMessage.error(t('plugin.store.payFailed'))
                return
            }
            state.pay.payInfo = data.pay
            const renew = state.pay.renew
            payCheckTimer = window.setInterval(() => {
                storePayCheck(paidOrder.sn)
                    .then((checkRes) => {
                        const check = (checkRes.data.data ?? {}) as StorePayCheckResult
                        if (check.status === 'paid') {
                            if (state.pay.payInfo) state.pay.payInfo.status = 'paid'
                            ElNotification({ type: 'success', message: t('plugin.store.paySuccess') })
                            finishOrder(check.info ?? paidOrder, renew)
                            return
                        }
                        if (check.status === 'closed') {
                            stopPayCheck()
                            state.pay.payInfo = null
                            state.pay.payType = ''
                            ElMessage.warning(t('plugin.store.payClosed'))
                        }
                    })
                    .catch((e: any) => {
                        if (handleHubAuthError(e)) stopPayCheck()
                    })
            }, PAY_CHECK_INTERVAL_MS)
        })
        .catch((e: any) => {
            stopPayCheck()
            handleHubAuthError(e)
        })
        .finally(() => {
            state.busy.pay = false
        })
}

/**
 * 购买插件，创建订单
 * 免费订单已直接支付完成，付费订单打开支付弹窗由用户选择支付方式
 */
export const buyPlugin = async (goodsID: number) => {
    return createOrder(goodsID)
        .then((order) => {
            if (!order?.id) return
            if (order.pay_status === 'paid') {
                ElNotification({ type: 'success', message: t('plugin.store.buySuccess') })
                finishOrder(order, false)
                return
            }
            openPay(order, false)
        })
        .catch((e: any) => {
            ElMessage.error(errorText(e, t('common.operationFailed')))
        })
}

// ========================== 市场安装 / 升级 ==========================

/**
 * 打开版本选择弹窗
 * 先做下载预检（授权 / 依赖 / 互斥 / 系统版本），再列出该插件全部版本。
 */
export const openVersionDialog = (mode: 'install' | 'update', uid: string, orderID?: number) => {
    if (!ensureHubLogin()) return
    state.version.mode = mode
    state.version.uid = uid
    state.version.orderID = orderID ?? 0
    state.version.result = null
    state.dialog.version = true
    state.busy.version = true
    return storePreDownload({ uid, order_id: orderID ?? 0, sys_version: state.sysVersion, installed: installedParams() })
        .then((res) => {
            const result = (res.data.data ?? {}) as PreDownloadResult
            // 更新保留「等于本地版本」的那一项（展示为当前版本/已安装），仅过滤低于本地版本的
            if (mode === 'update') {
                const localVersion = state.goodsInfo?.version ?? ''
                result.versions = result.versions.filter((item) => compareVersion(item.version, localVersion) >= 0)
            }
            state.version.result = result
        })
        .catch((e: any) => {
            state.dialog.version = false
            if (!handleHubAuthError(e)) {
                ElMessage.error(errorText(e, t('plugin.index.installFailed')))
            }
        })
        .finally(() => {
            state.busy.version = false
        })
}

/**
 * 安装/更新的统一选版本入口
 */
export const marketUpdate = (uid: string, orderID?: number) => openVersionDialog('update', uid, orderID)
export const marketInstall = (uid: string, orderID?: number) => openVersionDialog('install', uid, orderID)

/**
 * 确认安装/更新指定版本（版本选择弹窗行内「下载并安装」按钮触发）
 */
export const confirmVersionDownload = (version: string) => {
    if (!version) return
    if (!ensureHubLogin()) return
    const { mode, uid, orderID } = state.version
    state.dialog.version = false
    const loadingInstance = ElLoading.service({ fullscreen: true, text: t('plugin.index.installing') })
    const req = mode === 'install' ? storeInstall({ uid, order_id: orderID ?? 0, version }) : storeUpdate({ uid, order_id: orderID ?? 0, version })
    return req
        .then((res) => {
            state.dialog.goodsInfo = false
            // 安装接口返回时后台仍在 air 暂停窗口内
            // 直接打开进度弹窗，由 @done 在初始化完成后统一刷新
            openState('install', uid, res.data.data?.boot_at ?? 0)
        })
        .catch((e: any) => {
            if (!handleHubAuthError(e)) {
                if (!openEnableConfirm(e) && !isNetworkError(e)) {
                    ElMessage.error(errorText(e, t('plugin.index.installFailed')))
                }
            }
        })
        .finally(() => {
            loadingInstance.close()
        })
}

/**
 * 弹窗内续费，下单并支付，成功后用新订单号重新预检（到期后发布的版本随即可下载）
 */
export const renewInVersionDialog = () => {
    const goodsInfo = state.goodsInfo
    if (!goodsInfo?.id) return
    createOrder(goodsInfo.id)
        .then((order) => {
            if (!order?.id) return
            // 已支付（如免费订单）直接刷新版本列表；待支付则打开支付弹窗由用户发起支付
            if (order.pay_status === 'paid') {
                ElNotification({ type: 'success', message: t('plugin.store.buySuccess') })
                finishOrder(order, true)
                return
            }
            openPay(order, true)
        })
        .catch((e: any) => {
            ElMessage.error(errorText(e, t('common.operationFailed')))
        })
}

// ========================== 安装 ==========================

/**
 * 安装 / 启用 / 更新返回的冲突清单：文件冲突与 Go 依赖版本冲突一次返回，
 * 在同一个弹窗里收齐两组决策后重提交（包已在服务端解压）
 */
const openEnableConfirm = (e: any): boolean => {
    const body = e?.data ?? e?.response?.data
    if (body?.code !== -1 || body?.data?.conflictFile === undefined) return false
    const targetUid = body.data.uid
    if (!targetUid) return false
    state.conflict.files = body.data.conflictFile ?? []
    state.conflict.pendingUid = targetUid
    state.conflict.decisions = {}
    state.dep.uid = targetUid
    state.dep.conflicts = body.data.depConflict ?? []
    // 默认采用插件版本（与 go get 原行为一致），用户可逐项改为保留项目版本
    state.dep.decisions = {}
    state.dep.conflicts.forEach((c: DepConflict) => (state.dep.decisions[c.module] = 'use_plugin'))
    state.dialog.conflict = true
    return true
}

export const doInstall = async (uid: string, decisions?: Record<string, string>, depDecisions?: Record<string, string>) => {
    const loadingInstance = ElLoading.service({ fullscreen: true, text: t('plugin.index.installing') })
    return installPlugin(uid, decisions, depDecisions)
        .then((res) => {
            state.dialog.goodsInfo = false
            openState('install', uid, res.data.data?.boot_at ?? 0)
        })
        .catch((e: any) => {
            if (openEnableConfirm(e)) return
            // 安装接口只关闭了业务错误提示（冲突需要弹窗），网络错误由全局拦截器提示
            if (!isNetworkError(e)) {
                ElMessage.error(errorText(e, t('plugin.index.installFailed')))
            }
        })
        .finally(() => {
            loadingInstance.close()
        })
}

export const onEnableConfirm = (decisions: Record<string, string>, depDecisions: Record<string, 'keep_project' | 'use_plugin'>) => {
    state.conflict.decisions = decisions
    state.dep.decisions = depDecisions
    doInstall(state.conflict.pendingUid, decisions, depDecisions)
}

// ========================== 上传 ==========================

export const openUploadInstall = () => {
    if (!ensureHubLogin()) return
    state.dialog.common = true
}

/**
 * 上传插件包（前端只负责上传，新安装还是更新由服务端根据包内 uid 和本地插件状态判断）
 */
export const onUploadFile = async (file: File) => {
    if (!ensureHubLogin()) return
    const loadingInstance = ElLoading.service({ fullscreen: true })
    try {
        const res = await uploadPlugin(file)
        const data = res.data.data ?? {}
        const uid = data.uid ?? ''
        state.dialog.common = false
        state.dialog.goodsInfo = false
        openState('install', uid, data.boot_at ?? 0)
    } catch (e: any) {
        // 上传安装可能触发冲突清单（文件 + 依赖一次返回），交给冲突弹窗处理；
        // 冲突弹窗会接管后续的 /install 重提交，先把上传弹窗收起，避免两层弹窗叠
        if (openEnableConfirm(e)) {
            state.dialog.common = false
            return
        }
        if (handleHubAuthError(e)) return
        if (!isNetworkError(e)) {
            ElMessage.error(errorText(e, t('plugin.index.installFailed')))
        }
    } finally {
        loadingInstance.close()
    }
}

// ========================== 禁用 ==========================

/**
 * 禁用前确认清单：改动文件 + 插件声明的前端依赖（服务端只在清单非空时返回，
 * 两处都为空说明禁用没有任何副作用，服务端直接执行）。
 * 依赖不需要用户决策：禁用会连同插件代码一并移除，仍被其它插件声明的共享包由 WebRemove 保留。
 */
const openModified = (e: any, uid: string): boolean => {
    const body = e?.data ?? e?.response?.data
    if (body?.code !== -1 || body?.data?.modifiedFile === undefined) return false
    state.modified.uid = uid
    state.modified.files = body.data.modifiedFile ?? []
    state.modified.backup = []
    state.modified.deps = body.data.pluginDeps?.web_deps ?? []
    state.dialog.modified = true
    return true
}

export const onModifiedConfirm = (backupFiles: string[]) => {
    state.dialog.modified = false
    disablePlugin(state.modified.uid, backupFiles)
}

/**
 * 禁用插件：后端执行 Disable 钩子后移除插件落位文件并重建（保留归档与两类残留），
 * 期间服务会重启，因此与安装一样打开进度弹窗查看进展与日志。
 * backupFiles 为 undefined 表示首次提交——服务端返回改动文件与依赖清单，
 * 由确认弹窗收集「备份后还原」后重提交；空数组表示「确认且不额外备份」。
 */
export const disablePlugin = async (uid: string, backupFiles?: string[]) => {
    const loadingInstance = ElLoading.service({ fullscreen: true, text: t('plugin.index.disablingPlugin') })
    try {
        // 禁用是两段式（先取清单、确认后带 backupFiles 重提交），两次都由旧进程应答，
        // 因此响应里的 boot_at 始终是 disableRun 启动之前的那个进程
        const res = await changePluginState(uid, false, backupFiles)
        state.dialog.goodsInfo = false
        openState('disable', uid, res.data.data?.boot_at ?? 0)
    } catch (e: any) {
        if (backupFiles === undefined && openModified(e, uid)) return
        ElMessage.error(errorText(e, t('plugin.index.disableFailed')))
    } finally {
        loadingInstance.close()
    }
}

// ========================== 卸载 ==========================

export const openUninstall = (uid: string) => {
    state.uninstall.uid = uid
    state.uninstall.keepData = true
    state.dialog.uninstall = true
}

export const submitUninstall = async () => {
    const { uid, keepData } = state.uninstall
    state.busy.uninstall = true
    const loadingInstance = ElLoading.service({ fullscreen: true })
    try {
        const res = await uninstallPlugin(uid, keepData)
        state.dialog.uninstall = false
        state.dialog.goodsInfo = false
        openState('uninstall', uid, res.data.data?.boot_at ?? 0, keepData)
    } catch (e: any) {
        ElMessage.error(errorText(e, t('plugin.index.uninstallFailed')))
    } finally {
        loadingInstance.close()
        state.busy.uninstall = false
    }
}

function errorText(e: any, fallback: string): string {
    return e?.data?.message ?? e?.response?.data?.message ?? e?.message ?? fallback
}

/**
 * 网络/超时/取消/HTTP 错误（由 request 拦截器统一提示）；业务错误是成功拦截器抛出的 response，带 data 且无 response 字段
 */
function isNetworkError(e: any): boolean {
    return !e?.data || Boolean(e?.response)
}
