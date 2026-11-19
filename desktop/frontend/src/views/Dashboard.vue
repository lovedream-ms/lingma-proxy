<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { GetMetricsSnapshot, GetModels, GetConfig, GetRequestSummaries, GetStatus, GetTokenStats, RefreshModels, StartProxy, StopProxy } from '../../wailsjs/go/main/App.js'
import { ClipboardSetText } from '../../wailsjs/runtime'
import { modelIcon } from '../modelIcons'

const props = defineProps({
  shellStatus: {
    type: Object,
    default: () => ({ running: false, addr: '', models: 0 })
  }
})

const emit = defineEmits(['log', 'status', 'notice', 'open-settings', 'open-requests', 'open-models', 'open-request-detail'])

const status = ref(props.shellStatus)
const models = ref([])
const requests = ref([])
const tokenStats = ref({ totalRequests: 0, successRequests: 0, inputTokens: 0, outputTokens: 0, totalTokens: 0 })
const config = ref({})
const proxyLoading = ref(false)
const modelsLoading = ref(false)
const activeHealthStat = ref('')
const metrics = ref({})
const now = ref(Date.now())
let interval = null
let clockInterval = null
let fastRefreshTick = 0

const endpoint = computed(() => (status.value.addr ? `http://${status.value.addr}` : '未启动'))
const isRunning = computed(() => Boolean(status.value.running))
const transportLabel = computed(() => {
  if (status.value.backend === 'remote' || config.value.Backend === 'remote') return 'Remote API'
  return config.value.Transport || 'auto'
})
const sessionLabel = computed(() => config.value.SessionMode || 'auto')
const runningDuration = computed(() => {
  if (!isRunning.value || !status.value.startedAt) return '未运行'
  const startedAt = new Date(status.value.startedAt).getTime()
  if (!Number.isFinite(startedAt)) return '运行中'
  const seconds = Math.max(0, Math.floor((now.value - startedAt) / 1000))
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  const rest = seconds % 60
  return `${String(hours).padStart(2, '0')}:${String(minutes).padStart(2, '0')}:${String(rest).padStart(2, '0')}`
})
const parsedDurations = computed(() => requests.value.map((request) => parseDurationMs(request.duration)).filter((value) => value > 0))
const healthStats = computed(() => {
  const values = parsedDurations.value
  if (values.length === 0) {
    return { avg: '0', p50: '0', p95: '0', max: '0' }
  }
  const sorted = [...values].sort((a, b) => a - b)
  const avg = Math.round(values.reduce((sum, value) => sum + value, 0) / values.length)
  return {
    avg: formatLatencyStat(avg),
    p50: formatLatencyStat(percentile(sorted, 0.5)),
    p95: formatLatencyStat(percentile(sorted, 0.95)),
    max: formatLatencyStat(Math.round(sorted[sorted.length - 1]))
  }
})
const healthStatDescriptions = {
  avg: '平均耗时：所有请求的平均值，容易被少量超慢请求拉高。',
  p50: '中位耗时：一半请求比它更快，另一半更慢，更接近平时正常速度。',
  p95: '95 分位耗时：95% 的请求都不会超过它，用来看是否偶发明显变慢。',
  max: '最大耗时：这一批里最慢的一次，容易被单个异常请求拉高。'
}
const chartBars = computed(() => {
  const values = parsedDurations.value.slice(0, 36).reverse()
  if (values.length === 0) return []
  const max = Math.max(...values)
  return values.map((value) => Math.max(12, Math.round((value / max) * 100)))
})
const displayRequests = computed(() => {
  if (requests.value.length > 0) return requests.value.slice(0, 7)
  return []
})
const displayModels = computed(() => {
  if (models.value.length > 0) {
    return models.value.map((model) => ({ ...model, online: true }))
  }
  return []
})
const successRate = computed(() => {
  const total = Number(tokenStats.value.totalRequests || 0)
  if (!total) return '0%'
  return `${Math.round((Number(tokenStats.value.successRequests || 0) / total) * 100)}%`
})

// 运行统计卡片读取 /metrics 快照：进程内累计，与日志 7 天淘汰无关。
const metricsToday = computed(() => metrics.value.today || {})
const metricsTotals = computed(() => metrics.value.totals || {})
const metricsLatency = computed(() => metrics.value.latency || {})
const metricsConcurrency = computed(() => metrics.value.concurrency || {})
const metricsUpstream = computed(() => metrics.value.upstream || {})
const metricsUpstreamCounts = computed(() => metricsUpstream.value.counts || {})
const metricsTodayRate = computed(() => {
  const total = Number(metricsToday.value.requests || 0)
  if (!total) return '—'
  return `${(Number(metricsToday.value.success || 0) / total * 100).toFixed(1)}%`
})
const metricsProtocolLine = computed(() => {
  const protocols = metricsToday.value.protocols || {}
  const parts = ['anthropic', 'openai_chat', 'openai_responses']
    .filter((key) => Number(protocols[key] || 0) > 0)
    .map((key) => `${protocolShortName(key)} ${protocols[key]}`)
  return parts.length ? parts.join(' · ') : '暂无请求'
})
const metricsUptime = computed(() => formatUptime(Number(metrics.value.uptimeSeconds || 0)))
const metricsEstimatedLine = computed(() => {
  const share = Number(metricsTotals.value.estimatedShare || 0)
  return `估算口径 ${Math.round(share * 100)}%`
})
const metricsInflightTotal = computed(() => {
  const inflight = metricsConcurrency.value.inflight || {}
  return Number(inflight.queued || 0) + Number(inflight.upstream || 0) + Number(inflight.generating || 0)
})
const metricsChip = computed(() => {
  const failed = Number(metricsToday.value.failed || 0)
  const rate = Number(metricsToday.value.requests || 0) ? Number(metricsToday.value.success || 0) / Number(metricsToday.value.requests || 0) : 1
  if (!isRunning.value) return { label: 'Idle', tone: 'warn' }
  if (failed === 0) return { label: 'Healthy', tone: 'ok' }
  if (rate >= 0.9) return { label: 'Degraded', tone: 'warn' }
  return { label: 'Failing', tone: 'err' }
})
const metricsHourly = computed(() => {
  const buckets = Array.isArray(metrics.value.hourly) ? metrics.value.hourly.slice(-24) : []
  const max = Math.max(1, ...buckets.map((bucket) => Number(bucket.input || 0) + Number(bucket.output || 0)))
  return buckets.map((bucket) => {
    const total = Number(bucket.input || 0) + Number(bucket.output || 0)
    return {
      label: bucket.label,
      input: Number(bucket.input || 0),
      output: Number(bucket.output || 0),
      height: total > 0 ? Math.max(8, Math.round((total / max) * 100)) : 3,
      outputShare: total > 0 ? (Number(bucket.output || 0) / total) * 100 : 0,
      title: `${bucket.label} 输入 ${formatTokenAxis(bucket.input)}K · 输出 ${formatTokenAxis(bucket.output)}K`,
    }
  })
})
const metricsModels = computed(() => {
  const rows = Array.isArray(metrics.value.models) ? metrics.value.models.slice(0, 4) : []
  const total = rows.reduce((sum, row) => sum + Number(row.requests || 0), 0)
  return rows.map((row) => ({
    model: row.model,
    requests: Number(row.requests || 0),
    share: total > 0 ? Math.round((Number(row.requests || 0) / total) * 100) : 0,
  }))
})

function parseDurationMs(duration) {
  const text = String(duration || '').trim()
  if (!text) return 0
  if (text.endsWith('ms')) return Math.round(Number.parseFloat(text))
  if (text.endsWith('s')) return Math.round(Number.parseFloat(text) * 1000)
  return Math.round(Number.parseFloat(text) || 0)
}

function formatLatencyStat(value) {
  const number = Number(value || 0)
  if (!Number.isFinite(number)) return '0'
  if (number < 1000) return `${Math.round(number)} ms`
  if (number < 60000) {
    const seconds = number / 1000
    return `${seconds >= 10 ? seconds.toFixed(1) : seconds.toFixed(2)} s`.replace(/\.00(?=\ss$)/, '').replace(/(\.\d)0(?=\ss$)/, '$1')
  }
  const minutes = number / 60000
  return `${minutes >= 10 ? minutes.toFixed(1) : minutes.toFixed(2)} min`.replace(/\.00(?=\smin$)/, '').replace(/(\.\d)0(?=\smin$)/, '$1')
}

function percentile(sorted, p) {
  if (sorted.length === 0) return 0
  const index = Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * p) - 1))
  return Math.round(sorted[index])
}

function formatNumber(value) {
  const n = Number(value || 0)
  if (n >= 1000000) return `${(n / 1000000).toFixed(1)}M`
  if (n >= 10000) return `${Math.round(n / 1000)}K`
  return n.toLocaleString('zh-CN')
}

function formatTokenAxis(value) {
  const thousands = Number(value || 0) / 1000
  if (thousands >= 100) return String(Math.round(thousands))
  if (thousands >= 10) return thousands.toFixed(0)
  return thousands.toFixed(1)
}

function formatUptime(seconds) {
  const total = Math.max(0, Math.floor(Number(seconds || 0)))
  if (total < 60) return `${total}s`
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  if (hours >= 24) {
    const days = Math.floor(hours / 24)
    return `${days}d${hours % 24}h`
  }
  return `${hours}h${String(minutes).padStart(2, '0')}m`
}

function formatSeconds(value) {
  const seconds = Number(value || 0)
  if (!Number.isFinite(seconds) || seconds <= 0) return '—'
  if (seconds < 10) return `${seconds.toFixed(1)}s`
  return `${Math.round(seconds)}s`
}

function protocolShortName(key) {
  if (key === 'openai_chat') return 'openai'
  if (key === 'openai_responses') return 'responses'
  return key
}

async function refresh(light = false) {
  try {
    const nextStatus = await GetStatus()
    status.value = nextStatus
    emit('status', nextStatus)
    if (nextStatus.running) {
      // In-process snapshot: cheap enough for the light refresh path.
      metrics.value = await GetMetricsSnapshot()
    } else {
      // Drop the previous process' counters so the card cannot show stale totals.
      metrics.value = {}
    }
    if (!light) {
      requests.value = await GetRequestSummaries()
      tokenStats.value = await GetTokenStats()
      config.value = await GetConfig()
      if (nextStatus.running) {
        models.value = await GetModels()
      }
    }
  } catch (e) {
    emit('log', 'error', '刷新仪表盘失败：' + (e.message || String(e)))
  }
}

async function refreshModels() {
  modelsLoading.value = true
  try {
    models.value = await RefreshModels()
    emit('log', 'info', `模型探测完成：${models.value.length} 个`)
    await refresh()
  } catch (e) {
    emit('log', 'error', '模型探测失败：' + (e.message || String(e)) + '。请确认 Lingma / QoderCN 已启动并登录；自动探测失败时可到设置页手动填写 WebSocket、macOS Socket 或 Windows Named Pipe。')
  } finally {
    modelsLoading.value = false
  }
}

async function copyModelName(model) {
  if (!model?.id) return
  try {
    await ClipboardSetText(model.id)
    emit('notice', `已复制模型 ID：${model.id}`)
  } catch (e) {
    try {
      await navigator.clipboard?.writeText(model.id)
      emit('notice', `已复制模型 ID：${model.id}`)
    } catch (fallbackError) {
      emit('log', 'error', '模型 ID 复制失败：' + (fallbackError.message || String(fallbackError)))
    }
  }
}

async function toggleProxy() {
  proxyLoading.value = true
  try {
    if (isRunning.value) {
      await StopProxy()
      emit('log', 'info', '代理已停止')
    } else {
      await StartProxy()
      emit('log', 'info', '代理已启动')
    }
    await refresh()
  } catch (e) {
    emit('log', 'error', '代理切换失败：' + (e.message || String(e)))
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
    emit('log', 'info', '代理已重启')
    await refresh()
  } catch (e) {
    emit('log', 'error', '代理重启失败：' + (e.message || String(e)))
  } finally {
    proxyLoading.value = false
  }
}

function statusClass(code) {
  if (code >= 200 && code < 300) return 'ok'
  if (code >= 400) return 'err'
  return 'warn'
}

function openRequestDetail(request) {
  emit('open-request-detail', request.id || request.createdAt || request.time)
}

function formatDateTime(request) {
  if (request.createdAt) {
    try {
      const date = new Date(request.createdAt)
      const now = new Date()
      const isToday = date.toDateString() === now.toDateString()
      const yesterday = new Date(now)
      yesterday.setDate(yesterday.getDate() - 1)
      const isYesterday = date.toDateString() === yesterday.toDateString()

      const timeStr = date.toLocaleTimeString('zh-CN', { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' })

      if (isToday) {
        return `今天 ${timeStr}`
      } else if (isYesterday) {
        return `昨天 ${timeStr}`
      } else {
        const dateStr = date.toLocaleDateString('zh-CN', { month: '2-digit', day: '2-digit' })
        return `${dateStr} ${timeStr}`
      }
    } catch (e) {
      return request.time || '-'
    }
  }
  return request.time || '-'
}

onMounted(() => {
  refresh()
  interval = setInterval(() => {
    if (document.hidden) return
    fastRefreshTick += 1
    const light = fastRefreshTick % 4 !== 0
    refresh(light)
  }, 2500)
  clockInterval = setInterval(() => {
    now.value = Date.now()
  }, 1000)
})

onUnmounted(() => {
  clearInterval(interval)
  clearInterval(clockInterval)
})
</script>

<template>
  <div class="page">
    <section class="glass-panel status-strip">
      <div class="strip-cell">
        <span class="strip-dot" :class="{ stopped: !isRunning }"></span>
        <div>
          <strong>{{ isRunning ? 'Proxy Running' : 'Proxy Stopped' }}</strong>
          <span>{{ isRunning ? `运行 ${runningDuration}` : runningDuration }}</span>
        </div>
      </div>
      <div class="strip-cell">
        <label>Endpoint</label>
        <a href="#" @click.prevent>{{ endpoint }}</a>
      </div>
      <div class="strip-cell">
        <label>Transport</label>
        <strong>{{ transportLabel }}</strong>
      </div>
      <div class="strip-cell">
        <label>Session</label>
        <strong>{{ sessionLabel }}</strong>
      </div>
      <div class="strip-actions">
        <button :class="{ active: !isRunning }" type="button" :disabled="proxyLoading || isRunning" @click="toggleProxy">启动</button>
        <button :class="{ active: isRunning }" type="button" :disabled="proxyLoading || !isRunning" @click="toggleProxy">停止</button>
        <button type="button" :disabled="proxyLoading || !isRunning" @click="restartProxy">重启</button>
      </div>
    </section>

    <section class="dashboard-grid">
      <div class="glass-panel area-health">
        <div class="panel-header">
          <div>
            <h2>Health <span class="muted">(Last 60s)</span></h2>
            <p>最近 60 秒请求延迟。</p>
          </div>
          <span class="status-chip ok">Healthy</span>
        </div>
        <div class="activity-chart" aria-label="延迟趋势图">
          <span v-for="(height, index) in chartBars" :key="index" class="bar" :style="{ height: `${height}%`, opacity: 0.55 + index / 45 }"></span>
          <span v-if="chartBars.length === 0" class="chart-empty">暂无请求</span>
        </div>
        <div v-if="activeHealthStat" class="health-explainer-float">
          {{ healthStatDescriptions[activeHealthStat] }}
        </div>
        <div class="health-stats" @mouseleave="activeHealthStat = ''">
          <div @mouseenter="activeHealthStat = 'avg'" @focusin="activeHealthStat = 'avg'" @focusout="activeHealthStat = ''">
            <strong>{{ healthStats.avg }}</strong><span>Avg</span>
          </div>
          <div @mouseenter="activeHealthStat = 'p50'" @focusin="activeHealthStat = 'p50'" @focusout="activeHealthStat = ''">
            <strong>{{ healthStats.p50 }}</strong><span>P50</span>
          </div>
          <div @mouseenter="activeHealthStat = 'p95'" @focusin="activeHealthStat = 'p95'" @focusout="activeHealthStat = ''">
            <strong>{{ healthStats.p95 }}</strong><span>P95</span>
          </div>
          <div @mouseenter="activeHealthStat = 'max'" @focusin="activeHealthStat = 'max'" @focusout="activeHealthStat = ''">
            <strong style="color: #d97706">{{ healthStats.max }}</strong><span>Max</span>
          </div>
        </div>
      </div>

      <div class="glass-panel area-models model-card">
        <div class="panel-header">
          <div>
            <h2>Models</h2>
          </div>
          <button class="btn-sm-outline" type="button" :disabled="modelsLoading || !isRunning" @click="refreshModels">
            {{ modelsLoading ? '探测中...' : '探测模型' }}
          </button>
        </div>
        <div class="model-card-list hidden-scrollbar">
          <button v-for="model in displayModels" :key="model.id" class="model-row model-choice" type="button" :title="`复制模型 ID：${model.id}`" @click="copyModelName(model)">
            <span class="model-brand-icon" :style="{ '--model-icon': `url(${modelIcon(model).src})`, '--model-icon-color': modelIcon(model).color }" aria-hidden="true"></span>
            <div>
              <div class="model-name">{{ model.name || model.id }}</div>
            </div>
            <span class="status-chip" :class="model.online ? 'ok' : 'warn'">{{ model.online ? 'Online' : 'Offline' }}</span>
          </button>
        </div>
        <div v-if="displayModels.length === 0" class="empty-state compact">暂无模型，启动代理后点击探测模型。</div>
      </div>

      <div class="glass-panel area-config">
        <div class="panel-header compact-header">
          <div>
            <h2>Configuration</h2>
            <p>仅展示关键项，完整配置见设置页。</p>
          </div>
          <span class="status-chip ok">Valid</span>
        </div>
        <div class="config-summary">
          <div class="config-summary-item">
            <label>监听地址</label>
            <strong>{{ config.Host || '127.0.0.1' }}:{{ config.Port || 8095 }}</strong>
          </div>
          <div class="config-summary-item">
            <label>传输方式</label>
            <strong>{{ transportLabel }}</strong>
          </div>
          <div class="config-summary-item">
            <label>会话策略</label>
            <strong>{{ config.SessionMode || 'Reuse' }}</strong>
          </div>
          <div class="config-summary-item">
            <label>超时</label>
            <strong>{{ config.Timeout > 0 ? `${config.Timeout} 秒` : '不限制' }}</strong>
          </div>
          <div class="config-summary-item span-2">
            <label>工作目录</label>
            <strong :title="config.Cwd || '未配置'">{{ config.Cwd || '未配置' }}</strong>
          </div>
          <div v-if="config.CurrentFilePath" class="config-summary-item span-2">
            <label>当前文件</label>
            <strong :title="config.CurrentFilePath">{{ config.CurrentFilePath }}</strong>
          </div>
        </div>
      </div>

      <div class="glass-panel area-usage">
        <div class="panel-header">
          <div>
            <h2>Token 统计</h2>
            <p>按代理返回的 usage 累计，流式缺失字段时只统计可获得部分。</p>
          </div>
          <span class="status-chip ok">Persisted</span>
        </div>
        <div class="usage-grid">
          <div>
            <label>总 Token</label>
            <strong>{{ formatNumber(tokenStats.totalTokens) }}</strong>
          </div>
          <div>
            <label>输入</label>
            <strong>{{ formatNumber(tokenStats.inputTokens) }}</strong>
          </div>
          <div>
            <label>输出</label>
            <strong>{{ formatNumber(tokenStats.outputTokens) }}</strong>
          </div>
          <div>
            <label>成功率</label>
            <strong>{{ successRate }}</strong>
          </div>
        </div>
        <div class="usage-foot">
          <span>累计请求 {{ formatNumber(tokenStats.totalRequests) }} 次</span>
          <span v-if="tokenStats.lastModel">最近模型 {{ tokenStats.lastModel }}</span>
        </div>
      </div>

      <div class="glass-panel area-stats">
        <div class="panel-header">
          <div>
            <h2>运行统计</h2>
            <p>本次运行 {{ metricsUptime }} · 计数跨重启保留 · 不受日志 7 天淘汰影响</p>
          </div>
          <span class="status-chip" :class="metricsChip.tone">{{ metricsChip.label }}</span>
        </div>
        <div class="stats-kpis">
          <div>
            <label>今日请求</label>
            <strong>{{ formatNumber(metricsToday.requests || 0) }}</strong>
            <span>{{ metricsProtocolLine }}</span>
          </div>
          <div>
            <label>成功率</label>
            <strong>{{ metricsTodayRate }}</strong>
            <span>失败 {{ metricsToday.failed || 0 }} · 超时 {{ metricsToday.timeout || 0 }}</span>
          </div>
          <div>
            <label>首字延迟 P50 / P95</label>
            <strong>{{ formatSeconds(metricsLatency.ttftP50) }} / {{ formatSeconds(metricsLatency.ttftP95) }}</strong>
            <span>排队 P95 {{ formatSeconds(metricsLatency.queueP95) }} · 并发 {{ metricsInflightTotal }}/{{ metricsConcurrency.capacity || 0 }}</span>
          </div>
          <div>
            <label>Token 消耗</label>
            <strong>{{ formatNumber((metricsTotals.tokensIn || 0) + (metricsTotals.tokensOut || 0)) }}</strong>
            <span>输入 {{ formatNumber(metricsTotals.tokensIn || 0) }} · 输出 {{ formatNumber(metricsTotals.tokensOut || 0) }} · {{ metricsEstimatedLine }}</span>
          </div>
        </div>
        <div class="stats-body">
          <div class="stats-chart">
            <label>每小时 Token（K）</label>
            <div class="stats-bars" aria-label="每小时 Token 柱状图">
              <div v-for="(bucket, index) in metricsHourly" :key="index" class="stats-bar-slot" :title="bucket.title">
                <span class="stats-bar" :style="{ height: bucket.height + '%' }">
                  <span class="stats-bar-output" :style="{ height: bucket.outputShare + '%' }"></span>
                </span>
                <em>{{ bucket.label }}</em>
              </div>
              <span v-if="metricsHourly.length === 0" class="chart-empty">暂无数据</span>
            </div>
          </div>
          <div class="stats-side">
            <div class="stats-block">
              <label>模型分布（按请求数）</label>
              <div v-for="row in metricsModels" :key="row.model" class="stats-dist-row">
                <span class="stats-dist-name" :title="row.model">{{ row.model }}</span>
                <span class="stats-dist-track"><i :style="{ width: row.share + '%' }"></i></span>
                <strong>{{ row.share }}%</strong>
              </div>
              <p v-if="metricsModels.length === 0" class="stats-empty">暂无请求</p>
            </div>
            <div class="stats-block">
              <label>上游尝试结果（共 {{ metricsUpstream.total || 0 }} 次）</label>
              <div class="stats-upstream">
                <span>成功 <strong>{{ metricsUpstreamCounts.success || 0 }}</strong></span>
                <span>重试 <strong>{{ metricsUpstreamCounts.retry || 0 }}</strong></span>
                <span>降级 <strong>{{ metricsUpstreamCounts.fallback || 0 }}</strong></span>
                <span>限流 429 <strong>{{ metricsUpstreamCounts.rate_limited || 0 }}</strong></span>
                <span>失败 <strong>{{ metricsUpstreamCounts.failed || 0 }}</strong></span>
              <span>同模型重试 <strong>{{ metricsUpstream.retries || 0 }}</strong></span>
              </div>
            </div>
          </div>
        </div>
        <div class="usage-foot">
          <span>数据源：GET /metrics?format=json（与 Prometheus 文本同源，重启归零由 rate / increase 语义拼接）</span>
        </div>
      </div>

      <div class="table-panel area-requests">
        <div class="table-toolbar">
          <div class="panel-header toolbar-header">
            <h2>Recent Requests</h2>
          </div>
          <button type="button" class="btn-sm-outline" @click="emit('open-requests')">
            查看全部请求 <i class="bi bi-chevron-right"></i>
          </button>
        </div>
        <div v-if="displayRequests.length > 0" class="table-scroll hidden-scrollbar">
          <table class="data-table">
            <thead>
              <tr>
                <th class="col-time">Time</th>
                <th class="col-method">Method</th>
                <th>Path</th>
                <th>Model</th>
                <th>Status</th>
                <th>Duration</th>
                <th class="col-size">Size</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(request, index) in displayRequests" :key="index" class="clickable-row" @click="openRequestDetail(request)">
                <td class="col-time">{{ formatDateTime(request) }}</td>
                <td class="col-method">{{ request.method }}</td>
                <td>{{ request.path }}</td>
                <td>{{ request.model || '-' }}</td>
                <td><span class="status-chip" :class="statusClass(request.statusCode)">{{ request.statusCode }}</span></td>
                <td>{{ request.duration }}</td>
                <td class="col-size">{{ request.size || '-' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else class="empty-state compact">暂无请求记录。连接客户端后会显示真实调用。</div>
      </div>
    </section>
  </div>
</template>
