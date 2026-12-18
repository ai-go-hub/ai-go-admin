<template>
    <MdPreview v-model="model" :show-code-row-number="showCodeRowNumber" v-bind="$attrs" />
</template>

<script setup lang="ts">
import hljs from 'highlight.js/lib/common'
import 'highlight.js/styles/atom-one-dark.css'
import { config, MdPreview } from 'md-editor-v3'
import 'md-editor-v3/lib/style.css'

defineOptions({
    inheritAttrs: false,
})

const model = defineModel<string>({ default: '' })

withDefaults(
    defineProps<{
        /**
         * 是否显示代码块行号，默认关闭以支持长代码横向滚动
         */
        showCodeRowNumber?: boolean
    }>(),
    {
        showCodeRowNumber: false,
    }
)

// highlight.js 未内置 vue 语法，复用 xml 语法处理模板部分
hljs.registerAliases(['vue'], { languageName: 'xml' })

config({
    editorExtensions: {
        highlight: { instance: hljs },
    },
})
</script>
