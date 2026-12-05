import { HUB_USER_INFO } from '@/stores/constant/cacheKey'
import type { HubUserInfo } from '@/stores/interface'
import { difference, pick } from 'lodash-es'
import { defineStore } from 'pinia'

/**
 * Hub 登录用户状态（用于请求插件市场的数据等用途）
 */
export const useHubUserInfo = defineStore('hubUserInfo', {
    state: (): HubUserInfo => {
        return {
            id: 0,
            avatar: '',
            username: '',
            nickname: '',
            lastLoginAt: '',
            lastLoginIp: '',
            money: 0,
            score: 0,
            email: '',
            mobile: '',
            token: '',
        }
    },
    actions: {
        /**
         * 状态批量填充
         * @param state 新状态数据（Hub 登录接口返回的用户字段 + token）
         * @param [exclude=true] 是否排除 token，默认 true；传 false 时连 token 一起填充
         */
        dataFill(state: Record<string, any>, exclude: boolean | string[] = true) {
            if (exclude === true) {
                exclude = ['token']
            } else if (exclude === false) {
                exclude = []
            }

            const allowedKeys = difference(Object.keys(this.$state), exclude)
            this.$patch(pick(state, allowedKeys))
        },
        setToken(token: string) {
            this.token = token
        },
        removeToken() {
            this.token = ''
        },
        clear() {
            this.$patch({
                id: 0,
                avatar: '',
                username: '',
                nickname: '',
                lastLoginAt: '',
                lastLoginIp: '',
                money: 0,
                score: 0,
                email: '',
                mobile: '',
                token: '',
            })
        },
    },
    persist: {
        key: HUB_USER_INFO,
    },
})
