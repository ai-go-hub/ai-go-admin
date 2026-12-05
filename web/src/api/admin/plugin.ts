import { hubBase } from '@/api/common'
import { useHubUserInfo } from '@/stores/hubUserInfo'
import request from '@/utils/request'

export const url = '/admin/plugin/'

/**
 * 已安装插件列表
 */
export function pluginList() {
    return request({
        url: url + 'list',
        method: 'POST',
    })
}

/**
 * 单插件状态 + phase + error；
 * withFiles=true 时额外核对用户改动过的文件（md5 扫描，较重）
 */
export function pluginState(uid: string, withFiles = false) {
    return request(
        {
            url: url + 'state',
            method: 'GET',
            params: withFiles ? { uid, files: 1 } : { uid },
        },
        {
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 上传安装包
 * 若为已禁用插件的新版本，服务端自动走更新流程并启用；
 * 成功直接返回操作结果（uid、boot_at）。
 */
export function uploadPlugin(file: File) {
    const form = new FormData()
    form.append('file', file)
    return request(
        {
            url: url + 'upload',
            method: 'POST',
            data: form,
            headers: hubHeaders(),
            timeout: 0,
        },
        {
            // 登录态失效、冲突等由 onUploadFile 统一处理；网络错误仍交给全局提示
            showErrorMessage: false,
        }
    )
}

/**
 * 安装插件；fileConflict 为两段式文件冲突决策（cover / discard），
 * depConflict 为 Go 依赖版本决策（keep_project / use_plugin）
 */
export function installPlugin(uid: string, fileConflict?: Record<string, string>, depConflict?: Record<string, string>) {
    return request(
        {
            url: url + 'install',
            method: 'POST',
            data: { uid, extend: { fileConflict: fileConflict ?? {}, depConflict: depConflict ?? {} } },
            timeout: 0,
        },
        {
            // 文件冲突以 code=-1 返回，由页面弹窗处理；网络错误仍交给全局提示
            showErrorMessage: false,
        }
    )
}

/**
 * 启用 / 禁用状态修改。禁用时 backupFiles 为「备份后还原」的文件清单：
 * 不传表示尚未确认，服务端会先返回改动文件与前端依赖清单；传空数组表示确认且不额外备份。
 * 前端依赖由服务端按插件声明移除（共享包自动保留），数据表去留交给卸载接口
 */
export function changePluginState(uid: string, enable: boolean, backupFiles?: string[]) {
    return request(
        {
            url: url + 'change-state',
            method: 'POST',
            data: { uid, enable, backup_files: backupFiles },
            timeout: 0,
        },
        {
            // 禁用前确认清单以 code=-1 返回，由页面弹窗处理
            showErrorMessage: false,
        }
    )
}

/**
 * 卸载插件。前置必须是已禁用；执行卸载钩子并清理禁用时保留的钩子实现与迁移 SQL。
 * keepData=true 保留数据表，false 在卸载阶段回滚迁移并删表
 */
export function uninstallPlugin(uid: string, keepData = true) {
    return request(
        {
            url: url + 'uninstall',
            method: 'POST',
            data: { uid, keep_data: keepData },
        },
        {
            showErrorMessage: false,
        }
    )
}

/**
 * 启用插件（完整安装流程；Install/Update 时自动调用）。
 * fileConflict 为两段式文件冲突决策，depConflict 为 Go 依赖版本决策
 */
export function enablePlugin(uid: string, fileConflict?: Record<string, string>, depConflict?: Record<string, string>) {
    return request(
        {
            url: url + 'enable',
            method: 'POST',
            data: { uid, extend: { fileConflict: fileConflict ?? {}, depConflict: depConflict ?? {} } },
            timeout: 0,
        },
        {
            // 进度弹窗失败重试：错误由弹窗展示，避免与轮询日志重复刷提示
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 增量读取插件安装/禁用/卸载实时日志
 */
export function pluginLog(uid: string, cursor: number) {
    return request(
        {
            url: url + 'log',
            method: 'GET',
            params: { uid, cursor },
            // 日志读取必须快速返回；不能沿用安装类接口的“无超时”，否则 air 重启时
            // 一个挂起的请求会让进度弹窗永远停在当前 tick，连 10 分钟兜底都触发不了
            timeout: 15000,
        },
        {
            // 轮询接口：air 重启期间失败由弹窗静默重试
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 执行插件初始化（安装/更新后由初始化弹窗触发；仅待初始化或上次失败时可调用）
 */
export function initializePlugin(uid: string) {
    return request(
        {
            url: url + 'initialize',
            method: 'POST',
            data: { uid },
        },
        {
            // 失败由进度弹窗按“等待重启 / 重试”处理，避免每次自动重试都弹一条 Network Error
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 插件市场：服务端下载并安装（下载 + 解压 + 安装均由服务端完成，前端只发一次请求）。
 * 安装包可能较大且包含依赖安装，禁用默认 10s 超时；冲突以 code=-1 + conflictFile 返回。
 */
export function storeInstall(data: Record<string, any>) {
    return request(
        {
            url: url + 'store-install',
            method: 'POST',
            data,
            headers: hubHeaders(),
            timeout: 0,
        },
        {
            // 冲突以 code=-1 返回，由版本弹窗/冲突弹窗处理；网络错误仍交给全局提示
            showErrorMessage: false,
        }
    )
}

/**
 * 插件市场：服务端下载并更新（同上，走更新流程后自动启用）
 */
export function storeUpdate(data: Record<string, any>) {
    return request(
        {
            url: url + 'store-update',
            method: 'POST',
            data,
            headers: hubHeaders(),
            timeout: 0,
        },
        {
            // 冲突以 code=-1 返回，由版本弹窗/冲突弹窗处理；网络错误仍交给全局提示
            showErrorMessage: false,
        }
    )
}

// ====================== 市场服务相关 ======================

/**
 * 请求 Hub 的请求头
 */
const hubHeaders = (): Record<string, string> => {
    const token = useHubUserInfo().token
    return token ? { 'hub-token': token } : {}
}

/**
 * Hub 用户登录
 */
export function hubLogin(data: { username: string; password: string; remember?: boolean; captcha?: any }) {
    return request(
        {
            url: hubBase() + '/user/login',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            convertCase: true,
        }
    )
}

/**
 * Hub 用户注册，成功返回与登录一致的用户信息与令牌
 */
export function hubRegister(data: { username: string; email: string; password: string; code: string; captcha?: any }) {
    return request(
        {
            url: hubBase() + '/user/register',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            convertCase: true,
        }
    )
}

/**
 * Hub 发送邮箱验证码
 */
export function hubEmsSend(data: { event: string; email?: string; captcha?: any }) {
    return request(
        {
            url: hubBase() + '/user/ems/send',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            convertCase: true,
        }
    )
}

/**
 * Hub 用户退出
 */
export function hubLogout() {
    return request({
        url: hubBase() + '/user/logout',
        method: 'POST',
        data: {},
        headers: hubHeaders(),
    })
}

/**
 * Hub 登录配置
 */
export function hubLoginConfig() {
    return request(
        {
            url: hubBase() + '/user/login-config',
            method: 'GET',
            headers: hubHeaders(),
        },
        {
            convertCase: true,
        }
    )
}

/**
 * 插件市场
 */
export function storeModules(params: Record<string, any>) {
    return request({
        url: hubBase() + '/api/store/modules',
        method: 'POST',
        data: params,
        headers: hubHeaders(),
    })
}

/**
 * 插件市场详情
 */
export function storeInfo(data: Record<string, any>) {
    return request(
        {
            url: hubBase() + '/api/store/info',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            // 本地插件打开详情时也会请求此接口，市场查不到该插件属正常场景，
            // 由页面按「无市场信息」回退展示，不在拦截器层弹业务错误
            showErrorMessage: false,
        }
    )
}

/**
 * 插件市场创建订单
 */
export function storeOrder(data: Record<string, any>) {
    return request(
        {
            url: hubBase() + '/api/store/order',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 插件市场支付订单
 */
export function storePay(data: Record<string, any>) {
    return request({
        url: hubBase() + '/api/store/pay',
        method: 'POST',
        data,
        headers: hubHeaders(),
    })
}

/**
 * 插件市场支付状态查询
 */
export function storePayCheck(sn: string) {
    return request(
        {
            url: hubBase() + '/api/store/pay/check',
            method: 'POST',
            data: { sn },
            headers: hubHeaders(),
        },
        {
            // 轮询期间的网络抖动不弹错误提示，由下一次轮询继续兜底
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}

/**
 * 插件市场下载预检
 */
export function storePreDownload(data: Record<string, any>) {
    return request(
        {
            url: hubBase() + '/api/store/pre-download',
            method: 'POST',
            data,
            headers: hubHeaders(),
        },
        {
            // openVersionDialog 的 catch 对所有非登录态错误（含网络错误）自行提示，
            // 拦截器层再弹会重复
            showErrorMessage: false,
            showNetworkErrorMessage: false,
        }
    )
}
