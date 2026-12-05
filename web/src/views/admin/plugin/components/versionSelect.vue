<template>
    <el-dialog v-model="visible" :title="t('plugin.store.versionSelect')" width="900px" append-to-body>
        <div v-loading="state.busy.version" class="plugin-version-select">
            <el-alert v-if="result?.order_expired" type="warning" :closable="false" show-icon class="version-alert">
                <template #title>
                    {{ t('plugin.store.expiredTip', { time: formatTime(result.expired_at) }) }}
                    <el-button v-if="state.goodsInfo?.id" type="warning" size="small" :loading="state.busy.order" @click="onRenew">
                        {{ t('plugin.store.renew') }}
                    </el-button>
                </template>
            </el-alert>

            <el-table :data="result?.versions ?? []" max-height="380">
                <el-table-column :label="t('plugin.store.version')" align="center" width="110">
                    <template #default="{ row }">
                        <span class="version-bold">{{ row.version }}</span>
                    </template>
                </el-table-column>
                <el-table-column :label="t('plugin.store.publishedAt')" align="center" width="170">
                    <template #default="{ row }">{{ formatTime(row.created_at) }}</template>
                </el-table-column>
                <el-table-column prop="available_system_version" align="center" :label="t('plugin.store.systemRequirement')" width="150" />
                <el-table-column :label="t('common.status')" align="center" width="110">
                    <template #default="{ row }">
                        <el-tag v-if="isInstalled(row)" type="info" size="small">{{ t('plugin.store.currentVersion') }}</el-tag>
                        <el-tag v-else-if="row.downloadable" type="primary" size="small">{{ t('plugin.store.downloadable') }}</el-tag>
                        <el-tag v-else-if="row.published_after_expiry" type="danger" size="small">{{ t('plugin.store.needRenew') }}</el-tag>
                        <el-tag v-else type="info" size="small">{{ t('plugin.store.notDownloadable') }}</el-tag>
                    </template>
                </el-table-column>
                <el-table-column prop="introduction" align="center" :label="t('plugin.store.intro')" show-overflow-tooltip />
                <el-table-column :label="t('common.operate')" align="center" width="170">
                    <template #default="{ row }">
                        <el-button v-if="isInstalled(row)" type="info" size="small" disabled>
                            {{ t('plugin.store.installed') }}
                        </el-button>
                        <el-button v-else-if="row.downloadable" type="primary" size="small" @click="confirmVersionDownload(row.version)">
                            {{ t('plugin.index.install') }}
                        </el-button>
                        <el-tooltip
                            v-else-if="row.published_after_expiry"
                            effect="dark"
                            :content="t('plugin.store.expiredTip', { time: formatTime(result?.expired_at) })"
                            placement="top"
                        >
                            <div class="version-renewal">
                                <el-button type="danger" size="small" :loading="state.busy.order" @click="onRenew">
                                    {{ t('plugin.store.renew') }}
                                </el-button>
                            </div>
                        </el-tooltip>
                        <span v-else>-</span>
                    </template>
                </el-table-column>
            </el-table>
            <div v-if="!state.busy.version && !result?.versions?.length" class="version-empty">
                {{ t('plugin.store.noVersion') }}
            </div>
        </div>
        <template #footer>
            <el-button @click="visible = false">{{ t('plugin.index.close') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { confirmVersionDownload, formatVersion, renewInVersionDialog } from '../index'
import { state } from '../store'

const { t } = useI18n()

const visible = defineModel<boolean>()
const result = computed(() => state.version.result)

/**
 * 项目当前已安装的版本，只取本地已安装插件列表
 */
const localVersion = computed(() => state.installedModule.find((item) => item.uid === state.version.uid)?.version ?? '')

/**
 * 是否当前已安装版本
 */
const isInstalled = (row: { version?: string }): boolean =>
    !!localVersion.value && !!row.version && formatVersion(row.version) === formatVersion(localVersion.value)

const formatTime = (value?: string | null): string => (value ? new Date(value).toLocaleString() : '-')

const onRenew = () => renewInVersionDialog()
</script>

<style scoped lang="scss">
.plugin-version-select {
    min-height: 200px;
    .version-bold {
        font-weight: 600;
    }
}
.version-alert {
    margin-bottom: 12px;
    :deep(.el-alert__title) {
        display: flex;
        align-items: center;
        gap: 10px;
        flex-wrap: wrap;
    }
}
.version-empty {
    padding: 24px 0;
    text-align: center;
    color: var(--el-text-color-secondary);
}
.version-renewal {
    display: flex;
    align-items: center;
    justify-content: center;
}
</style>
