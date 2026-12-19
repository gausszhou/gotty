<template>
  <!-- 网络信息弹窗(点击顶部延迟徽标打开):
       展示连接级网络质量 —— 延迟 / 抖动 / 上下行速度 / 上下行流量。
       数据全部来自 utils/multiplexer.ts 的连接级统计,不按会话拆分:
       整个页面只有一条 WebSocket,按会话切分反而会把同一段链路算多次。 -->
  <Teleport to="body">
    <div
      class="net-overlay"
      role="dialog"
      aria-modal="true"
      :aria-label="t('net.title')"
      @mousedown.self="emit('close')"
      @keydown.esc.window="emit('close')"
    >
      <div class="net-dialog">
        <div class="net-header">
          <span class="net-title">{{ t('net.title') }}</span>
          <span class="net-state" :class="snapshot.connected ? 'state-live' : 'state-down'">
            <span class="net-dot" aria-hidden="true"></span>
            {{ snapshot.connected ? t('net.connected') : t('net.disconnected') }}
          </span>
          <span class="net-spacer"></span>
          <button class="net-close" type="button" :title="t('settings.close')" @click="emit('close')">✕</button>
        </div>

        <dl class="net-grid">
          <div class="net-item">
            <dt>{{ t('net.latency') }}</dt>
            <dd class="net-value">{{ formatMs(snapshot.latencyMs) }}</dd>
          </div>
          <div class="net-item">
            <dt>{{ t('net.jitter') }}</dt>
            <dd class="net-value">{{ formatMs(snapshot.jitterMs) }}</dd>
          </div>
          <div class="net-item">
            <dt>{{ t('net.upSpeed') }}</dt>
            <dd class="net-value">{{ rateText('out') }}</dd>
          </div>
          <div class="net-item">
            <dt>{{ t('net.downSpeed') }}</dt>
            <dd class="net-value">{{ rateText('in') }}</dd>
          </div>
          <div class="net-item">
            <dt>{{ t('net.upTraffic') }}</dt>
            <dd class="net-value">{{ formatBytes(snapshot.bytesOut) }}</dd>
          </div>
          <div class="net-item">
            <dt>{{ t('net.downTraffic') }}</dt>
            <dd class="net-value">{{ formatBytes(snapshot.bytesIn) }}</dd>
          </div>
        </dl>

        <p class="net-hint">{{ t('net.hint') }}</p>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { multiplexer } from '../utils/multiplexer'
import { RateMeter, formatBytes, formatMs, formatSpeed } from '../utils/network'
import { t } from '../utils/i18n'

// 挂载即打开:App 用 v-if 控制生命周期(与设置/端口映射抽屉同一约定),
// 关闭时卸载组件,弹窗内部状态随之重置。
const emit = defineEmits<{
    (e: 'close'): void
}>()

// 250ms 刷新一次:速度取最近约 2s 的窗口,肉眼看到的是平滑值;
// 延迟/抖动跟随连接级 Ping(弹窗打开时被加快到 1s)。
const REFRESH_MS = 250

const snapshot = ref(multiplexer.networkSnapshot())
const meter = new RateMeter(2000)
const rates = ref<{ inBps: number; outBps: number } | null>(null)
let timer: number | null = null

function sample() {
    const next = multiplexer.networkSnapshot()
    snapshot.value = next
    meter.push(performance.now(), next.bytesIn, next.bytesOut)
    rates.value = meter.rates()
}

// rateText 区分"刚打开还没有窗口"与"确实 0 B/s":前者显示 —。
function rateText(direction: 'in' | 'out'): string {
    if (!rates.value) return '—'
    return formatSpeed(direction === 'in' ? rates.value.inBps : rates.value.outBps)
}

onMounted(() => {
    // 弹窗打开期间把 RTT 采样加快到 1s:抖动的样本数才够(默认 5s 要等
    // 半分钟才有可读的抖动)。关闭时恢复默认周期。
    multiplexer.setProbeInterval(1000)
    sample()
    timer = window.setInterval(sample, REFRESH_MS)
})

onBeforeUnmount(() => {
    if (timer != null) {
        window.clearInterval(timer)
        timer = null
    }
    multiplexer.setProbeInterval(null)
})
</script>

<style scoped>
.net-overlay {
    position: fixed;
    inset: 0;
    z-index: var(--z-overlay);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: calc(16px + var(--safe-top)) calc(16px + var(--safe-right))
        calc(16px + var(--safe-bottom)) calc(16px + var(--safe-left));
    background: var(--overlay);
}

.net-dialog {
    width: 360px;
    max-width: 100%;
    background: var(--bg-dialog, #202020);
    color: var(--fg, #cccccc);
    border: 1px solid var(--border-dialog, #313131);
    border-radius: var(--radius-md, 4px);
    box-shadow: var(--shadow-overlay);
    display: flex;
    flex-direction: column;
    overflow: hidden;
}

.net-header {
    display: flex;
    align-items: center;
    gap: var(--gap-sm, 8px);
    padding: 10px 14px;
    border-bottom: 1px solid var(--border-dialog, #313131);
}

.net-title {
    font-size: 13px;
    font-weight: 600;
}

.net-state {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    color: var(--fg-2, #9d9d9d);
}

.net-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--fg-disabled, #6e6e6e);
}

.state-live .net-dot {
    background: var(--net-good);
}

.state-down .net-dot {
    background: var(--net-bad);
}

.net-spacer {
    flex: 1;
}

.net-close {
    border: none;
    background: transparent;
    color: var(--fg-2, #9d9d9d);
    cursor: pointer;
    font-size: 14px;
    padding: 2px 6px;
    border-radius: var(--radius-sm, 3px);
}

.net-close:hover {
    background: var(--hover-toolbar);
}

.net-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: var(--gap-sm, 8px) var(--gap-md, 12px);
    margin: 0;
    padding: 14px;
}

.net-item {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 8px 10px;
    background: var(--bg-dialog, #202020);
    border-radius: var(--radius-sm, 3px);
}

.net-item dt {
    font-size: 11px;
    color: var(--fg-2, #9d9d9d);
}

.net-value {
    margin: 0;
    font-family: var(--font-mono, monospace);
    font-size: var(--font-size-sm, 12px);
    color: var(--fg-bright, #ffffff);
}

.net-hint {
    margin: 0;
    padding: 0 14px 14px;
    font-size: 11px;
    line-height: 1.6;
    color: var(--fg-2, #9d9d9d);
}

@media (max-width: 640px), (pointer: coarse) {
    .net-close {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        min-width: var(--tap-min);
        min-height: var(--tap-min);
        padding: 0;
    }
}

@media (max-width: 640px) {
    .net-dialog {
        width: 100%;
    }

    .net-header {
        padding: 8px 12px;
    }

    .net-grid {
        padding: 12px;
        gap: 8px;
    }

    .net-hint {
        padding: 0 12px 12px;
    }
}
</style>
