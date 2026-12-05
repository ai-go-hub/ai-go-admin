<template>
    <el-drawer v-model="visible" :title="info?.title || t('plugin.index.detail')" size="540px" append-to-body>
        <template v-if="info">
            <el-descriptions :column="1" border label-width="168px">
                <el-descriptions-item :label="t('plugin.index.uid')">{{ info.uid }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.pluginTitle')">{{ info.title }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.version')">{{ info.version }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.author')">{{ info.author || '-' }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.intro')">{{ info.intro || '-' }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.state')">
                    <StateTag :state="info.state" :label="stateText" />
                    <span v-if="info.phase" class="detail-phase">{{ phaseText }}</span>
                </el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.migrationVersion')">
                    {{ info.migration_exists ? info.migration_version : '-' }}
                </el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.updatedAt')">{{ info.updated_at || '-' }}</el-descriptions-item>
                <el-descriptions-item :label="t('plugin.index.modifiedFiles')">
                    <template v-if="info.modified_files?.length">
                        <div v-for="f in info.modified_files" :key="f" class="detail-file">{{ f }}</div>
                    </template>
                    <span v-else>{{ t('plugin.index.noModified') }}</span>
                </el-descriptions-item>
                <el-descriptions-item v-if="info.error" :label="t('plugin.index.error')">
                    <span class="detail-error">{{ info.error }}</span>
                </el-descriptions-item>
            </el-descriptions>
        </template>
    </el-drawer>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { moduleStatus } from '../state'
import type { PluginInfo } from '../types'
import StateTag from './stateTag.vue'

const { t } = useI18n()
const props = defineProps<{
    modelValue: boolean
    info: PluginInfo | null
}>()
const emit = defineEmits<{
    'update:modelValue': [value: boolean]
}>()

const visible = computed({
    get: () => props.modelValue,
    set: (v: boolean) => emit('update:modelValue', v),
})

// 后端 state_name 只有中文，前端统一按当前语言渲染
const stateText = computed(() => moduleStatus(props.info?.state ?? 0, props.info?.failed_operation).text)

/**
 * phase 是后端枚举值（internal/infra/plugin/state.go 的 Phase* 常量），
 * 详情里展示为可读文案；映射需与后端写入的 phase 一一对应（未收录的原样展示兜底）
 */
const phaseText = computed(() => {
    const map: Record<string, string> = {
        backup: t('plugin.index.stepBackup'),
        go_deps: t('plugin.index.stepGoDeps'),
        web_deps: t('plugin.index.stepWebDeps'),
        migrating: t('plugin.index.phaseMigrating'),
        files: t('plugin.index.phaseFiles'),
        bootstrap: t('plugin.index.stepBootstrap'),
        router: t('plugin.index.stepRouter'),
        hook: t('plugin.index.phaseHook'),
        enable: t('plugin.index.phaseEnable'),
        runtime: t('plugin.index.stepRuntime'),
        prebuild: t('plugin.index.phasePrebuild'),
        // 失败阶段文案
        failed:
            props.info?.failed_operation === 'disable'
                ? t('plugin.index.disableFailed')
                : props.info?.failed_operation === 'uninstall'
                  ? t('plugin.index.uninstallFailed')
                  : t('plugin.index.phaseFailed'),
    }
    const phase = props.info?.phase ?? ''
    return map[phase] ?? phase
})
</script>

<style scoped lang="scss">
.detail-phase {
    margin-left: 8px;
    color: var(--el-text-color-secondary);
}
.detail-file {
    font-size: 12px;
    line-height: 1.7;
    word-break: break-all;
}
.detail-error {
    color: var(--el-color-danger);
    word-break: break-all;
}
</style>
