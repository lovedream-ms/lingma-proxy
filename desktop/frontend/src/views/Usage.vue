<script setup>
import { computed, onActivated, onDeactivated, ref } from 'vue'
import { GetRequestSummaries } from '../../wailsjs/go/main/App.js'

const ranges = [{ label: '近 7 天', days: 7 }, { label: '近 30 天', days: 30 }, { label: '全部记录', days: 0 }]
const range = ref(30)
const selectedDay = ref('')
const records = ref([])
const today = ref(new Date())
const loading = ref(true)
const error = ref(false)
const generationPaths = new Set(['/v1/messages', '/v1/chat/completions', '/v1/completions', '/v1/responses'])
const booksUnit = 100000
const number = (value) => value.toLocaleString('zh-CN')
const dateLabel = (date) => date.toLocaleDateString('zh-CN', { month: 'long', day: 'numeric' })
const weekday = ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
let timer

function dayKey(date) {
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${date.getFullYear()}-${month}-${day}`
}

const requests = computed(() => records.value.flatMap((request) => {
  if (request.method !== 'POST' || !generationPaths.has(request.path)) return []
  const at = new Date(request.createdAt)
  if (!Number.isFinite(at.getTime()) || at > today.value) return []
  return [{ ...request, at, day: dayKey(at) }]
}))

const firstDay = computed(() => {
  const first = new Date(today.value)
  if (range.value) first.setDate(first.getDate() - range.value + 1)
  else if (requests.value.length) first.setTime(Math.min(...requests.value.map(({ at }) => at.getTime())))
  first.setHours(0, 0, 0, 0)
  return first
})

const periodRequests = computed(() => requests.value.filter(({ at }) => at >= firstDay.value))
const dayStats = computed(() => {
  const days = new Map()
  for (const request of periodRequests.value) {
    if (!days.has(request.day)) days.set(request.day, newUsage())
    accumulate(days.get(request.day), request)
  }
  return days
})

const days = computed(() => {
  const date = new Date(firstDay.value)
  const result = Array.from({ length: (date.getDay() + 6) % 7 }, () => null)
  const max = Math.max(1, ...[...dayStats.value.values()].map(totalTokens))
  while (date <= today.value) {
    const key = dayKey(date)
    const usage = dayStats.value.get(key)
    const amount = usage ? totalTokens(usage) : 0
    const level = !usage ? 'empty' : !usage.recorded ? 'unknown' : !amount ? 'zero' : Math.ceil(Math.sqrt(amount / max) * 4)
    const label = usage
      ? `${dateLabel(date)} · ${number(usage.count)} 次请求 · ${usage.recorded ? `输入 ${number(usage.input)} / 输出 ${number(usage.output)} Token` : '暂无 Token 用量记录'}`
      : `${dateLabel(date)} · 无请求记录`
    result.push({ key, level, label })
    date.setDate(date.getDate() + 1)
  }
  return result
})

const viewKey = computed(() => `${range.value}:${selectedDay.value}`)

const currentRequests = computed(() => selectedDay.value
  ? periodRequests.value.filter(({ day }) => day === selectedDay.value)
  : periodRequests.value)

function newUsage() {
  return { count: 0, input: 0, output: 0, recorded: 0, cacheInput: 0, cached: 0, cacheReported: 0, failures: 0, firstResponses: [] }
}

function accumulate(usage, request) {
  usage.count++
  usage.input += request.inputTokens || 0
  usage.output += request.outputTokens || 0
  if (request.trace?.usageKnown || request.inputTokens || request.outputTokens) usage.recorded++
  if (request.trace?.cacheUsageKnown) {
    usage.cacheReported++
    usage.cacheInput += request.inputTokens || 0
    usage.cached += request.trace.cachedTokens || 0
  }
  if (request.statusCode >= 400 || request.diagnosis?.status === 'error') {
    usage.failures++
  } else if (request.statusCode >= 200 && request.statusCode < 300 && Number.isFinite(request.trace?.firstActivityMs)) {
    usage.firstResponses.push(request.trace.firstActivityMs)
  }
}

const totalTokens = (usage) => usage.input + usage.output
const modelStats = computed(() => {
  const models = new Map()
  for (const request of currentRequests.value) {
    const model = request.model || '模型未记录'
    if (!models.has(model)) models.set(model, { model, ...newUsage() })
    accumulate(models.get(model), request)
  }
  return [...models.values()].sort((a, b) => totalTokens(b) - totalTokens(a) || b.count - a.count || a.model.localeCompare(b.model))
})

const summary = computed(() => {
  const result = newUsage()
  for (const request of currentRequests.value) accumulate(result, request)
  return result
})
const activeDays = computed(() => new Set(currentRequests.value.map(({ day }) => day)).size)
const topModel = computed(() => modelStats.value.reduce((top, model) => !top || model.count > top.count ? model : top, null))
const bookLabel = computed(() => {
  const books = totalTokens(summary.value) / booksUnit
  return books > 0 && books < 0.1 ? '不到 0.1' : number(Number(books.toFixed(1)))
})

function cacheLabel(usage) {
  return usage.cacheInput > 0
    ? (usage.cached / usage.cacheInput * 100).toLocaleString('zh-CN', { maximumFractionDigits: 1 }) + '%'
    : '暂无数据'
}

function firstResponse(samples) {
  if (!samples.length) return '暂无数据'
  const sorted = [...samples].sort((a, b) => a - b)
  const middle = Math.floor(sorted.length / 2)
  const ms = sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2
  return ms < 1000 ? `${Math.round(ms)} 毫秒` : `${Number((ms / 1000).toFixed(2))} 秒`
}

function selectRange(days) {
  range.value = days
  selectedDay.value = ''
}

async function refresh() {
  try {
    const next = await GetRequestSummaries()
    records.value = Array.isArray(next) ? next : []
    today.value = new Date()
    if (selectedDay.value && !days.value.some((day) => day?.key === selectedDay.value)) selectedDay.value = ''
    error.value = false
  } catch {
    error.value = true
  } finally {
    loading.value = false
  }
}

onActivated(() => {
  refresh()
  timer = setInterval(() => { if (!document.hidden) refresh() }, 10000)
})
onDeactivated(() => clearInterval(timer))
</script>

<template>
  <div class="page usage-page">
    <div class="page-title">
      <h1>用量分析</h1>
      <div class="segmented" role="group" aria-label="统计范围">
        <button v-for="option in ranges" :key="option.days" type="button"
          :class="{ active: range === option.days }" :aria-pressed="range === option.days"
          @click="selectRange(option.days)">{{ option.label }}</button>
      </div>
    </div>

    <p v-if="error" class="muted" role="status">读取请求记录失败，稍后将自动重试。</p>
    <section class="glass-panel usage-activity" aria-label="用量摘要和日历">
      <div :key="viewKey" class="usage-kpis usage-update">
        <div><span class="muted">Token 总量</span><strong>{{ summary.recorded ? number(totalTokens(summary)) : '暂无数据' }}</strong></div>
        <div><span class="muted">请求数</span><strong>{{ number(summary.count) }}</strong></div>
        <div><span class="muted">活跃天数</span><strong>{{ activeDays }} 天</strong></div>
        <div><span class="muted">常用模型</span><strong>{{ topModel?.model || '—' }}</strong></div>
      </div>
      <div class="activity-header">
        <h2>每日 Token 用量</h2>
        <button v-if="selectedDay" class="btn-sm-outline" type="button" @click="selectedDay = ''">清除日期筛选</button>
      </div>
      <div class="calendar-scroll">
        <div class="heatmap-week" aria-hidden="true"><span v-for="day in weekday" :key="day">{{ day }}</span></div>
        <div class="heatmap" aria-label="每日 Token 用量日历">
          <template v-for="(day, index) in days" :key="day?.key || index">
            <button v-if="day" type="button" class="heatmap-day" :data-level="day.level"
              :title="day.label" :aria-label="day.label" :aria-pressed="selectedDay === day.key"
              @click="selectedDay = selectedDay === day.key ? '' : day.key"></button>
            <span v-else aria-hidden="true"></span>
          </template>
        </div>
      </div>
      <div class="heatmap-footer muted">
        <span>{{ loading ? '正在读取记录…' : (selectedDay ? `所选日期 ${selectedDay}` : '基于当前保留的请求记录') }}</span>
        <span class="heatmap-key"><i data-level="empty"></i> 无记录 <i data-level="zero"></i> 零用量 <i data-level="unknown"></i> 用量未知 <i data-level="1"></i> 低 <i data-level="4"></i> 高</span>
      </div>
      <p v-if="summary.recorded" class="book-note muted" title="按每本书 100,000 Token 粗略换算。">这些 Token 约相当于 {{ bookLabel }} 本书的文本量。</p>
    </section>

    <section class="glass-panel usage-models" aria-label="按模型统计">
      <h2>按模型统计</h2>
      <div v-if="modelStats.length" :key="viewKey" class="model-table-wrap usage-update">
        <table>
          <thead><tr><th scope="col">模型</th><th scope="col">请求数</th><th scope="col">输入 Token</th><th scope="col">输出 Token</th><th scope="col">缓存命中率</th></tr></thead>
          <tbody>
            <tr v-for="model in modelStats" :key="model.model">
              <th scope="row">
                <details>
                  <summary>{{ model.model }}</summary>
                  <div class="muted model-details">典型首次响应 {{ firstResponse(model.firstResponses) }} · 失败 {{ number(model.failures) }} 次</div>
                </details>
              </th>
              <td>{{ number(model.count) }}</td>
              <td>{{ model.recorded ? number(model.input) : '—' }}</td>
              <td>{{ model.recorded ? number(model.output) : '—' }}</td>
              <td :title="`${model.cacheReported}/${model.count} 次请求上报缓存数据`">{{ cacheLabel(model) }} <small v-if="model.cacheReported" class="muted">{{ model.cacheReported }}/{{ model.count }}</small></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="muted">{{ loading ? '正在读取记录…' : '当前范围暂无请求记录' }}</p>
    </section>
  </div>
</template>

<style scoped>
.usage-page { gap: 12px; }
.usage-page h1 { margin: 0; }
.usage-page h2 { margin: 0; font-size: 16px; }
.usage-kpis { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 6px; }
.usage-kpis > div { display: grid; gap: 4px; padding: 8px 10px; border-radius: 7px; background: rgba(105, 125, 158, .12); overflow-wrap: anywhere; }
.activity-header, .heatmap-footer { display: flex; gap: 6px 12px; justify-content: space-between; align-items: center; flex-wrap: wrap; }
.activity-header { margin: 14px 0 8px; }
.calendar-scroll { display: flex; gap: 5px; overflow-x: auto; padding: 3px; --cell: 16px; --cell-gap: 3px; }
.heatmap-week { display: grid; grid-template-rows: repeat(7, var(--cell)); gap: var(--cell-gap); font-size: 10px; color: var(--muted); align-items: center; white-space: nowrap; }
.heatmap { display: grid; grid-template-rows: repeat(7, var(--cell)); grid-auto-columns: var(--cell); grid-auto-flow: column; gap: var(--cell-gap); }
.heatmap-day, .heatmap-key i { border: 0; padding: 0; border-radius: 3px; background: rgba(105, 125, 158, .16); }
.heatmap-day {
  cursor: pointer;
  transition: transform 140ms ease-out, background-color 160ms ease-out, outline-color 140ms ease-out;
}
.heatmap-day:hover { transform: translateY(-1px) scale(1.13); z-index: 1; }
.heatmap-day:active { transform: scale(.9); }
.heatmap-day[aria-pressed="true"] { transform: scale(1.08); z-index: 1; }
.usage-page .segmented button { transition: color 160ms ease-out, background-color 160ms ease-out, transform 120ms ease-out; }
.usage-page .segmented button:active { transform: scale(.96); }
.usage-update { animation: usage-update 180ms ease-out both; }
@keyframes usage-update {
  from { opacity: .55; transform: translateY(3px); }
  to { opacity: 1; transform: translateY(0); }
}
@media (prefers-reduced-motion: reduce) {
  .usage-update { animation: none; }
  .heatmap-day, .usage-page .segmented button { transition: none; transform: none !important; }
}
.heatmap-day[aria-pressed="true"], .heatmap-day:focus-visible { outline: 2px solid var(--text); outline-offset: 1px; }
[data-level="zero"] { box-shadow: inset 0 0 0 1px #5482cc; }
[data-level="unknown"] { background: repeating-linear-gradient(135deg, transparent 0 3px, #7e899957 3px 5px); }
[data-level="1"] { background: #a9bfeb; }
[data-level="2"] { background: #7699e2; }
[data-level="3"] { background: #4d79d0; }
[data-level="4"] { background: #2457ba; }
.heatmap-footer, .book-note { margin: 7px 0 0; font-size: 12px; }
.heatmap-key { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 4px; }
.heatmap-key i { width: 11px; height: 11px; margin-inline-start: 3px; }
.book-note { padding-top: 7px; border-top: 1px solid var(--line); }
.model-table-wrap { overflow-x: auto; margin-top: 8px; }
table { width: 100%; border-collapse: collapse; }
th, td { padding: 8px; border-bottom: 1px solid var(--line); text-align: right; white-space: nowrap; }
th:first-child { text-align: left; }
tbody th { font-weight: 600; }
tbody summary { cursor: pointer; }
.model-details { margin-top: 5px; font-size: 12px; white-space: normal; font-weight: 400; }
@media (max-width: 640px) { .usage-kpis { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
</style>
