<template>
    <el-dialog v-model="visible" :title="t('plugin.index.enableConfirmTitle')" width="820px" append-to-body>
        <!-- 落位文件冲突 -->
        <template v-if="state.conflict.files.length > 0">
            <div class="plugin-section-title">{{ t('plugin.index.fileConflictTitle') }}</div>
            <el-alert type="warning" :show-icon="true" :closable="false" :title="t('plugin.index.conflictTip')" />
            <el-table :data="fileRows" border max-height="260" class="plugin-confirm-table">
                <el-table-column prop="new_file" :label="t('plugin.index.conflictFile')" min-width="320" show-overflow-tooltip />
                <el-table-column :label="t('plugin.index.conflictSolution')" width="200">
                    <template #default="{ row }">
                        <el-select v-model="row.solution" size="small" style="width: 100%">
                            <el-option :label="t('plugin.index.cover')" value="cover" />
                            <el-option :label="t('plugin.index.discard')" value="discard" />
                        </el-select>
                    </template>
                </el-table-column>
            </el-table>
        </template>

        <!-- 依赖版本冲突 -->
        <template v-if="state.dep.conflicts.length > 0">
            <div class="plugin-section-title">{{ t('plugin.index.depConflictTitle') }}</div>
            <el-alert type="warning" :closable="false" show-icon :title="t('plugin.index.depConflictTip')" />
            <el-table :data="state.dep.conflicts" max-height="240" class="plugin-confirm-table">
                <el-table-column :label="t('plugin.index.depType')" align="center" width="120">
                    <template #default="{ row }">
                        <el-tag size="small" :type="row.type === 'go' ? 'warning' : 'primary'" effect="plain">
                            {{ depTypeLabel(row.type) }}
                        </el-tag>
                    </template>
                </el-table-column>
                <el-table-column prop="module" :label="t('plugin.index.depModule')" align="center" show-overflow-tooltip />
                <el-table-column
                    prop="project_version"
                    :label="t('plugin.index.depProjectVersion')"
                    width="130"
                    align="center"
                    show-overflow-tooltip
                />
                <el-table-column prop="plugin_version" :label="t('plugin.index.depPluginVersion')" width="130" align="center" show-overflow-tooltip />
                <el-table-column :label="t('plugin.index.conflictSolution')" align="center" width="190">
                    <template #default="{ row }">
                        <el-select v-model="state.dep.decisions[row.module]" size="small" style="width: 100%">
                            <el-option :label="t('plugin.index.depUsePlugin')" value="use_plugin" />
                            <el-option :label="t('plugin.index.depKeepProject')" value="keep_project" />
                        </el-select>
                    </template>
                </el-table-column>
            </el-table>
        </template>

        <template #footer>
            <el-button @click="onClose">{{ t('plugin.index.close') }}</el-button>
            <el-button type="primary" @click="confirm">{{ t('plugin.index.continueInstall') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onEnableConfirm, onRefreshTableData } from '../index'
import { state } from '../store'
import type { ConflictRow } from '../types'

const { t } = useI18n()
const visible = defineModel<boolean>()
const fileRows = ref<ConflictRow[]>([])

const depTypeLabel = (type?: string): string => {
    if (type === 'go') return t('plugin.index.depTypeGo')
    if (type === 'web_dev') return t('plugin.index.depTypeWebDev')
    return t('plugin.index.depTypeWeb')
}

// 清单每次重新获取：默认全部「覆盖」，用户可逐项改为放弃
watch(
    () => state.conflict.files,
    (files) => {
        fileRows.value = files.map((item) => ({ ...item, solution: 'cover' as const }))
    },
    { immediate: true, deep: true }
)

const confirm = () => {
    const decisions: Record<string, string> = {}
    for (const row of fileRows.value) {
        decisions[row.new_file] = row.solution || 'cover'
    }
    onEnableConfirm(decisions, { ...state.dep.decisions })
}

/**
 * 关闭即放弃本次安装：插件已处于「冲突待处理」状态，列表数据还是旧的，
 * 必须刷新才能看到它，否则用户会以为插件没上传成功
 */
const onClose = () => {
    visible.value = false
    onRefreshTableData()
}
</script>

<style scoped lang="scss">
.plugin-section-title {
    font-size: 14px;
    font-weight: 600;
    margin: 0 0 8px;
    &:not(:first-child) {
        margin-top: 20px;
    }
}
.plugin-confirm-table {
    margin-top: 10px;
}
</style>
