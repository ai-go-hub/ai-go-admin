<template>
    <el-tag :type="stateTagType(state)" size="small" effect="light">
        {{ label }}
    </el-tag>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { stateLabel, stateTagType } from '../state'

const props = defineProps<{
    state: number
    label?: string
    failedOperation?: string
}>()

const label = computed(() => props.label ?? stateLabel(props.state, props.failedOperation))
</script>
