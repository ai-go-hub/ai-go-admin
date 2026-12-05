<template>
    <div class="plugin-page">
        <TableHeader />
        <Tabs />

        <!-- 插件详情 -->
        <GoodsInfo v-model="state.dialog.goodsInfo" />

        <!-- 上传安装 / 上传更新 -->
        <UploadInstall v-model="state.dialog.common" />

        <!-- 插件市场 Hub 用户登录 -->
        <HubAccount v-model="state.dialog.hubAccount" :login-callback="() => (state.dialog.hubAccount = false)" />

        <!-- 市场下载版本选择 -->
        <VersionSelect v-model="state.dialog.version" />

        <!-- 市场订单支付 -->
        <Pay v-model="state.dialog.pay" />

        <!-- 启用/安装前冲突确认 -->
        <EnableConfirm v-model="state.dialog.conflict" />

        <!-- 禁用前改动文件清单 -->
        <ModifiedFiles v-model="state.dialog.modified" />

        <!-- 插件操作进度弹窗（安装/卸载实时进度 + 命令日志） -->
        <State
            v-model="state.dialog.state"
            :uid="state.progress.uid"
            :mode="state.progress.mode"
            :keep-data="state.progress.keepData"
            :baseline="state.progress.baseline"
            @done="onRefreshTableData"
        />

        <!-- 插件状态详情 -->
        <PluginDetail v-model="state.dialog.detail" :info="state.detail.info" />
    </div>
</template>

<script setup lang="ts">
import HubAccount from '@/layouts/admin/components/hubAccount.vue'
import { closeHotUpdate, openHotUpdate } from '@/utils/vite'
import { onActivated, onDeactivated, onMounted, onUnmounted } from 'vue'
import PluginDetail from './components/detail.vue'
import EnableConfirm from './components/enableConfirm.vue'
import GoodsInfo from './components/goodsInfo.vue'
import ModifiedFiles from './components/modifiedFiles.vue'
import Pay from './components/pay.vue'
import State from './components/state.vue'
import TableHeader from './components/tableHeader.vue'
import Tabs from './components/tabs.vue'
import UploadInstall from './components/uploadInstall.vue'
import VersionSelect from './components/versionSelect.vue'
import { onRefreshTableData } from './index'
import { state } from './store'

// 插件安装/更新/卸载会成批写入项目文件并重启服务，进入页面即关闭 Vite 热更新，
// 避免操作中途触发增量重载打断写入
onMounted(() => {
    onRefreshTableData()
    closeHotUpdate('plugin')
})

onActivated(() => {
    closeHotUpdate('plugin')
})

onDeactivated(() => {
    openHotUpdate('plugin')
})

onUnmounted(() => {
    openHotUpdate('plugin')
})
</script>

<style scoped lang="scss">
.plugin-page {
    padding: var(--ag-main-space);
}
</style>
