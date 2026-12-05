<template>
    <div>
        <el-tabs
            v-loading="state.busy.table"
            :element-loading-text="t('plugin.store.loading')"
            v-model="state.table.params.activeTab"
            type="border-card"
            class="plugin-store-tabs"
            @tab-change="onTabChange"
        >
            <el-tab-pane v-for="cat in state.table.category" :name="String(cat.id)" :key="cat.id" :label="cat.name" class="plugin-store-tab-pane">
                <template v-if="modules.length > 0">
                    <el-row :gutter="15" class="plugin-goods">
                        <el-col :xs="12" :sm="8" :md="8" :lg="6" :xl="4" v-for="item in modules" :key="item.uid" class="plugin-goods-col">
                            <div @click="showInfo(item.uid)" class="plugin-goods-item plugin-suspension">
                                <el-image loading="lazy" fit="cover" class="plugin-goods-img" :src="item.logo" />
                                <div class="plugin-goods-footer">
                                    <div class="plugin-goods-tag" v-if="item.tags && item.tags.length > 0">
                                        <el-tag v-for="(tag, idx) in item.tags" :type="tag.type ? tag.type : 'primary'" :key="idx">
                                            {{ tag.name }}
                                        </el-tag>
                                    </div>
                                    <div class="plugin-goods-title">{{ item.title }}</div>
                                    <div class="plugin-goods-data">
                                        <span class="plugin-download-count">
                                            <Icon name="el-download" color="#c0c4cc" size="13" /> {{ item.downloads || '-' }}
                                        </span>
                                        <div v-if="item.state === PluginState.Uninstalled" class="plugin-goods-price">
                                            <template v-if="priceText(item.present_price, item.currency)">
                                                <span
                                                    v-if="item.original_price && item.original_price !== item.present_price"
                                                    class="plugin-goods-origin-price"
                                                >
                                                    {{ priceText(item.original_price, item.currency) }}
                                                </span>
                                                <span class="plugin-goods-present-price">
                                                    {{ priceText(item.present_price, item.currency) }}
                                                </span>
                                            </template>
                                        </div>
                                        <div v-else-if="item.stateTag" class="plugin-goods-price">
                                            <el-tag effect="dark" :type="item.stateTag.type || 'primary'">
                                                {{ item.stateTag.text }}
                                            </el-tag>
                                        </div>
                                    </div>
                                </div>
                            </div>
                        </el-col>
                    </el-row>
                </template>
                <el-empty v-else class="plugin-empty" :description="t('plugin.store.noMore')" />
            </el-tab-pane>
        </el-tabs>
    </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { loadData, priceText, showInfo } from '../index'
import { PluginState } from '../state'
import { state } from '../store'

const { t } = useI18n()

const modules = computed(() => state.table.modules[state.table.params.activeTab] ?? [])

const onTabChange = () => {
    loadData()
}
</script>

<style scoped lang="scss">
.plugin-goods-item {
    display: block;
    margin-bottom: 15px;
    border-radius: var(--el-border-radius-base);
    background-color: var(--el-fill-color-extra-light);
    box-shadow: var(--el-box-shadow-light);
    cursor: pointer;
}
.plugin-goods-img {
    display: block;
    border-radius: var(--el-border-radius-base);
    border-bottom-left-radius: 0;
    border-bottom-right-radius: 0;
}
.plugin-empty {
    width: 100%;
}
.plugin-goods-footer {
    display: block;
    overflow: hidden;
    padding: 10px 10px 12px 10px;
    .plugin-goods-tag {
        height: 60px;
        overflow: hidden;
        .el-tag {
            margin: 0 6px 6px 0;
        }
    }
    .plugin-goods-title {
        display: block;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        padding-top: 4px;
        font-size: 14px;
        line-height: 18px;
    }
    .plugin-goods-data {
        display: flex;
        align-items: center;
        height: 24px;
        margin-top: 8px;
        .plugin-download-count {
            display: inline-flex;
            align-items: center;
            color: var(--el-text-color-placeholder);
        }
        .plugin-goods-price {
            display: flex;
            align-items: center;
            margin-left: auto;
            .plugin-goods-origin-price {
                margin-right: 6px;
                font-size: 12px;
                color: var(--el-text-color-placeholder);
                text-decoration: line-through;
            }
            .plugin-goods-present-price {
                font-size: 14px;
                font-weight: 600;
                color: var(--el-color-danger);
            }
        }
    }
}
.plugin-store-tabs.el-tabs--border-card {
    border: none;
    box-shadow: var(--el-box-shadow-light);
    border-radius: var(--el-border-radius-base);
}
.plugin-store-tabs.el-tabs--border-card :deep(.el-tabs__header) {
    background-color: var(--el-fill-color-light);
    border-bottom: none;
    border-radius: var(--el-border-radius-base);
}
.plugin-store-tabs.el-tabs--border-card :deep(.el-tabs__item.is-active) {
    border: 1px solid transparent;
}
.plugin-store-tabs.el-tabs--border-card :deep(.el-tabs__nav-wrap) {
    border-radius: var(--el-border-radius-base);
}
:deep(.plugin-store-tabs) .el-tabs__content {
    padding: 15px 15px 0 15px;
    min-height: 350px;
}
@media screen and (max-width: 520px) {
    .plugin-goods {
        .plugin-goods-col {
            max-width: 100%;
            flex-basis: 100%;
        }
    }
}
</style>
