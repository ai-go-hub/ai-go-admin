<template>
    <el-dialog
        v-model="visible"
        :title="t('plugin.store.payTitle')"
        width="420px"
        append-to-body
        :close-on-press-escape="false"
        :close-on-click-modal="false"
    >
        <div v-if="order" v-loading="state.busy.pay" class="plugin-pay">
            <div class="pay-order-info">
                <div class="pay-order-item">
                    <span class="pay-order-label">{{ t('plugin.store.orderTitle') }}</span>
                    <span class="pay-order-value">{{ order.title }}</span>
                </div>
                <div class="pay-order-item">
                    <span class="pay-order-label">{{ t('plugin.store.orderSn') }}</span>
                    <span class="pay-order-value">{{ order.sn }}</span>
                </div>
                <div class="pay-order-item">
                    <span class="pay-order-label">{{ t('plugin.store.orderPrice') }}</span>
                    <span class="pay-order-value pay-order-price">{{ orderPrice }}</span>
                </div>
            </div>

            <div v-if="!payInfo" class="pay-buttons">
                <el-button v-if="isScore" type="warning" :loading="state.busy.pay && state.pay.payType === 'score'" @click="onPay('score')">
                    {{ t('plugin.store.payScore') }}
                </el-button>
                <template v-else>
                    <el-button type="success" :loading="state.busy.pay && state.pay.payType === 'wechat'" @click="onPay('wechat')">
                        {{ t('plugin.store.payWechat') }}
                    </el-button>
                    <el-button type="primary" :loading="state.busy.pay && state.pay.payType === 'alipay'" @click="onPay('alipay')">
                        {{ t('plugin.store.payAlipay') }}
                    </el-button>
                    <el-button type="warning" :loading="state.busy.pay && state.pay.payType === 'user-money'" @click="onPay('user-money')">
                        {{ t('plugin.store.payBalance') }}
                    </el-button>
                </template>
            </div>

            <!-- 微信渲染二维码，支付宝通过 iframe srcdoc 渲染嵌入二维码页面 -->
            <div v-else class="pay-qrcode">
                <div class="pay-qr">
                    <QrcodeVue
                        v-if="state.pay.payType === 'wechat' && payInfo.code_url"
                        :value="payInfo.code_url"
                        :size="220"
                        :margin="0"
                        level="H"
                    />
                    <iframe
                        v-else-if="state.pay.payType === 'alipay' && payInfo.code_url"
                        :srcdoc="payInfo.code_url"
                        frameborder="no"
                        border="0"
                        marginwidth="0"
                        marginheight="0"
                        scrolling="no"
                        width="220"
                        height="220"
                        style="overflow: hidden"
                    ></iframe>
                    <div v-if="payInfo.status === 'paid'" class="pay-success">
                        <Icon name="el-circle-check" :size="30" color="var(--el-color-success)" />
                    </div>
                </div>
                <el-alert class="qr-tips" :closable="false" type="success" center>
                    <div class="qr-tips-content">
                        <span v-if="state.pay.payType === 'wechat'">{{ t('plugin.store.payWechatTip') }}</span>
                        <span v-else>{{ t('plugin.store.payAlipayTip') }}</span>
                    </div>
                </el-alert>
            </div>
        </div>
    </el-dialog>
</template>

<script setup lang="ts">
import QrcodeVue from 'qrcode.vue'
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onPay, priceText, stopPayCheck } from '../index'
import { state } from '../store'

const { t } = useI18n()

const visible = defineModel<boolean>()

const order = computed(() => state.pay.order)
const payInfo = computed(() => state.pay.payInfo)

/**
 * 积分销售（订单货币为积分或应付积分为正）
 */
const isScore = computed(() => !!order.value && (order.value.currency === 'score' || (order.value.pay?.score ?? 0) > 0))

const orderPrice = computed(() => {
    const value = order.value
    if (!value) return '-'
    if (isScore.value) {
        return `${value.pay?.score ?? value.amount} ${t('plugin.store.score')}`
    }
    return priceText(value.amount, value.currency)
})

// 手动关闭弹窗时停止支付状态轮询
watch(visible, (value) => {
    if (!value) stopPayCheck()
})
</script>

<style scoped lang="scss">
.plugin-pay {
    .pay-order-info {
        padding-bottom: 12px;
        border-bottom: 1px solid var(--el-border-color-lighter);
        .pay-order-item {
            display: flex;
            line-height: 26px;
            .pay-order-label {
                flex: 0 0 auto;
                min-width: 72px;
                padding-right: 8px;
                color: var(--el-text-color-secondary);
            }
            .pay-order-value {
                flex: 1;
                min-width: 0;
                word-break: break-word;
            }
            .pay-order-price {
                color: var(--el-color-danger);
                font-size: 16px;
                font-weight: bold;
            }
        }
    }
    .pay-buttons {
        display: flex;
        align-items: center;
        justify-content: center;
        gap: 8px;
        padding-top: 20px;
    }
    .pay-qrcode {
        padding-top: 20px;
        .pay-qr {
            display: flex;
            position: relative;
            justify-content: center;
            margin-bottom: 15px;
            .pay-success {
                position: absolute;
                left: calc(50% - 20px);
                top: calc(50% - 20px);
                padding: 5px;
                border-radius: 50%;
                border: 3px solid rgba(103, 194, 58, 0.8);
                background: var(--el-bg-color);
            }
        }
        .qr-tips {
            .qr-tips-content {
                display: flex;
                align-items: center;
                justify-content: center;
            }
        }
    }
}
</style>
