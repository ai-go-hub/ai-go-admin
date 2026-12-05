<template>
    <el-dialog v-model="model" class="hub-account-dialog" width="420px" :title="t('common.hubAccount.title')" append-to-body>
        <template v-if="hubUser.token">
            <div v-loading="state.loading" class="userinfo">
                <el-avatar :size="90" :src="hubUser.avatar" />
                <p class="nickname">{{ hubUser.nickname || hubUser.username }}</p>
                <div class="user-data">
                    <span>{{ t('common.hubAccount.score') }} {{ hubUser.score }}</span>
                    <span>{{ t('common.hubAccount.money') }} {{ hubUser.money }}</span>
                </div>
                <el-descriptions class="user-desc" :column="1" size="small" border>
                    <el-descriptions-item v-if="hubUser.email" :label="t('common.hubAccount.email')">
                        {{ hubUser.email }}
                    </el-descriptions-item>
                    <el-descriptions-item v-if="hubUser.mobile" :label="t('common.hubAccount.mobile')">
                        {{ hubUser.mobile }}
                    </el-descriptions-item>
                    <el-descriptions-item :label="t('common.hubAccount.lastLoginAt')">
                        {{ hubUser.lastLoginAt || '-' }}
                    </el-descriptions-item>
                    <el-descriptions-item :label="t('common.hubAccount.lastLoginIp')">
                        {{ hubUser.lastLoginIp || '-' }}
                    </el-descriptions-item>
                </el-descriptions>
                <div class="userinfo-buttons">
                    <el-button :loading="state.logoutLoading" type="warning" @click="onLogout">
                        {{ t('common.hubAccount.logout') }}
                    </el-button>
                </div>
            </div>
        </template>
        <template v-else>
            <div v-loading="state.loading" class="hub-account">
                <div class="hub-tabs">
                    <button
                        v-for="tab in tabList"
                        :key="tab.value"
                        type="button"
                        class="tab-chip"
                        :class="{ 'is-active': state.tab === tab.value }"
                        @click="switchTab(tab.value)"
                    >
                        {{ tab.label }}
                    </button>
                </div>

                <h3 class="ag-title">
                    {{ state.tab === 'login' ? t('common.hubAccount.loginTitle') : t('common.hubAccount.registerTitle') }}
                </h3>

                <el-form
                    v-if="state.tab === 'login'"
                    ref="loginFormRef"
                    :model="state.login"
                    :rules="loginRules"
                    class="hub-form"
                    @keyup.enter="onLoginSubmit"
                >
                    <el-form-item prop="username">
                        <el-input v-model="state.login.username" size="large" :placeholder="t('common.hubAccount.usernamePlaceholder')" />
                    </el-form-item>
                    <el-form-item prop="password">
                        <el-input
                            v-model="state.login.password"
                            type="password"
                            show-password
                            size="large"
                            :placeholder="t('common.hubAccount.passwordPlaceholder')"
                        />
                    </el-form-item>
                    <el-form-item>
                        <el-checkbox v-model="state.login.remember">{{ t('common.hubAccount.remember') }}</el-checkbox>
                    </el-form-item>
                    <el-form-item class="form-buttons">
                        <el-button :loading="state.submitLoading" :disabled="!state.loaded" round type="primary" size="large" @click="onLoginSubmit">
                            {{ t('common.hubAccount.login') }}
                        </el-button>
                    </el-form-item>
                </el-form>

                <el-form v-else ref="registerFormRef" :model="state.register" :rules="registerRules" class="hub-form" @keyup.enter="onRegisterSubmit">
                    <el-form-item prop="username">
                        <el-input v-model="state.register.username" size="large" :placeholder="t('common.hubAccount.usernamePlaceholder')" />
                    </el-form-item>
                    <el-form-item prop="email">
                        <el-input v-model="state.register.email" size="large" :placeholder="t('common.hubAccount.emailPlaceholder')" />
                    </el-form-item>
                    <el-form-item prop="password">
                        <el-input
                            v-model="state.register.password"
                            type="password"
                            show-password
                            size="large"
                            :placeholder="t('common.hubAccount.passwordPlaceholder')"
                        />
                    </el-form-item>
                    <el-form-item prop="code">
                        <div class="code-row">
                            <el-input
                                v-model="state.register.code"
                                maxlength="32"
                                size="large"
                                :placeholder="t('common.hubAccount.codePlaceholder')"
                            />
                            <el-button :loading="state.sendLoading" :disabled="state.countdown > 0" size="large" @click="onSendCode">
                                {{
                                    state.countdown > 0
                                        ? t('common.hubAccount.resendIn', { seconds: state.countdown })
                                        : t('common.hubAccount.sendCode')
                                }}
                            </el-button>
                        </div>
                    </el-form-item>
                    <el-form-item class="form-buttons">
                        <el-button
                            :loading="state.submitLoading"
                            :disabled="!state.loaded"
                            round
                            type="primary"
                            size="large"
                            @click="onRegisterSubmit"
                        >
                            {{ t('common.hubAccount.register') }}
                        </el-button>
                    </el-form-item>
                </el-form>
            </div>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { hubEmsSend, hubLogin, hubLoginConfig, hubLogout, hubRegister } from '@/api/admin/plugin'
import { hubBase } from '@/api/common'
import clickCaptcha from '@/components/clickCaptcha'
import type { ClickRequest } from '@/components/clickCaptcha/index'
import { useHubUserInfo } from '@/stores/hubUserInfo'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const { t } = useI18n()
const hubUser = useHubUserInfo()
const hubBaseURL = computed(() => hubBase())
const model = defineModel<boolean>()
const loginFormRef = ref<FormInstance>()
const registerFormRef = ref<FormInstance>()

interface Props {
    loginCallback?: (res: any) => void
}

const props = withDefaults(defineProps<Props>(), {
    loginCallback: () => {},
})

type TabValue = 'login' | 'register'

const state = reactive({
    loading: false,
    submitLoading: false,
    sendLoading: false,
    logoutLoading: false,
    loaded: false,
    tab: 'login' as TabValue,
    // 发信后的重发倒计时，秒数取 Hub 下发的 send_code_interval
    countdown: 0,
    // 各动作的点选验证码开关，由 Hub 的 login-config 下发
    captcha: false,
    registerCaptcha: false,
    sendCodeCaptcha: false,
    sendCodeInterval: 60,
    login: {
        username: '',
        password: '',
        remember: false,
    },
    register: {
        username: '',
        email: '',
        password: '',
        code: '',
    },
})

const tabList = computed(() => [
    { value: 'login' as TabValue, label: t('common.hubAccount.login') },
    { value: 'register' as TabValue, label: t('common.hubAccount.register') },
])

const loginRules: FormRules = {
    username: [{ required: true, message: t('common.hubAccount.usernamePlaceholder'), trigger: 'blur' }],
    password: [{ required: true, message: t('common.hubAccount.passwordPlaceholder'), trigger: 'blur' }],
}

const registerRules: FormRules = {
    username: [
        { required: true, message: t('common.hubAccount.usernamePlaceholder'), trigger: 'blur' },
        {
            // 与 Hub 服务端的用户名规则保持一致
            validator: (_rule: any, value: string, callback: (error?: Error) => void) => {
                if (!value) return callback()
                if (!/^[a-zA-Z][a-zA-Z0-9_]{2,15}$/.test(value)) {
                    return callback(new Error(t('common.hubAccount.usernameFormat')))
                }
                return callback()
            },
            trigger: 'blur',
        },
    ],
    email: [
        { required: true, message: t('common.hubAccount.emailRequired'), trigger: 'blur' },
        { type: 'email', message: t('common.hubAccount.emailInvalid'), trigger: 'blur' },
    ],
    password: [
        { required: true, message: t('common.hubAccount.passwordPlaceholder'), trigger: 'blur' },
        { min: 6, max: 72, message: t('common.hubAccount.passwordLength'), trigger: 'blur' },
    ],
    code: [{ required: true, message: t('common.hubAccount.codeRequired'), trigger: 'blur' }],
}

let countdownTimer: ReturnType<typeof setInterval> | null = null

const startCountdown = (seconds: number) => {
    if (countdownTimer) clearInterval(countdownTimer)
    state.countdown = seconds
    countdownTimer = setInterval(() => {
        state.countdown -= 1
        if (state.countdown > 0) return
        state.countdown = 0
        if (countdownTimer) clearInterval(countdownTimer)
        countdownTimer = null
    }, 1000)
}

onUnmounted(() => {
    if (countdownTimer) clearInterval(countdownTimer)
})

const loadLoginConfig = () => {
    state.loading = true
    hubLoginConfig()
        .then((res) => {
            const data = res.data.data ?? {}
            state.captcha = !!data.captcha
            state.registerCaptcha = !!data.registerCaptcha
            state.sendCodeCaptcha = !!data.sendCodeCaptcha
            state.sendCodeInterval = Number(data.sendCodeInterval) > 0 ? Number(data.sendCodeInterval) : 60
            // Hub 没有 /user/info 用 login-config 验证本地令牌是否仍有效
            if (data.type !== 'logged_in' && hubUser.token) {
                hubUser.removeToken()
            }
        })
        .finally(() => {
            state.loaded = true
            state.loading = false
        })
}

const switchTab = (tab: TabValue) => {
    if (state.tab === tab) return
    state.tab = tab
    loginFormRef.value?.clearValidate()
    registerFormRef.value?.clearValidate()
}

const onLoginSubmit = () => {
    loginFormRef.value?.validate((valid) => {
        if (!valid) return
        if (state.captcha) {
            clickCaptcha((captcha: ClickRequest) => submitLogin(captcha), { apiBaseURL: hubBaseURL.value })
        } else {
            submitLogin()
        }
    })
}

const submitLogin = (captcha?: ClickRequest) => {
    if (!state.loaded) return
    state.submitLoading = true
    hubLogin({
        username: state.login.username,
        password: state.login.password,
        remember: state.login.remember,
        ...(captcha ? { captcha } : {}),
    })
        .then((res) => {
            const data = res.data.data ?? {}
            if (!data.token) {
                ElMessage.error(t('common.hubAccount.loginFailed'))
                return
            }
            hubUser.dataFill(data, false)
            state.login.password = ''
            ElMessage.success(t('common.hubAccount.loginSuccess'))
            props.loginCallback(res)
        })
        .finally(() => {
            state.submitLoading = false
        })
}

const onSendCode = () => {
    if (state.countdown > 0 || state.sendLoading) return
    registerFormRef.value?.validateField('email', (valid) => {
        if (!valid) return
        if (state.sendCodeCaptcha) {
            clickCaptcha((captcha: ClickRequest) => sendCode(captcha), { apiBaseURL: hubBaseURL.value })
        } else {
            sendCode()
        }
    })
}

const sendCode = (captcha?: ClickRequest) => {
    state.sendLoading = true
    hubEmsSend({
        event: 'user_register',
        email: state.register.email,
        ...(captcha ? { captcha } : {}),
    })
        .then(() => {
            ElMessage.success(t('common.hubAccount.codeSent'))
            // 倒计时与 Hub 的重发间隔一致
            startCountdown(state.sendCodeInterval)
        })
        .finally(() => {
            state.sendLoading = false
        })
}

const onRegisterSubmit = () => {
    registerFormRef.value?.validate((valid) => {
        if (!valid) return
        if (state.registerCaptcha) {
            clickCaptcha((captcha: ClickRequest) => submitRegister(captcha), { apiBaseURL: hubBaseURL.value })
        } else {
            submitRegister()
        }
    })
}

const submitRegister = (captcha?: ClickRequest) => {
    if (!state.loaded) return
    state.submitLoading = true
    hubRegister({
        username: state.register.username,
        email: state.register.email,
        password: state.register.password,
        code: state.register.code,
        ...(captcha ? { captcha } : {}),
    })
        .then((res) => {
            const data = res.data.data ?? {}
            if (!data.token) {
                ElMessage.error(t('common.hubAccount.registerFailed'))
                return
            }
            // 注册成功即返回用户信息与令牌
            hubUser.dataFill(data, false)
            state.register.password = ''
            state.register.code = ''
            state.tab = 'login'
            ElMessage.success(t('common.hubAccount.registerSuccess'))
            props.loginCallback(res)
        })
        .finally(() => {
            state.submitLoading = false
        })
}

const onLogout = () => {
    state.logoutLoading = true
    hubLogout()
        .then(() => {
            ElMessage.success(t('common.hubAccount.logoutSuccess'))
        })
        .finally(() => {
            // 令牌可能已失效，退出以本地清理为准
            hubUser.clear()
            state.logoutLoading = false
        })
}

watch(
    () => state.register.email,
    () => {
        // 邮箱变了，之前发出的验证码与倒计时都不再属于这个目标，回到可重新发送的状态
        if (countdownTimer) {
            clearInterval(countdownTimer)
            countdownTimer = null
        }
        state.countdown = 0
        state.register.code = ''
    }
)

watch(
    () => model.value,
    (visible) => {
        if (visible) {
            state.loaded = false
            loadLoginConfig()
        }
    }
)

// 兼容直接以组件方式使用时的初始打开
if (model.value) {
    loadLoginConfig()
}
</script>

<style scoped lang="scss">
.userinfo {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    padding-bottom: 10px;
    .nickname {
        display: block;
        width: 100%;
        padding-top: 10px;
        text-align: center;
        font-size: var(--el-font-size-large);
        font-weight: bold;
    }
    .account {
        width: 100%;
        text-align: center;
        color: var(--el-text-color-secondary);
        font-size: var(--el-font-size-small);
    }
    .user-data {
        width: 100%;
        padding: 10px 0;
        text-align: center;
        font-size: var(--el-font-size-base);
        span {
            padding: 0 4px;
        }
    }
    .user-desc {
        width: 100%;
        margin-top: 4px;
    }
    .userinfo-buttons {
        width: 100%;
        margin-top: 14px;
        text-align: center;
    }
}

.hub-account {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    padding: 0 20px;
    .hub-tabs {
        display: inline-flex;
        padding: 2px;
        background: var(--el-fill-color-light);
        border-radius: var(--el-border-radius-base);
    }
    .ag-title {
        margin-top: 24px;
    }
    .tab-chip {
        padding: 6px 22px;
        font-size: 13px;
        color: var(--el-text-color-secondary);
        background: transparent;
        border: none;
        border-radius: var(--el-border-radius-base);
        outline: none;
        cursor: pointer;
        transition:
            color 0.25s ease,
            background 0.25s ease,
            box-shadow 0.25s ease;

        &:hover {
            color: var(--el-text-color-primary);
        }
        &.is-active {
            font-weight: 600;
            color: var(--el-color-primary);
            background: var(--el-bg-color);
            box-shadow: 0 2px 6px rgba(0, 0, 0, 0.08);
        }
    }
    .hub-form {
        width: 100%;
        max-width: 350px;
        padding-top: 24px;
        .code-row {
            display: flex;
            gap: 10px;
            width: 100%;
            .el-input {
                flex: 1;
            }
        }
    }
    .form-buttons {
        .el-button {
            width: 100%;
            margin-top: 10px;
            margin-left: 0;
            letter-spacing: 2px;
            font-weight: 300;
        }
    }
}
</style>
