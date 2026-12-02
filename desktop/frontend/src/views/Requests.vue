<script setup>
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { ClearRequests, GetRequestDetail, GetRequestSummaries } from '../../wailsjs/go/main/App.js'
import { ClipboardSetText } from '../../wailsjs/runtime'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import JsonViewer from '../components/JsonViewer.vue'
import { safeEventsOff, safeEventsOn, safeInvoke } from '../utils/wailsSafe'

const props = defineProps({
  selectedRequestId: {
    type: String,
    default: null
  },
  failureFilterVersion: { type: Number, default: 0 },
  initialRequests: {
    type: Array,
    default: () => []
  }
})

const emit = defineEmits(['notice', 'request-selected'])

const requests = ref(Array.isArray(props.initialRequests) ? [...props.initialRequests] : [])
const selectedKey = ref(null)
const selectedDetail = ref(null)
const detailLoading = ref(false)
const query = ref('')
const activeStatus = ref('all')
const loading = ref(requests.value.length === 0)
const expanded = ref({})
const detailError = ref('')
const requestList = ref(null)
let detailVersion = 0
const activeDetailPane = ref('request')
const requestViewerRef = ref(null)
const responseViewerRef = ref(null)
const clearConfirmOpen = ref(false)
let refreshTimer = null

function stageLabel(value) { return ({received:'已接收',queued:'排队',upstream:'等待上游',generating:'收到上游内容',retry_wait:'等待重试',fallback:'切换模型',completed:'请求结束'})[value] || value }
function requestKey(request) {
  return request?.id || request?.createdAt || request?.time || ''
}

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return requests.value.filter((request) => {
    const matchesQuery = !q || `${request.method} ${request.path} ${request.statusCode} ${request.model || ''}`.toLowerCase().includes(q)
    const code = Number(request.statusCode)
    const matchesStatus =
      activeStatus.value === 'all' ||
      (activeStatus.value === 'ok' && code >= 200 && code < 300 && !isFailure(request)) ||
      (activeStatus.value === 'err' && isFailure(request)) ||
      (activeStatus.value === 'warn' && code >= 300 && code < 400 && !isFailure(request))
    return matchesQuery && matchesStatus
  })
})

async function refresh() {
  if (requests.value.length === 0) {
    loading.value = true
  }
  try {
    const items = await safeInvoke(() => GetRequestSummaries(), requests.value, 'GetRequestSummaries unavailable in browser preview')
    requests.value = Array.isArray(items) ? items : requests.value
  } finally {
    loading.value = false
  }
}

async function clear() {
  await safeInvoke(() => ClearRequests(), undefined, 'ClearRequests unavailable in browser preview')
  detailVersion++
  detailLoading.value = false
  requests.value = []
  selectedKey.value = null
  selectedDetail.value = null
}

async function confirmClear() {
  if (requests.value.length === 0) return
  clearConfirmOpen.value = true
}

function cancelClear() {
  clearConfirmOpen.value = false
}

async function proceedClear() {
  clearConfirmOpen.value = false
  await clear()
}

function isFailure(request) {
  return request.statusCode >= 400 || request.diagnosis?.status === 'error'
}

function statusClass(request) {
  if (isFailure(request)) return 'err'
  if (request.statusCode >= 200 && request.statusCode < 300) return 'ok'
  return 'warn'
}

function statusLabel(request) {
  if (isFailure(request)) return '失败'
  const code = request.statusCode
  if (code >= 300) return '跳转'
  if (code >= 200) return '成功'
  return '未知'
}

async function loadDetail(key) {
  if (!key) return
  const version = ++detailVersion
  selectedKey.value = key
  selectedDetail.value = null
  detailLoading.value = true
  detailError.value = ''
  expanded.value = {}
  activeDetailPane.value = 'request'
  try {
    const detail = await GetRequestDetail(key)
    if (version === detailVersion) selectedDetail.value = detail
  } catch (error) {
    if (version === detailVersion) detailError.value = String(error)
  } finally {
    if (version === detailVersion) detailLoading.value = false
  }
}

const errorSummary = computed(() => {
  const detail = selectedDetail.value
  if (!detail || !isFailure(detail)) return ''
  if (detail.diagnosis?.message) return detail.diagnosis.message
  try {
    const payload = JSON.parse(detail.respBody)
    const message = payload?.error?.message || payload?.message
    if (typeof message === 'string') return message.slice(0, 500)
  } catch {
    // A response body may be omitted or streamed.
  }
  return detail.trace?.errorMessage || `请求失败（HTTP ${detail.statusCode}），暂无错误摘要`
})

const keyEvents = computed(() => {
  const events = selectedDetail.value?.trace?.events || []
  const changes = events.filter((event) => ['retry_wait', 'fallback'].includes(event.stage))
  return [
    events.find((event) => event.stage === 'received'),
    events.find((event) => event.stage === 'upstream'),
    events.find((event) => event.stage === 'generating'),
    ...changes.slice(0, 2),
    events.find((event) => event.stage === 'completed'),
  ].filter(Boolean).sort((a, b) => a.elapsedMs - b.elapsedMs)
})

function readableDuration(value) {
  const text = String(value || '').replace(/(ms|h|m|s)/g, (unit) => ({
    ms: ' 毫秒 ', s: ' 秒 ', m: ' 分钟 ', h: ' 小时 ',
  })[unit]).trim()
  return text || '暂无记录'
}

const formatCount = (value) => Number(value || 0).toLocaleString('zh-CN')
async function selectRow(request) {
  const key = requestKey(request)
  if (!key || key === selectedKey.value) return
  await loadDetail(key)
}

watch(() => props.failureFilterVersion, (version) => {
  if (!version) return
  query.value = ''
  activeStatus.value = 'err'
}, { immediate: true })

watch(() => props.selectedRequestId, async (id) => {
  if (!id) return
  query.value = ''
  activeStatus.value = 'all'
  emit('request-selected', id)
  loadDetail(id)
  await nextTick()
  requestList.value?.querySelector('.request-entry[aria-current="true"]')?.scrollIntoView({ block: 'nearest' })
}, { immediate: true })

watch(() => props.initialRequests, (nextRequests) => {
  if (!Array.isArray(nextRequests) || nextRequests.length === 0) return
  requests.value = [...nextRequests]
  loading.value = false
}, { deep: true })

async function writeClipboard(text) {
  const value = text || ''
  try {
    if (!await ClipboardSetText(value)) throw new Error('Clipboard unavailable')
    return true
  } catch (e) {
    await navigator.clipboard.writeText(value)
    return true
  }
}

async function copyText(text, label) {
  try {
    await writeClipboard(text)
    emit('notice', `已复制${label}`)
  } catch (e) {
    console.debug('Copy failed:', e)
    emit('notice', `${label}复制失败`)
  }
}

function scheduleRefresh() {
  clearTimeout(refreshTimer)
  refreshTimer = setTimeout(() => {
    refresh()
  }, 180)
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

function setActiveDetailPane(pane) {
  activeDetailPane.value = pane
}

function activeViewer() {
  const viewer = activeDetailPane.value === 'response' ? responseViewerRef.value : requestViewerRef.value
  return viewer?.[0] || viewer
}

function onGlobalKeydown(event) {
  if (!selectedKey.value) return
  const shortcut = (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'f'
  const viewer = activeViewer()
  if (!shortcut || !viewer || !expanded.value[activeDetailPane.value]) return
  event.preventDefault()
  viewer.toggleFinder?.()
}

onMounted(() => {
  refresh()
  safeEventsOn('requests:updated', () => {
    scheduleRefresh()
  })
  window.addEventListener('keydown', onGlobalKeydown)
})

onUnmounted(() => {
  clearTimeout(refreshTimer)
  safeEventsOff('requests:updated')
  window.removeEventListener('keydown', onGlobalKeydown)
})
</script>

<template>
  <div class="page requests-page">
    <div class="page-title">
      <div>
        <h1>请求流</h1>
        <p>查看客户端调用 OpenAI / Anthropic 兼容接口的请求与响应。</p>
      </div>
      <div class="toolbar">
        <button class="secondary-button" type="button" @click="refresh">刷新</button>
        <button class="danger-button" type="button" :disabled="requests.length === 0" @click="confirmClear">清空</button>
      </div>
    </div>

    <section class="table-panel requests-panel">
      <div class="table-toolbar">
        <div class="toolbar-search-wrap">
          <input v-model="query" class="search-input toolbar-search-input" type="search" placeholder="搜索路径、方法、模型或状态码" aria-label="搜索请求" />
          <span class="muted toolbar-count">{{ filtered.length }} / {{ requests.length }} 条</span>
        </div>
        <div class="segmented">
          <button :class="{ active: activeStatus === 'all' }" type="button" @click="activeStatus = 'all'">全部</button>
          <button :class="{ active: activeStatus === 'ok' }" type="button" @click="activeStatus = 'ok'">成功</button>
          <button :class="{ active: activeStatus === 'warn' }" type="button" @click="activeStatus = 'warn'">跳转</button>
          <button :class="{ active: activeStatus === 'err' }" type="button" @click="activeStatus = 'err'">错误</button>
        </div>
      </div>

      <div class="request-split">
        <div ref="requestList" class="request-list" role="region" aria-label="请求记录" tabindex="0">
          <button v-for="request in filtered" :key="requestKey(request)" type="button"
            class="request-entry" :aria-current="selectedKey === requestKey(request) ? 'true' : undefined"
            @click="selectRow(request)">
            <span class="request-row-meta">
              <span class="status-chip" :class="statusClass(request)">{{ statusLabel(request) }} {{ request.statusCode }}</span>
              <span>{{ request.duration || '—' }}</span>
            </span>
            <strong>{{ request.method }} {{ request.path }}</strong>
            <small class="muted">{{ formatDateTime(request) }}<template v-if="request.model"> · {{ request.model }}</template></small>
          </button>
          <div v-if="!filtered.length" class="empty-state">{{ loading ? '正在加载请求…' : '暂无匹配请求' }}</div>
        </div>

        <div class="detail-panel" role="region" aria-label="请求详情" tabindex="0">
          <div v-if="!selectedKey" class="empty-state">选择请求查看详情</div>
          <div v-else-if="detailLoading" class="empty-state" role="status">正在加载请求详情…</div>
          <div v-else-if="detailError" class="empty-state" role="alert">{{ detailError }}</div>
          <template v-else-if="selectedDetail">
          <div class="detail-section">
            <h2 :class="{ 'request-error': errorSummary }">{{ errorSummary || statusLabel(selectedDetail) }} · 总耗时 {{ readableDuration(selectedDetail.duration) }}</h2>
            <p class="muted">{{ selectedDetail.method }} {{ selectedDetail.path }}<template v-if="selectedDetail.model"> · {{ selectedDetail.model }}</template></p>
            <p v-if="selectedDetail.trace?.usageKnown || selectedDetail.inputTokens || selectedDetail.outputTokens">
              输入 {{ formatCount(selectedDetail.inputTokens) }} / 输出 {{ formatCount(selectedDetail.outputTokens) }} Token
            </p>
            <p v-if="errorSummary && selectedDetail.diagnosis?.action">{{ selectedDetail.diagnosis.action }}</p>
          </div>
          <div class="detail-section" v-if="selectedDetail.trace?.id">
            <h3>请求过程</h3>
            <p>排队 {{ readableDuration(selectedDetail.trace.queueMs + 'ms') }} ·
              {{ selectedDetail.trace.firstActivityMs == null ? '未收到上游内容' : '从接收到上游首次返回 ' + readableDuration(selectedDetail.trace.firstActivityMs + 'ms') }}</p>
            <ol v-if="keyEvents.length" class="request-events">
              <li v-for="(event, i) in keyEvents" :key="i">
                {{ stageLabel(event.stage) }} · {{ readableDuration(event.elapsedMs + 'ms') }}
                <span v-if="event.waitMs">（等待 {{ readableDuration(event.waitMs + 'ms') }}）</span>
              </li>
            </ol>
          </div>
          <details :key="selectedKey + '-metadata'">
            <summary>技术详情和完整时间线</summary>
            <p>HTTP {{ selectedDetail.statusCode }}<template v-if="selectedDetail.size"> · 报文大小 {{ selectedDetail.size }}</template></p>
            <template v-if="selectedDetail.trace?.id">
              <p>请求 ID {{ selectedDetail.trace.id }}</p>
              <p>请求模型 {{ selectedDetail.trace.requestedModel || '默认' }} · 实际模型 {{ selectedDetail.trace.actualModel || '未返回' }}</p>
              <div v-for="(event, i) in selectedDetail.trace.events" :key="i">{{ readableDuration(event.elapsedMs + 'ms') }} · {{ stageLabel(event.stage) }} {{ event.model }} <span v-if="event.waitMs">（等待 {{ readableDuration(event.waitMs + 'ms') }}）</span></div>
            </template>
          </details>
          <details :key="selectedKey + '-upstream'" v-if="selectedDetail.trace?.upstreamAttempts?.length" @toggle="expanded.upstream = $event.target.open">
            <summary>上游工具诊断与原始报文</summary>
            <div v-if="expanded.upstream">
            <div v-for="(attempt, i) in selectedDetail.trace.upstreamAttempts" :key="i">
              <p>{{ i + 1 }} · {{ attempt.phase }} · {{ attempt.model }} · {{ attempt.outcome }} · {{ attempt.repair }}</p>
              <p>{{ attempt.error }} · 输入 {{ attempt.inputTokens }} / 输出 {{ attempt.outputTokens }} token<span v-if="attempt.usageEstimated">（估算）</span> · 原始输出 {{ attempt.outputBytes }} bytes</p>
              <h4>上游请求／纠偏输入</h4>
              <JsonViewer :body="attempt.request" empty-text="输入未保留" />
              <h4>上游输出</h4>
              <JsonViewer :body="attempt.output" empty-text="正文未保留（日志策略）" />
            </div>
            </div>
          </details>
          <details v-for="pane in ['request', 'response']" :key="selectedKey + pane"
            @toggle="expanded[pane] = $event.target.open; setActiveDetailPane(pane)">
            <summary>{{ pane === 'request' ? '原始请求' : '原始响应' }}</summary>
            <div v-if="expanded[pane]" class="detail-section">
              <div class="detail-toolbar">
                <button type="button" class="ghost-button"
                  @click="copyText(pane === 'request' ? selectedDetail.reqBody : selectedDetail.respBody, pane === 'request' ? '请求内容' : '响应内容')">复制</button>
              </div>
              <JsonViewer v-if="pane === 'request'" ref="requestViewerRef" :body="selectedDetail.reqBody"
                empty-text="无请求正文" @activated="setActiveDetailPane('request')" />
              <JsonViewer v-else ref="responseViewerRef" :body="selectedDetail.respBody"
                empty-text="无响应正文" @activated="setActiveDetailPane('response')" />
            </div>
          </details>
        </template>
        </div>
      </div>
    </section>

    <ConfirmDialog
      :open="clearConfirmOpen"
      title="确认清空请求记录"
      message="当前请求流列表会被立即清空，且无法恢复。"
      confirm-label="确认清空"
      @cancel="cancelClear"
      @confirm="proceedClear"
    />
  </div>
</template>

<style scoped>
.requests-page {
  height: 100%;
  min-height: 0;
  grid-template-rows: auto minmax(0, 1fr);
}
.requests-panel {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr);
}
.request-split {
  display: grid;
  grid-template-columns: minmax(210px, 1fr) minmax(0, 2fr);
  grid-template-rows: minmax(0, 1fr);
  min-height: 0;
}
.request-list, .requests-panel .detail-panel {
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
}
.request-list { border-inline-end: 1px solid var(--line); }
.request-list:focus-visible, .detail-panel:focus-visible { outline-offset: -2px; }
.request-entry {
  display: grid;
  gap: 5px;
  width: 100%;
  padding: 10px 12px;
  border: 0;
  border-bottom: 1px solid var(--line);
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.request-entry:hover, .request-entry[aria-current] { background: rgba(92, 128, 188, .16); }
.request-entry[aria-current] { box-shadow: inset 3px 0 #6387ca; }
.request-entry:focus-visible { outline-offset: -3px; }
.request-row-meta { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
.requests-panel .detail-panel { min-width: 0; overflow-wrap: anywhere; }
.detail-panel h2 { margin: 0 0 8px; font-size: 16px; }
.detail-panel p { margin: 6px 0; }
.detail-panel details { border: 1px solid var(--line); border-radius: 8px; padding: 8px 10px; }
.detail-panel summary { cursor: pointer; font-weight: 600; }
.request-events { margin: 4px 0; padding-inline-start: 22px; }
.request-events li + li { margin-top: 4px; }
.request-error { background: rgba(214, 65, 65, .12); padding: 8px; border-radius: 6px; }
@media (max-width: 880px) {
  .request-split {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, min(30%, 180px)) minmax(0, 1fr);
  }
  .request-list { border-inline-end: 0; }
}
</style>
