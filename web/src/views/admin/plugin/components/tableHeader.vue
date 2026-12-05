<template>
    <div>
        <el-alert
            v-if="!state.localEnv"
            class="plugin-table-alert"
            :title="t('plugin.index.binaryModeTip')"
            :closable="false"
            :show-icon="true"
            type="info"
        />
        <div class="plugin-table-header">
            <div class="plugin-header-buttons">
                <el-button :title="t('plugin.store.refresh')" @click="onRefreshTableData" color="#40485b" type="info">
                    <Icon name="el-refresh" color="#ffffff" size="14" />
                </el-button>
                <el-button-group v-if="state.localEnv" class="ml10">
                    <el-button @click="openUploadInstall" :title="t('plugin.store.uploadZipTip')" type="primary">
                        <Icon name="el-upload" color="#ffffff" size="14" />
                        <span class="plugin-header-operate-text">{{ t('plugin.store.uploadInstall') }}</span>
                    </el-button>
                    <el-button
                        @click="localModules"
                        :class="state.table.onlyLocal ? 'local-active' : ''"
                        :title="t('plugin.store.localModuleTip')"
                        type="primary"
                    >
                        <Icon name="el-monitor" color="#ffffff" size="14" />
                        <span class="plugin-header-operate-text">{{ t('plugin.store.localModule') }}</span>
                    </el-button>
                </el-button-group>
                <el-button class="ml10" type="success" @click="onShowHubAccount">
                    <Icon name="el-user" color="#ffffff" size="14" />
                    <span class="plugin-header-operate-text">{{ t('common.hubAccount.title') }}</span>
                </el-button>
            </div>
            <div class="plugin-table-search">
                <el-input
                    v-model="state.table.params.quickSearch"
                    :placeholder="t('plugin.store.searchPlaceholder')"
                    clearable
                    @input="onSearchInput"
                />
            </div>
        </div>
    </div>
</template>

<script setup lang="ts">
import { debounce } from 'lodash-es'
import { useI18n } from 'vue-i18n'
import { loadData, onRefreshTableData, openUploadInstall } from '../index'
import { state } from '../store'

const { t } = useI18n()

const localModules = () => {
    state.table.onlyLocal = !state.table.onlyLocal
    loadData()
}

const onShowHubAccount = () => {
    state.dialog.hubAccount = true
}

const onSearchInput = debounce(() => {
    // 搜索词变化会影响所有分类页，全部缓存一起失效
    state.table.cache.data = {}
    loadData()
}, 500)
</script>

<style scoped lang="scss">
.ml10 {
    margin-left: 10px;
}
.plugin-table-header {
    display: flex;
    align-items: center;
    padding: 10px;
    margin-bottom: 10px;
    background-color: var(--ag-bg-color-overlay);
    border-radius: var(--el-border-radius-base);
}
.plugin-header-operate-text {
    padding-left: 6px;
}
.plugin-table-search {
    margin-left: auto;
}
.local-active {
    border-color: var(--el-button-active-border-color);
    background-color: var(--el-button-active-bg-color);
}
.plugin-table-alert {
    background-color: var(--el-fill-color-darker) !important;
    border: none;
    border-bottom: 0;
    border-bottom-left-radius: 0;
    border-bottom-right-radius: 0;
}
</style>
