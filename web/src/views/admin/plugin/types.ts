import type { TagProps } from 'element-plus'

/**
 * 插件信息 / 状态视图
 */
export interface PluginInfo {
    uid: string
    title: string
    intro: string
    author: string
    version: string
    state: number
    phase: string
    error: string
    failed_operation?: string
    initialize_operation: string
    from_version: string
    updated_at: string
    state_name?: string
    migration_version?: number
    migration_dirty?: boolean
    migration_exists?: boolean
    modified_files?: string[]
}

/**
 * 两段式文件冲突项（服务端返回，只读；目标是 1:1 落位，new_file 即项目相对路径）
 */
export interface ConflictFile {
    new_file: string
    old_md5: string
    new_md5: string
}

/**
 * 冲突弹窗的一行：附带用户选择，提交时拼成 { new_file: cover|discard }
 */
export interface ConflictRow extends ConflictFile {
    solution: 'cover' | 'discard'
}

/**
 * 禁用前检测到的改动文件（磁盘内容与 .runtime 记录的 md5 不一致）
 */
export interface ModifiedFile {
    path: string
    origin?: string
    exists: boolean
}

/**
 * 插件声明的前端依赖；shared_by 非空表示仍被其它插件声明，禁用时会被保留
 */
export interface PluginDependency {
    name: string
    version?: string
    shared_by?: string[]
    // host=true 表示该包在插件安装前就已被宿主前端使用，禁用时必定保留
    host?: boolean
}

/**
 * 依赖版本冲突：项目 go.mod / package.json 现有版本与插件要求版本不一致
 */
export interface DepConflict {
    // go=服务端依赖,web=前端运行依赖,web_dev=前端开发依赖
    type?: 'go' | 'web' | 'web_dev'
    module: string
    project_version: string
    plugin_version: string
}

/**
 * 市场插件条目（HUB API 返回）
 */
export interface MarketPlugin {
    uid: string
    title: string
    intro: string
    author: string
    author_url: string
    version: string
    logo: string
    images: string[]
    downloads: number
    tags: { name: string; type: TagProps['type'] }[]
    category_id: string | number
    category_name: string
    updated_at: string
    last_updated_at: string
    new_version?: boolean
    update_log: { version: string; content: string; detailed_introduction?: string; date: string }[]
    present_price?: number
    original_price?: number
    currency?: string

    // 以下字段由前端合并安装状态后写入
    state?: number
    stateTag?: { type: TagProps['type']; text: string }
}

/**
 * 市场版本条目（pre-download 返回）
 */
export interface StoreVersion {
    id: number
    title: string
    version: string
    introduction: string
    available_system_version: string
    created_at: string | null

    // 当前授权是否可下载该版本（授权过期后，到期前发布的版本仍为 true）
    downloadable: boolean

    // 版本是否发布于授权到期之后，true 表示需续费才可下载
    published_after_expiry: boolean
}

/**
 * 下载预检结果：授权状态 + 该插件全部正常版本
 */
export interface PreDownloadResult {
    order_id: number

    // confirmed=授权有效,expired=授权已过期；开发者本人为空
    order_status: string
    order_expired: boolean
    versions: StoreVersion[]

    // 授权到期时间
    expired_at: string | null
}

/**
 * 插件详情（市场信息 + 本地安装状态合并视图）
 */
export interface GoodsInfo extends MarketPlugin {
    id?: number
    state: number
    state_name?: string
    type: 'online' | 'local'
    enable: boolean
    phase?: string
    error?: string
    failed_operation?: string
    migration_version?: number
    migration_dirty?: boolean
    migration_exists?: boolean
    modified_files?: string[]
    purchased?: number | null
    developer_id?: number
    detailed_introduction?: string
}

/**
 * 远程市场分类
 */
export interface StoreCategory {
    id: string | number
    name: string
}

/**
 * 远程市场列表条目
 */
export interface StoreModule {
    id: number
    uid: string
    category_id: number
    title: string
    logo: string
    original_price: number
    present_price: number
    currency: string
    downloads: number
    tags: { id: number; name: string }[]
    installed: boolean
    new_version: boolean
}

/**
 * 远程市场详情
 */
export interface StoreInfo {
    id: number
    uid: string
    category_id: number
    category_name: string
    developer_id: number
    developer?: { id: number; nickname: string; avatar: string }
    title: string
    logo: string
    original_price: number
    present_price: number
    currency: string
    images: string[]
    introduction: string
    detailed_introduction: string
    author_url: string
    qq: string
    views: number
    downloads: number
    star: number
    give_score: number
    system_version: string
    last_compatible_version: string
    updated_at: string
    last_updated_at: string
    tags: { id: number; name: string }[]
    version_log: {
        id: number
        title: string
        version: string
        introduction: string
        detailed_introduction: string
        available_system_version: string
        created_at: string
    }[]
    new_version: boolean
    type: string

    // 已支付订单 ID
    purchased: number | null
}

/**
 * 市场订单
 */
export interface StoreOrder {
    id: number
    sn: string
    title: string
    uid: string
    currency: string
    amount: number
    pay_status: string
    // 应付积分与应付金额（分）
    pay?: {
        score?: number
        money?: number
    }
}

/**
 * 微信/支付宝下单返回的支付信息
 */
export interface StorePayInfo {
    // 微信：支付二维码内容；支付宝：嵌入二维码支付页面 HTML（srcdoc）
    code_url?: string
    // 支付方式：wechat / alipay
    method?: string
    // 业务订单号
    out_trade_no?: string
    // pending / paid / closed
    status?: string
}

/**
 * 支付状态查询响应
 */
export interface StorePayCheckResult {
    // pending=待支付,paid=已支付,closed=已关闭
    status: 'pending' | 'paid' | 'closed'
    info?: StoreOrder
}

/**
 * 市场支付响应
 */
export interface StorePayResult {
    info?: StoreOrder
    pay?: StorePayInfo
}
