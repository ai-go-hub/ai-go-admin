<template>
    <el-dialog v-model="visible" :title="t('plugin.store.uploadInstall')" width="580px" append-to-body>
        <div class="plugin-upload-install">
            <div class="tips">
                <div class="title">{{ t('plugin.store.uploadWarningTitle') }}</div>
                <div class="tip-item">1. {{ t('plugin.store.uploadWarning1') }}</div>
                <div class="tip-item">2. {{ t('plugin.store.uploadWarning2') }}</div>
                <div class="tip-item">3. {{ t('plugin.store.uploadWarning3') }}</div>
            </div>
            <el-upload
                ref="uploadRef"
                class="plugin-upload-module"
                :show-file-list="false"
                accept=".zip"
                drag
                :auto-upload="false"
                :limit="1"
                @change="onFileChange"
            >
                <Icon size="50px" color="#909399" name="el-upload-filled" />
                <div class="el-upload__text">
                    {{ t('plugin.store.dragTip') }} <em>{{ t('plugin.store.clickUpload') }}</em>
                </div>
            </el-upload>
        </div>
    </el-dialog>
</template>

<script setup lang="ts">
import type { UploadFile, UploadInstance } from 'element-plus'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { onUploadFile } from '../index'

const { t } = useI18n()
const uploadRef = ref<UploadInstance>()

const visible = defineModel<boolean>()

const onFileChange = (file: UploadFile) => {
    if (!file || !file.raw) return
    // 清空 el-upload 内部文件列表：上传失败（如版本冲突/校验失败）后可以直接重新选同一个文件
    uploadRef.value?.clearFiles()
    onUploadFile(file.raw)
}
</script>

<style scoped lang="scss">
.tips {
    padding: 20px;
    background-color: var(--el-bg-color-page);
    border-radius: var(--el-border-radius-base);
    max-width: 460px;
    margin: 0 auto;
    color: var(--el-color-danger);
    .title {
        font-size: var(--el-font-size-base);
        padding-bottom: 6px;
    }
    .tip-item {
        font-size: var(--el-font-size-base);
    }
}
.plugin-upload-module {
    max-width: 460px;
    margin: 30px auto;
}
</style>
