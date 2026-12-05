<template>
    <div>
        <el-dialog
            v-model="visible"
            class="plugin-goods-info-dialog"
            :title="t('plugin.store.detailTitle')"
            width="45%"
            destroy-on-close
            append-to-body
        >
            <el-scrollbar v-loading="state.busy.goodsInfo" :height="500">
                <div>
                    <div v-if="state.goodsInfo" class="plugin-goods-info">
                        <div class="plugin-goods-images">
                            <el-carousel height="260" indicator-position="outside">
                                <el-carousel-item v-for="(image, idx) in state.goodsInfo.images" :key="idx" class="plugin-goods-image-item">
                                    <el-image
                                        fit="contain"
                                        :preview-src-list="state.goodsInfo.images"
                                        :preview-teleported="true"
                                        :initial-index="idx"
                                        :src="image"
                                    />
                                </el-carousel-item>
                            </el-carousel>
                        </div>
                        <div class="plugin-goods-basic">
                            <h3 class="plugin-goods-basic-title">{{ state.goodsInfo.title }}</h3>
                            <div class="plugin-goods-tag" v-if="state.goodsInfo.tags.length">
                                <el-tag v-for="(tag, idx) in state.goodsInfo.tags" :key="idx" :type="tag.type ? tag.type : 'primary'">
                                    {{ tag.name }}
                                </el-tag>
                            </div>
                            <div class="basic-item" v-if="state.goodsInfo.present_price !== undefined">
                                <div class="basic-item-title">{{ t('plugin.store.price') }}</div>
                                <div class="basic-item-content basic-item-price">{{ price }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.author') }}</div>
                                <div class="basic-item-content">
                                    <el-link
                                        v-if="state.goodsInfo.author_url"
                                        type="primary"
                                        target="_blank"
                                        :href="state.goodsInfo.author_url"
                                        rel="noopener noreferrer"
                                    >
                                        {{ state.goodsInfo.author }}
                                    </el-link>
                                    <span v-else>{{ state.goodsInfo.author || '-' }}</span>
                                </div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.intro') }}</div>
                                <div class="basic-item-content">{{ state.goodsInfo.intro || '-' }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.category') }}</div>
                                <div class="basic-item-content">{{ state.goodsInfo.category_name || '-' }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.downloadCount') }}</div>
                                <div class="basic-item-content">{{ state.goodsInfo.downloads || '-' }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.lastUpdated') }}</div>
                                <div class="basic-item-content">{{ state.goodsInfo.last_updated_at || '-' }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.publishedAt') }}</div>
                                <div class="basic-item-content">{{ state.goodsInfo.update_log?.[0]?.date || '-' }}</div>
                            </div>
                            <div class="basic-item">
                                <div class="basic-item-title">{{ t('plugin.store.moduleStatus') }}</div>
                                <div class="basic-item-content">{{ stateText }}</div>
                            </div>

                            <!-- 操作按钮 -->
                            <div v-if="state.localEnv" class="basic-buttons">
                                <!-- 未安装 -->
                                <template v-if="state.goodsInfo.state === PluginState.Uninstalled && state.goodsInfo.id">
                                    <!-- 购买 -->
                                    <el-button v-if="!state.goodsInfo.purchased" type="primary" :loading="state.busy.order" @click="onBuy">
                                        {{ buyText }}
                                    </el-button>
                                    <template v-else>
                                        <el-button type="primary" @click="onMarketInstall">
                                            {{ t('plugin.index.install') }}
                                        </el-button>
                                    </template>
                                </template>

                                <!-- 本地插件 -->
                                <template v-else>
                                    <el-button v-if="canInstall(state.goodsInfo.state)" type="primary" @click="onInstall">
                                        {{ t('plugin.index.install') }}
                                    </el-button>
                                    <el-button v-if="showRetryInit" type="primary" @click="onInit">
                                        {{ state.goodsInfo.state === PluginState.Failed ? t('plugin.index.retry') : t('plugin.index.continueInit') }}
                                    </el-button>
                                    <!-- 禁用/卸载失败 -->
                                    <el-button v-if="failedOperation === 'disable'" type="warning" @click="onDisable">
                                        {{ t('plugin.index.retryDisable') }}
                                    </el-button>
                                    <el-button v-if="failedOperation === 'uninstall'" type="warning" @click="onUninstall">
                                        {{ t('plugin.index.retryUninstall') }}
                                    </el-button>
                                    <el-button v-if="canDisable(state.goodsInfo.state) && failedOperation !== 'disable'" @click="onDisable">
                                        {{ t('plugin.index.disable') }}
                                    </el-button>
                                    <el-button v-if="state.goodsInfo.state === PluginState.Disabled" @click="onEnable">
                                        {{ t('plugin.index.enable') }}
                                    </el-button>

                                    <!-- 更新，仅市场侧发布了新版本时显示，更新必须先禁用 -->
                                    <el-button
                                        v-if="
                                            (state.goodsInfo.state === PluginState.Installed || state.goodsInfo.state === PluginState.Disabled) &&
                                            state.goodsInfo.new_version
                                        "
                                        @click="onUpdate"
                                        type="success"
                                    >
                                        {{ t('plugin.index.update') }}
                                    </el-button>
                                    <el-button
                                        v-if="
                                            (state.goodsInfo.state === PluginState.Disabled ||
                                                state.goodsInfo.state === PluginState.ConflictPending) &&
                                            failedOperation !== 'uninstall'
                                        "
                                        type="danger"
                                        @click="onUninstall"
                                    >
                                        {{ t('plugin.index.uninstall') }}
                                    </el-button>
                                </template>

                                <el-button v-if="state.detail.info" link type="primary" @click="state.dialog.detail = true">
                                    {{ t('plugin.store.stateDetail') }}
                                </el-button>
                            </div>

                            <!-- 非本地环境 -->
                            <div v-else class="basic-buttons">
                                <el-tooltip :content="t('plugin.index.binaryModeTip')" placement="top">
                                    <span>
                                        <el-button type="warning" plain disabled>
                                            {{ t('plugin.index.devOnly') }}
                                        </el-button>
                                    </span>
                                </el-tooltip>
                            </div>
                        </div>
                    </div>

                    <div class="goods-detail" v-if="state.goodsInfo">
                        <MdPreview v-model="state.goodsInfo.detailed_introduction" />
                    </div>

                    <!-- 更新日志 -->
                    <div v-if="state.goodsInfo?.update_log && state.goodsInfo.update_log.length > 0" class="goods-update-log">
                        <h4 class="goods-update-log-title">{{ t('plugin.store.updateLog') }}</h4>
                        <el-timeline>
                            <el-timeline-item
                                v-for="(log, index) in state.goodsInfo.update_log"
                                :key="log.version"
                                center
                                :color="index === 0 ? 'var(--el-color-primary)' : ''"
                                :timestamp="log.date"
                                placement="top"
                            >
                                <el-card class="update-log-card-header">
                                    <template #header>
                                        <div class="card-header">
                                            <span>{{ log.content }}</span>
                                            <span class="card-header-version">{{ log.version }}</span>
                                        </div>
                                    </template>
                                    <MdPreview :model-value="log.detailed_introduction || '- 无详细更新日志'" />
                                </el-card>
                            </el-timeline-item>
                        </el-timeline>
                    </div>
                </div>
            </el-scrollbar>
        </el-dialog>

        <!-- 卸载确认 -->
        <el-dialog v-model="uninstallVisible" :title="t('plugin.index.uninstall')" width="460px" append-to-body>
            <div>{{ t('plugin.index.confirmUninstall') }}</div>
            <div class="plugin-keep">
                <el-checkbox v-model="state.uninstall.keepData">{{ t('plugin.index.keepData') }}</el-checkbox>
                <div class="plugin-hint">{{ t('plugin.index.keepDataTip') }}</div>
            </div>
            <template #footer>
                <el-button @click="state.dialog.uninstall = false">{{ t('plugin.index.close') }}</el-button>
                <el-button type="danger" :loading="state.busy.uninstall" @click="submitUninstall">
                    {{ t('plugin.index.uninstall') }}
                </el-button>
            </template>
        </el-dialog>
    </div>
</template>

<script setup lang="ts">
import { ElMessage, ElMessageBox } from 'element-plus'
import { MdPreview } from 'md-editor-v3'
import 'md-editor-v3/lib/style.css'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
    buyPlugin,
    disablePlugin,
    doInstall,
    formatVersion,
    marketInstall,
    marketUpdate,
    openState,
    openUninstall,
    priceText,
    submitUninstall,
} from '../index'
import { PluginState, canDisable, canInitialize, canInstall, stateLabel } from '../state'
import { state } from '../store'

const { t } = useI18n()

const price = computed(() => {
    const g = state.goodsInfo
    return priceText(g?.present_price, g?.currency)
})

/**
 * 状态纯文本
 */
const stateText = computed(() => {
    const g = state.goodsInfo
    if (!g) return ''
    const label = stateLabel(g.state, failedOperation.value)
    if (g.state === PluginState.Installed && g.version) return `${label} ${formatVersion(g.version)}`
    return label
})

const buyText = computed(() => {
    const g = state.goodsInfo
    if (!g || !g.present_price || g.present_price <= 0) return t('plugin.store.freeGet')
    return t('plugin.store.buy')
})

const onBuy = () => {
    if (!state.goodsInfo || !state.goodsInfo.id) return
    buyPlugin(state.goodsInfo.id)
}

const onMarketInstall = () => {
    if (state.goodsInfo) marketInstall(state.goodsInfo.uid, state.goodsInfo.purchased ?? undefined)
}

const onUpdate = () => {
    if (!state.goodsInfo) return
    // 更新要覆盖插件文件并重建服务，必须先禁用：旧版本的 Disable 钩子在这里完成持久化清理
    if (state.goodsInfo.state !== PluginState.Disabled) {
        ElMessage.warning(t('plugin.index.disableFirst'))
        return
    }
    // 按钮仅在市场侧存在新版本时才渲染，这里直接走市场下载更新包
    marketUpdate(state.goodsInfo.uid, state.goodsInfo.purchased ?? undefined)
}

/** 弹窗显隐由页面控制（一级弹窗）；组件内的卸载确认弹窗是本组件的二级弹窗，自行管理 */
const visible = defineModel<boolean>()

/** 卸载确认弹窗显隐：由本组件的卸载按钮发起 */
const uninstallVisible = computed({
    get: () => state.dialog.uninstall,
    set: (value: boolean) => (state.dialog.uninstall = value),
})

const onInstall = () => {
    if (state.goodsInfo) doInstall(state.goodsInfo.uid)
}

/**
 * 上次失败的操作（install/disable/uninstall）
 */
const failedOperation = computed(() => state.goodsInfo?.failed_operation ?? '')

/**
 * 仅当失败来自安装（或未完成初始化）时显示「重试/继续初始化」
 */
const showRetryInit = computed(
    () => canInitialize(state.goodsInfo?.state ?? 0) && (failedOperation.value === '' || failedOperation.value === 'install')
)

const onInit = () => {
    if (state.goodsInfo) openState('install', state.goodsInfo.uid)
}

const onEnable = () => {
    // 已禁用插件的包仍在 plugin/{uid}/：直接走 /install 重新落位并初始化，
    // 不能走上传安装（上传接口会以「插件已存在」拒绝 Disabled 状态）
    if (state.goodsInfo) doInstall(state.goodsInfo.uid)
}

const onDisable = () => {
    if (!state.goodsInfo) return
    ElMessageBox.confirm(t('plugin.index.disableConfirmTip'), t('plugin.index.disable'), {
        type: 'warning',
        confirmButtonText: t('plugin.index.continueDisable'),
        cancelButtonText: t('common.cancel'),
    })
        .then(() => disablePlugin(state.goodsInfo!.uid))
        .catch(() => {})
}

const onUninstall = () => {
    if (state.goodsInfo) openUninstall(state.goodsInfo.uid)
}
</script>

<style lang="scss">
@media screen and (max-width: 1440px) {
    .plugin-goods-info-dialog {
        --el-dialog-width: 65% !important;
    }
}
@media screen and (max-width: 1280px) {
    .plugin-goods-info-dialog {
        --el-dialog-width: 80% !important;
    }
}
@media screen and (max-width: 1024px) {
    .plugin-goods-info-dialog {
        --el-dialog-width: 92% !important;
    }
}
</style>

<style scoped lang="scss">
.plugin-goods-info {
    display: flex;
    position: relative;
    .plugin-goods-images {
        max-width: 40%;
        width: 350px;
        .plugin-goods-image-item {
            display: flex;
            align-items: center;
            justify-content: center;
        }
        :deep(.el-carousel__indicators) {
            line-height: 10px;
            .el-carousel__indicator {
                padding: 0 var(--el-carousel-indicator-padding-horizontal);
            }
        }
    }
    .plugin-goods-basic {
        position: relative;
        flex: 1;
        padding: 0 15px;
        .plugin-goods-basic-title {
            padding-bottom: 8px;
        }
        .plugin-goods-tag .el-tag {
            margin: 0 6px 6px 0;
        }
        .basic-item {
            display: flex;
            align-items: center;
            padding: 4px 0;
            .basic-item-title {
                flex: 0 0 auto;
                min-width: 80px;
                padding-right: 8px;
                white-space: nowrap;
                font-size: var(--el-font-size-base);
                color: var(--el-text-color-secondary);
            }
            .basic-item-content {
                flex: 1;
                min-width: 0;
                font-size: var(--el-font-size-base);
                color: var(--el-text-color-regular);
                word-break: break-word;
            }
        }
        .basic-item-price {
            font-size: 16px !important;
            color: var(--el-color-danger) !important;
        }
        .goods-phase {
            margin-left: 8px;
            font-size: 12px;
            color: var(--el-text-color-secondary);
        }
        .basic-buttons {
            padding-top: 12px;
        }
    }
}
:deep(.goods-detail) {
    h1,
    h2,
    h3,
    h4,
    h5,
    h6 {
        color: var(--el-color-primary);
    }
}
.goods-update-log {
    margin-top: 12px;
    .goods-update-log-title {
        color: var(--el-color-primary);
        font-size: 16px;
        font-weight: bold;
        padding-bottom: 16px;
        font-family:
            -apple-system, BlinkMacSystemFont, 'Segoe UI Variable', 'Segoe UI', system-ui, ui-sans-serif, Helvetica, Arial, sans-serif,
            'Apple Color Emoji', 'Segoe UI Emoji';
    }
    .update-log-card-header {
        width: 98%;
        .card-header {
            display: flex;
            align-items: center;
            justify-content: space-between;
            .card-header-version {
                color: var(--el-color-primary);
                font-weight: bold;
            }
        }
        :deep(.el-card__body) {
            padding: 10px;
        }
    }
}
@media screen and (max-width: 540px) {
    .plugin-goods-info {
        flex-wrap: wrap;
        .plugin-goods-images {
            max-width: 100%;
            width: 100%;
        }
    }
}
.plugin-hint {
    margin-top: 6px;
    font-size: 12px;
    color: var(--el-text-color-secondary);
}
.plugin-keep {
    padding-top: 12px;
}
</style>
