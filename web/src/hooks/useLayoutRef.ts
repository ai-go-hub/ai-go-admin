/**
 * 后台布局相关的共享 ref（指向 NavTabs、el-menu、el-scrollbar 等布局或公共组件实例）
 */

import type NavTabs from '@/layouts/admin/components/navBar/tabs.vue'
import { mainHeight } from '@/utils/layout'
import type { MenuInstance, ScrollbarInstance } from 'element-plus'
import type { CSSProperties, Ref } from 'vue'
import { computed, ref, useTemplateRef, watch } from 'vue'

/**
 * 后台顶栏（NavTabs）组件 ref（组件仅默认和经典布局显示）
 */
export const layoutNavTabsRef = ref<InstanceType<typeof NavTabs>>()

/**
 * 后台布局的主体的滚动条组件 ref
 */
export const layoutMainScrollbarRef = ref<ScrollbarInstance>()

/**
 * 后台布局的菜单组件的 ref
 */
export const layoutMenuRef = ref<MenuInstance>()

/**
 * 后台布局的菜单栏滚动条组件的 ref
 * 模板中的静态 ref="layoutMenuScrollbarRef" 会直接回写本 ref；需要显式同步时可使用 useLayoutMenuScrollbarRef()
 */
export const layoutMenuScrollbarRef = ref<ScrollbarInstance>()

/**
 * 后台布局的主体滚动条的额外样式，包括高度
 */
export const layoutMainScrollbarStyle = computed<CSSProperties>(() => mainHeight())

/**
 * 将当前组件中名为 key 的模板 ref 同步到全局共享 ref target，
 * 实例挂载/变化时写入，组件卸载时清空
 * @param key 模板 ref 的字符串名称
 * @param target 需要同步到的全局 ref
 */
const useSharedTemplateRef = <T>(key: string, target: Ref<T | undefined>) => {
    const templateRef = useTemplateRef<T>(key)
    watch(
        templateRef,
        (instance) => {
            target.value = instance ?? undefined
        },
        { immediate: true, flush: 'sync' }
    )
}

/**
 * 将当前组件模板中 ref="layoutNavTabsRef" 绑定的 NavTabs 组件实例同步到全局共享的 layoutNavTabsRef
 * 不能直接使用 layoutNavTabsRef 绑定，调用处编辑器会报已导入未使用
 */
export const useLayoutNavTabsRef = () => {
    useSharedTemplateRef<InstanceType<typeof NavTabs>>('layoutNavTabsRef', layoutNavTabsRef)
}

/**
 * 将当前组件模板中 ref="layoutMainScrollbarRef" 绑定的滚动条组件实例同步到全局共享的 layoutMainScrollbarRef
 * 不能直接使用 layoutMainScrollbarRef 绑定，调用处编辑器会报已导入未使用
 */
export const useLayoutMainScrollbarRef = () => {
    useSharedTemplateRef<ScrollbarInstance>('layoutMainScrollbarRef', layoutMainScrollbarRef)
}

/**
 * 将当前组件模板中 ref="layoutMenuRef" 绑定的菜单组件实例同步到全局共享的 layoutMenuRef
 * 不能直接使用 layoutMenuRef 绑定，调用处编辑器会报已导入未使用
 */
export const useLayoutMenuRef = () => {
    useSharedTemplateRef<MenuInstance>('layoutMenuRef', layoutMenuRef)
}

/**
 * 将当前组件模板中 ref="layoutMenuScrollbarRef" 绑定的菜单栏滚动条组件实例同步到全局共享的 layoutMenuScrollbarRef
 */
export const useLayoutMenuScrollbarRef = () => {
    useSharedTemplateRef<ScrollbarInstance>('layoutMenuScrollbarRef', layoutMenuScrollbarRef)
}
