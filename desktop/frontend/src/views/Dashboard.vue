<script setup>
import { computed, onActivated, onDeactivated, ref } from 'vue'
import { GetConfig, GetRequestSummaries, GetStatus, StartProxy, StopProxy } from '../../wailsjs/go/main/App.js'
import { ClipboardSetText } from '../../wailsjs/runtime'

const props = defineProps({
  shellStatus: {
    type: Object,
    default: () => ({ running: false, addr: '', models: 0 })
  }
})

const emit = defineEmits(['status', 'notice', 'open-failures', 'open-request-detail'])

const status = ref(props.shellStatus)

const config = ref({})
const requests = ref([])
const hours = ref(24)
const now = ref(Date.now())
const proxyLoading = ref(false)
const ready = ref(false)
const loadError = ref(false)
let interval

const isRunning = computed(() => Boolean(status.value.running))
const endpoint = computed(() => `http://${status.value.addr}`)
const listenAddress = computed(() => {
  const host = config.value.Host || '127.0.0.1'
  return status.value.addr || `${host.includes(':') && !host.startsWith('[') ? `[${host}]` : host}:${config.value.Port || 8095}`
})

const hour = 3600000
const start = computed(() => now.value - hours.value * hour)
const usagePaths = new Set(['/v1/messages', '/v1/chat/completions', '/v1/completions', '/v1/responses'])
const dailySamples = computed(() => requests.value
  .map((request) => ({ ...request, at: Date.parse(request.createdAt), ms: durationMs(request.duration) }))
  .filter((request) => request.at >= now.value - 24 * hour && request.at <= now.value && request.method === 'POST' && usagePaths.has(request.path)))
const samples = computed(() => dailySamples.value.filter((request) => request.at >= start.value))
const dailyFailures = computed(() => dailySamples.value.filter(failed).length)
const cacheStats = computed(() => {
  let cached = 0
  let input = 0
  let reported = 0
  for (const request of dailySamples.value) {
    if (!request.trace?.cacheUsageKnown) continue
    cached += request.trace.cachedTokens || 0
    input += request.inputTokens || 0
    reported++
  }
  return { cached, reported, rate: input > 0 ? cached / input : null }
})
function failed(request) {
  return request.statusCode >= 400 || request.diagnosis?.status === 'error'
}
const successful = computed(() => samples.value.filter((request) =>
  request.statusCode >= 200 && request.statusCode < 300 && !failed(request)))
const latencyPoints = computed(() => samples.value.filter((request) => Number.isFinite(request.ms)))
const latencyMax = computed(() => Math.max(1, ...latencyPoints.value.map((request) => request.ms)))
const median = computed(() => percentile(successful.value.map((request) => request.ms), 0.5))
const firstActivitySamples = computed(() => successful.value
  .map((request) => request.trace?.firstActivityMs).filter(Number.isFinite))
const firstActivity = computed(() => percentile(firstActivitySamples.value, 0.5))
function usageTotals(records) {
  return records.reduce((total, request) => ({
  input: total.input + (request.inputTokens || 0),
  output: total.output + (request.outputTokens || 0),
  recorded: total.recorded + Number(hasUsage(request)),
  }), { input: 0, output: 0, recorded: 0 })
}
const totals = computed(() => usageTotals(samples.value))
const dailyTotals = computed(() => hours.value === 24 ? totals.value : usageTotals(dailySamples.value))

const tokenBuckets = computed(() => {
  const count = hours.value === 1 ? 6 : 24
  const intervalMs = hours.value * hour / count
  const buckets = Array.from({ length: count }, (_, index) => ({
    at: start.value + index * intervalMs, input: 0, output: 0, recorded: 0,
  }))
  for (const request of samples.value) {
    if (!hasUsage(request)) continue
    const index = Math.min(count - 1, Math.floor((request.at - start.value) / intervalMs))
    buckets[index].input += request.inputTokens || 0
    buckets[index].output += request.outputTokens || 0
    buckets[index].recorded++
  }
  return buckets
})
const tokenMax = computed(() => Math.max(1, ...tokenBuckets.value.map((bucket) => bucket.input + bucket.output)))

function hasUsage(request) {
  return Boolean(request.trace?.usageKnown || request.inputTokens || request.outputTokens)
}

function usageLabel(request) {
  return hasUsage(request)
    ? `输入 ${number(request.inputTokens || 0)} / 输出 ${number(request.outputTokens || 0)} Token`
    : '暂无 Token 记录'
}

function pointLabel(request) {
  return `${fullTime(request.at)} · ${request.model || '模型未记录'} · ${formatDuration(request.ms)} · ${usageLabel(request)}${failed(request) ? ' · 失败' : ''}`
}

function durationMs(value) {
  const units = { h: hour, m: 60000, s: 1000, ms: 1, 'µs': 0.001, ns: 0.000001 }
  const parts = [...String(value || '').matchAll(/(\d+(?:\.\d+)?)(ms|µs|ns|h|m|s)/g)]
  return parts.length ? parts.reduce((total, [, number, unit]) => total + Number(number) * units[unit], 0) : NaN
}

function percentile(values, fraction) {
  const sorted = values.filter(Number.isFinite).sort((a, b) => a - b)
  if (!sorted.length) return null
  const index = (sorted.length - 1) * fraction
  const lower = Math.floor(index)
  return sorted[lower] + (sorted[Math.ceil(index)] - sorted[lower]) * (index - lower)
}

function formatDuration(ms) {
  if (ms == null) return '暂无数据'
  return ms < 1000 ? `${Math.round(ms)} 毫秒` : `${Number((ms / 1000).toFixed(2))} 秒`
}

const number = (value) => Number(value).toLocaleString('zh-CN')
const timeLabel = (at) => new Date(at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })
const fullTime = (at) => new Date(at).toLocaleString('zh-CN', { hour12: false })

const axisTicks = computed(() => {
  const current = new Date(now.value)
  const yesterday = new Date(now.value)
  yesterday.setDate(yesterday.getDate() - 1)
  return Array.from({ length: 5 }, (_, index) => {
    const at = start.value + (now.value - start.value) * index / 4
    const date = new Date(at)
    const sameDay = date.toDateString() === current.toDateString()
    const day = sameDay ? '今天' : date.toDateString() === yesterday.toDateString() ? '昨天' : `${date.getMonth() + 1}月${date.getDate()}日`
    return {
      at,
      label: timeLabel(at),
      day: index === 0 || index === 4 ? day : '',
    }
  })
})

async function refresh() {
  try {
    const [nextStatus, nextConfig, nextRequests] = await Promise.all([GetStatus(), GetConfig(), GetRequestSummaries()])
    status.value = nextStatus
    config.value = nextConfig || {}
    requests.value = Array.isArray(nextRequests) ? nextRequests : []
    now.value = Date.now()
    ready.value = true
    loadError.value = false
    emit('status', nextStatus)
  } catch {
    loadError.value = true
  }
}

async function primaryAction() {
  if (!isRunning.value) return toggleProxy()
  try {
    if (!await ClipboardSetText(endpoint.value)) throw new Error('剪贴板不可用')
    emit('notice', '已复制接口地址')
  } catch (error) {
    emit('notice', '复制接口地址失败：' + (error.message || String(error)))
  }
}

async function toggleProxy() {
  proxyLoading.value = true
  try {
    if (isRunning.value) {
      await StopProxy()
      emit('notice', '代理已停止')
    } else {
      await StartProxy()
      emit('notice', '代理已启动')
    }
    await refresh()
  } catch (e) {
    emit('notice', '代理切换失败：' + (e.message || String(e)))
  } finally {
    proxyLoading.value = false
  }
}

async function restartProxy() {
  if (!isRunning.value) return
  proxyLoading.value = true
  try {
    await StopProxy()
    await StartProxy()
    emit('notice', '代理已重启')
    await refresh()
  } catch (e) {
    emit('notice', '代理重启失败：' + (e.message || String(e)))
  } finally {
    proxyLoading.value = false
  }
}

function openRequestDetail(request) {
  emit('open-request-detail', request.id || request.createdAt)
}


onActivated(() => {
  refresh()
  interval = setInterval(() => { if (!document.hidden) refresh() }, 4000)
})
onDeactivated(() => clearInterval(interval))
</script>

<template>
  <div class="page overview-page">
    <div class="page-title">
      <h1>概览</h1>
      <div class="segmented" role="group" aria-label="统计时间范围">
        <button v-for="range in [24, 1]" :key="range" type="button"
          :class="{ active: hours === range }" :aria-pressed="hours === range" @click="hours = range">
          最近 {{ range }} 小时
        </button>
      </div>
    </div>
    <section class="glass-panel overview-proxy" aria-label="代理状态">
      <div>
        <span class="status-chip" :class="isRunning ? 'ok' : 'warn'">{{ isRunning ? '运行中' : '已停止' }}</span>
        <small v-if="status.startedAt && isRunning" class="muted">自 {{ timeLabel(Date.parse(status.startedAt)) }}</small>
      </div>
      <div><span class="muted">监听地址</span><strong>{{ listenAddress }}</strong></div>
      <div><span class="muted">默认模型</span><strong>{{ config.Model || '自动选择' }}</strong></div>
      <div class="button-row wrap">
        <button class="primary-button" type="button" :disabled="proxyLoading || (isRunning && !status.addr)" @click="primaryAction">
          {{ isRunning ? '复制接口地址' : '启动代理' }}
        </button>
        <button v-if="isRunning" class="secondary-button" type="button" :disabled="proxyLoading" @click="toggleProxy">停止</button>
        <button v-if="isRunning" class="secondary-button" type="button" :disabled="proxyLoading" @click="restartProxy">重启</button>
      </div>
    </section>


    <p v-if="loadError" class="muted" role="status">刷新失败。{{ ready ? '当前展示上次读取的记录。' : '' }}</p>
    <section class="glass-panel daily-summary" aria-label="近 24 小时摘要">
      <div class="summary-period">近 24 小时</div>
      <div>
        <span class="muted">缓存命中率</span>
        <strong>{{ cacheStats.rate == null ? '暂无数据' : (cacheStats.rate * 100).toLocaleString('zh-CN', { maximumFractionDigits: 1 }) + '%' }}</strong>
        <small class="muted" title="命中率只统计上报了缓存数据且输入用量准确的请求。">
          {{ number(cacheStats.cached) }} Token 命中 · {{ cacheStats.reported }}/{{ dailySamples.length }} 次上报
        </small>
      </div>
      <div>
        <span class="muted">Token 用量</span>
        <strong>{{ dailyTotals.recorded ? number(dailyTotals.input + dailyTotals.output) : '暂无数据' }}</strong>
        <small v-if="dailyTotals.recorded" class="muted">输入 {{ number(dailyTotals.input) }} · 输出 {{ number(dailyTotals.output) }}</small>
      </div>
      <div>
        <span class="muted">请求量</span>
        <strong>{{ number(dailySamples.length) }} 次</strong>
        <button v-if="dailyFailures" type="button" class="summary-failures" @click="emit('open-failures')">失败 {{ number(dailyFailures) }} 次</button>
        <small v-else class="muted">失败 0 次</small>
      </div>
    </section>
    <div class="overview-charts">
      <section class="glass-panel trend-card">
        <h2>请求速度</h2>
        <div class="speed-metrics" title="典型值取成功请求的中位数。首次响应从代理接收请求到首次收到上游内容。">
          <div>
            <div class="trend-value">{{ formatDuration(median) }}</div>
            <p class="muted">典型总耗时 · {{ number(successful.filter(request => Number.isFinite(request.ms)).length) }} 条样本</p>
          </div>
          <div>
            <div class="trend-value">{{ formatDuration(firstActivity) }}</div>
            <p class="muted">典型首次响应耗时 · {{ number(firstActivitySamples.length) }} 条样本</p>
          </div>
        </div>
        <div v-if="latencyPoints.length" class="trend-chart" aria-label="请求总耗时散点图">
          <div class="axis-max">{{ formatDuration(latencyMax) }}</div>
          <div class="plot">
            <button v-for="(request, index) in latencyPoints" :key="request.id || index"
              class="point" :class="{ failed: failed(request) }" type="button"
              :style="{ left: (request.at - start) / (hours * 3600000) * 100 + '%', bottom: request.ms / latencyMax * 100 + '%' }"
              :title="pointLabel(request)" :aria-label="pointLabel(request)"
              @click="openRequestDetail(request)" />
          </div>
          <div class="axis-time">
            <span v-for="tick in axisTicks" :key="tick.at"><small v-if="tick.day">{{ tick.day }}</small>{{ tick.label }}</span>
          </div>
          <p class="muted">每点一条请求，红色方点表示失败。</p>
        </div>
        <p v-else class="empty-state">{{ ready ? '这段时间暂无耗时记录' : '正在读取记录…' }}</p>
      </section>

      <section class="glass-panel trend-card">
        <h2>Token 消耗</h2>
        <div v-if="hours !== 24" class="trend-value">{{ totals.recorded ? number(totals.input + totals.output) + ' Token' : '暂无记录' }}</div>
        <p v-if="hours !== 24" class="muted" :title="`有用量记录 ${totals.recorded} / ${samples.length} 次。历史记录可能包含估算。`">输入 {{ number(totals.input) }} · 输出 {{ number(totals.output) }} · {{ number(samples.length) }} 次请求</p>
        <div v-if="totals.recorded" class="trend-chart" aria-label="Token 消耗柱状图">
          <div class="axis-max">{{ number(tokenMax) }} Token</div>
          <div class="plot token-plot">
            <div v-for="bucket in tokenBuckets" :key="bucket.at" class="bucket"
              :title="`${fullTime(bucket.at)} 起 · ${bucket.recorded ? `输入 ${number(bucket.input)} / 输出 ${number(bucket.output)}` : '无用量记录'}`">
              <span class="token-in" :style="{ height: bucket.input / tokenMax * 100 + '%' }"></span>
              <span class="token-out" :style="{ bottom: bucket.input / tokenMax * 100 + '%', height: bucket.output / tokenMax * 100 + '%' }"></span>
            </div>
          </div>
          <div class="axis-time">
            <span v-for="tick in axisTicks" :key="tick.at"><small v-if="tick.day">{{ tick.day }}</small>{{ tick.label }}</span>
          </div>
          <p class="muted"><i class="token-in legend"></i> 输入 <i class="token-out legend"></i> 输出 · 每柱 {{ hours === 1 ? '10 分钟' : '1 小时' }}</p>
        </div>
        <p v-else class="empty-state">{{ ready ? '这段时间暂无 Token 用量记录' : '正在读取记录…' }}</p>
            </section>
    </div>

  </div>
</template>

<style scoped>
.overview-page { gap: 10px; }
.overview-page h1 { margin: 0; }
.overview-proxy, .overview-charts { display: grid; gap: 10px; }
.overview-proxy, .trend-card { padding: 10px 12px; }
.overview-proxy { grid-template-columns: minmax(0, .85fr) repeat(2, minmax(0, 1fr)) auto; align-items: center; }
.overview-proxy strong { display: block; margin-top: 4px; overflow-wrap: anywhere; }
.overview-proxy small { margin-inline-start: 8px; }
.overview-proxy .button-row { justify-self: end; }
@media (max-width: 820px) {
  .overview-proxy { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .overview-proxy .button-row { grid-column: 1 / -1; justify-self: start; }
}
.overview-charts { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.trend-card { min-width: 0; }
.trend-card h2 { margin: 0; font-size: 16px; }
.trend-value { margin-top: 10px; font-size: clamp(22px, 3vw, 34px); font-weight: 750; }
.trend-card p { margin: 8px 0; overflow-wrap: anywhere; }
.trend-chart { margin: 8px 0 0; }
.plot { height: clamp(72px, calc(32vh - 64px), 140px); position: relative; margin: 5px 7px; border-left: 1px solid var(--line); border-bottom: 1px solid var(--line); }
.axis-max, .axis-time, .trend-chart p { color: var(--muted); font-size: 12px; }
.axis-time { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); align-items: end; text-align: center; gap: 2px; }
.axis-time span:first-child { text-align: left; }
.axis-time span:last-child { text-align: right; }
.axis-time small { display: block; font-size: inherit; }
.speed-metrics { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.speed-metrics .trend-value { font-size: clamp(19px, 2.55vw, 31px); }
@media (max-width: 520px) {
  .axis-time { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .axis-time span:nth-child(even) { display: none; }
}
.point { position: absolute; width: 8px; height: 8px; padding: 0; border: 0; border-radius: 50%; background: #608bdf; transform: translate(-50%, 50%); cursor: pointer; }
.point.failed { background: #df6067; border-radius: 1px; }
.point:hover, .point:focus-visible { z-index: 1; outline: 2px solid var(--text); }
.token-plot { display: flex; gap: 2px; }
.bucket { flex: 1; position: relative; }
.bucket span { position: absolute; width: 100%; left: 0; bottom: 0; }
.token-in { background: #608bdf; }
.token-out { background: #32a28b; }
.legend { display: inline-block; width: 9px; height: 9px; border-radius: 2px; }
.daily-summary { display: grid; grid-template-columns: auto repeat(3, minmax(0, 1fr)); align-items: center; gap: 8px 16px; padding: 9px 12px; }
.daily-summary > div { min-width: 0; overflow-wrap: anywhere; }
.daily-summary strong, .daily-summary small { display: block; }
.daily-summary strong { margin: 2px 0; font-size: 17px; }
.daily-summary small, .summary-failures, .summary-period { font-size: 12px; }
.summary-period { font-weight: 650; }
.summary-failures { padding: 0; border: 0; background: transparent; color: var(--text); text-decoration: underline; cursor: pointer; }
@media (max-width: 560px) {
  .daily-summary { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-height: 620px) {
  .overview-page { gap: 7px; }
  .overview-proxy, .trend-card { padding-block: 7px; }
  .plot { height: 64px; }
  .trend-value { margin-top: 4px; }
  .trend-card p { margin: 4px 0; }
}
@media (max-width: 820px) { .overview-charts { grid-template-columns: minmax(0, 1fr); } }
</style>
