import { reactive } from 'vue'
import type {
    ConflictFile,
    DepConflict,
    GoodsInfo,
    MarketPlugin,
    ModifiedFile,
    PluginDependency,
    PluginInfo,
    PreDownloadResult,
    StoreOrder,
    StorePayInfo,
} from './types'

/**
 * 插件市场页共享状态
 */
export interface PluginStoreState {
    busy: {
        table: boolean
        goodsInfo: boolean
        // 下单 / 续费
        order: boolean
        // 支付订单
        pay: boolean
        // 版本列表预下载
        version: boolean
        // 卸载提交
        uninstall: boolean
    }
    dialog: {
        goodsInfo: boolean
        common: boolean
        // 启用/安装前冲突确认
        conflict: boolean
        state: boolean
        uninstall: boolean
        detail: boolean
        // 下载版本选择弹窗:install=首次安装,update=升级
        version: boolean
        // Hub 用户登录弹窗
        hubAccount: boolean
        // 禁用前改动文件清单
        modified: boolean
        // 订单支付弹窗
        pay: boolean
    }
    table: {
        modules: Record<string, MarketPlugin[]>
        category: { id: string | number; name: string }[]
        onlyLocal: boolean
        params: {
            quickSearch: string
            activeTab: string
        }
        // 市场列表缓存:loaded=表示首屏分类已拉取,data=为按分类缓存的原始行
        cache: {
            loaded: boolean
            data: Record<string, MarketPlugin[] | undefined>
        }
    }
    installedModule: PluginInfo[]
    installedModuleUids: string[]
    goodsInfo: GoodsInfo | null
    conflict: {
        files: ConflictFile[]
        pendingUid: string
        // 已确认的文件冲突决策:new_file -> cover | discard
        decisions: Record<string, string>
    }
    // 安装 / 卸载 / 禁用进度弹窗载荷
    progress: {
        uid: string
        // install=安装/启用,uninstall=卸载,disable=禁用
        mode: 'install' | 'uninstall' | 'disable'
        // 仅卸载使用：是否保留数据表，决定步骤条里是否出现「回滚数据」
        keepData: boolean
        // 发起操作时服务返回的进程标识（操作接口的 boot_at，Unix 毫秒）
        baseline: number
    }
    // 卸载前确认
    uninstall: {
        uid: string
        // 是否保留插件数据表
        keepData: boolean
    }
    // 禁用前确认，改动文件（backup=勾选「备份后还原」）+ 插件声明的前端依赖（共享包由服务端保留）
    modified: {
        uid: string
        files: ModifiedFile[]
        backup: string[]
        deps: PluginDependency[]
    }
    // 启用前 Go 依赖版本冲突:module -> keep_project | use_plugin
    dep: {
        uid: string
        conflicts: DepConflict[]
        decisions: Record<string, 'keep_project' | 'use_plugin'>
    }
    // 订单支付弹窗
    pay: {
        // 当前订单
        order: StoreOrder | null
        // 是否续费订单
        renew: boolean
        payType: '' | 'score' | 'wechat' | 'alipay' | 'user-money'
        payInfo: StorePayInfo | null
    }
    // 下载版本选择弹窗的数据:install=首次安装,update=升级
    version: {
        mode: 'install' | 'update'
        uid: string
        orderID: number
        result: PreDownloadResult | null
    }
    detail: {
        info: PluginInfo | null
    }
    sysVersion: string
    localEnv: boolean
}

export const state = reactive<PluginStoreState>({
    busy: {
        table: false,
        goodsInfo: false,
        order: false,
        pay: false,
        version: false,
        uninstall: false,
    },
    dialog: {
        goodsInfo: false,
        common: false,
        conflict: false,
        state: false,
        uninstall: false,
        detail: false,
        version: false,
        hubAccount: false,
        modified: false,
        pay: false,
    },
    table: {
        modules: {},
        category: [],
        onlyLocal: false,
        params: {
            quickSearch: '',
            activeTab: 'all',
        },
        cache: {
            loaded: false,
            data: {},
        },
    },
    installedModule: [],
    installedModuleUids: [],
    goodsInfo: null,
    conflict: {
        files: [],
        pendingUid: '',
        decisions: {},
    },
    progress: {
        uid: '',
        mode: 'install',
        keepData: true,
        baseline: 0,
    },
    uninstall: {
        uid: '',
        keepData: true,
    },
    modified: {
        uid: '',
        files: [],
        backup: [],
        deps: [],
    },
    dep: {
        uid: '',
        conflicts: [],
        decisions: {},
    },
    pay: {
        order: null,
        renew: false,
        payType: '',
        payInfo: null,
    },
    version: {
        mode: 'install',
        uid: '',
        orderID: 0,
        result: null,
    },
    detail: {
        info: null,
    },
    sysVersion: '',
    localEnv: true,
})
