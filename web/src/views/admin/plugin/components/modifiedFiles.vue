<template>
    <el-dialog v-model="visible" :title="t('plugin.index.modifiedTitle')" width="720px" append-to-body>
        <template v-if="state.modified.files.length > 0">
            <el-alert type="warning" :closable="false" show-icon :title="t('plugin.index.modifiedTip')" />
            <el-table :data="state.modified.files" class="plugin-modified-block" max-height="200">
                <el-table-column prop="path" :label="t('plugin.index.modifiedFile')" show-overflow-tooltip />
                <el-table-column :label="t('plugin.index.backupHeader')" width="190">
                    <template #default="{ row }">
                        <el-checkbox v-model="backupMap[row.path]">{{ t('plugin.index.backup') }}</el-checkbox>
                    </template>
                </el-table-column>
            </el-table>
        </template>

        <!-- 前端依赖 -->
        <template v-if="state.modified.deps.length > 0">
            <el-alert
                type="warning"
                :closable="false"
                show-icon
                :class="{ 'plugin-deps-gap': state.modified.files.length > 0 }"
                :title="t('plugin.index.depsHint')"
            />
            <el-table :data="state.modified.deps" class="plugin-modified-block" max-height="200">
                <el-table-column prop="name" :label="t('plugin.index.depName')" show-overflow-tooltip />
                <el-table-column prop="version" align="center" :label="t('plugin.index.version')" width="140">
                    <template #default="{ row }">{{ row.version || '-' }}</template>
                </el-table-column>
                <el-table-column align="center" :label="t('plugin.index.depSharedHeader')" min-width="220">
                    <template #default="{ row }">
                        <span v-if="row.host">{{ t('plugin.index.depHostOwned') }}</span>
                        <span v-else-if="row.shared_by?.length">{{ row.shared_by.join('、') }}</span>
                        <span v-else>{{ t('plugin.index.depNotShared') }}</span>
                    </template>
                </el-table-column>
            </el-table>
        </template>

        <template #footer>
            <el-button @click="visible = false">{{ t('plugin.index.close') }}</el-button>
            <el-button type="primary" @click="confirm">{{ t('plugin.index.continueDisable') }}</el-button>
        </template>
    </el-dialog>
</template>

<script setup lang="ts">
import { reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onModifiedConfirm } from '../index'
import { state } from '../store'

const { t } = useI18n()
const visible = defineModel<boolean>()
const backupMap = reactive<Record<string, boolean>>({})

// 每次打开清单重置勾选
watch(
    () => state.dialog.modified,
    (open) => {
        if (!open) return
        Object.keys(backupMap).forEach((key) => delete backupMap[key])
        state.modified.files.forEach((f) => (backupMap[f.path] = true))
    },
    { immediate: true }
)

const confirm = () => {
    onModifiedConfirm(state.modified.files.filter((f) => backupMap[f.path]).map((f) => f.path))
}
</script>

<style scoped lang="scss">
.plugin-modified-block {
    margin-top: 12px;
}
.plugin-deps-gap {
    margin-top: 40px;
}
</style>
