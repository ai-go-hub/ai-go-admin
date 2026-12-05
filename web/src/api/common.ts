import type { ClickRequest } from '@/components/clickCaptcha/index'
import { useConfig } from '@/stores/config'
import { uuid } from '@/utils/random'
import request from '@/utils/request'
import type { AxiosRequestConfig } from 'axios'

// ==================== 点选验证码 ====================

export function getClickCaptcha(apiBaseURL?: string) {
    return request({
        url: '/common/captcha/create',
        method: 'GET',
        ...(apiBaseURL ? { baseURL: apiBaseURL } : {}),
    })
}

export function checkClickCaptcha(data: ClickRequest, apiBaseURL?: string) {
    return request(
        {
            url: '/common/captcha/verify',
            method: 'POST',
            data,
            ...(apiBaseURL ? { baseURL: apiBaseURL } : {}),
        },
        {
            showErrorMessage: false,
        }
    )
}

// ==================== 文件上传 ====================

/**
 * 文件上传请求参数
 */
export interface UploadParams {
    // 上传文件
    file: File
    // 业务主题分类，如 avatar、article
    topic?: string
    // 上传驱动，默认 local
    driver?: string
}

/**
 * 文件上传响应
 */
export interface UploadResult {
    // 资源访问地址
    url: string
    // 文件大小（字节）
    size: number
    // 文件后缀
    suffix: string
    // 是否为图片
    isImage: boolean
}

/**
 * 文件上传请求，multipart/form-data 表单
 */
export function upload(params: UploadParams, config?: AxiosRequestConfig) {
    const form = new FormData()
    form.append('file', params.file)
    if (params.topic) form.append('topic', params.topic)
    if (params.driver) form.append('driver', params.driver)

    return request<UploadResult>({
        url: '/common/upload',
        method: 'POST',
        data: form,
        ...(config ?? {}),
    })
}

// ==================== 省份地区 ====================

/**
 * 获取省份地区数据
 */
export function getArea(values: number[] = []) {
    const params: { province?: number; city?: number; uuid: string } = { uuid: uuid() }
    if (values[0]) {
        params.province = values[0]
    }
    if (values[1]) {
        params.city = values[1]
    }
    return request({
        url: '/common/area',
        method: 'GET',
        params,
    })
}

// ==================== 远程下拉 ====================

/**
 * 请求远程下拉框数据
 */
export function selectList(listURL: string, data: AnyObj = {}) {
    return request({
        url: listURL,
        method: 'POST',
        data,
    })
}

// ==================== 站点配置 ====================

/**
 * 获取站点基础配置数据
 */
export function getSiteConfig() {
    return request(
        {
            url: '/common/site-config',
            method: 'GET',
        },
        {
            convertCase: true,
        }
    )
}

// ==================== ping ====================

export function ping() {
    return request(
        {
            url: '/ping',
            method: 'GET',
        },
        {
            showNetworkErrorMessage: false,
        }
    )
}

// ==================== Hub 相关（用于请求插件市场的数据等用途）====================

/**
 * Hub 接口地址；
 * hub_url 是后台配置项，随 /admin/init 的站点配置下发并存入 config 仓库，这里只做取值与前缀裁剪
 */
export const hubBase = (): string => {
    return useConfig().site.hubUrl.replace(/\/$/, '')
}
