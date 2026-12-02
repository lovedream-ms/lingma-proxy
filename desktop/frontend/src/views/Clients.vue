<script setup>
import { computed, ref, watch } from 'vue'
import { PreviewClientConfig, ApplyClientConfig, RestoreClientConfig } from '../../wailsjs/go/main/App.js'
import { ClipboardSetText } from '../../wailsjs/runtime'

const tool = ref('claude')
const preview = ref(null)
const busy = ref(false)
const notice = ref('')
const backup = ref('')
const appliedBackup = ref('')
const backupKey = computed(() => `lingma-backup-${tool.value}`)

watch(tool, () => {
  preview.value = null
  notice.value = ''
  appliedBackup.value = ''
  backup.value = localStorage.getItem(backupKey.value) || ''
}, { immediate: true })

function maskLines(lines) {
  let blockIndent = null
  return lines.map((line) => {
    const indent = line.search(/\S/)
    if (blockIndent !== null && (indent < 0 || indent > blockIndent)) return '••••••••'
    blockIndent = null
    const sensitive = /(?:^|[\s{"',])[\w.-]*(?:api[_-]?key|key|token|authorization|password|secret)[\w.-]*["']?\s*[:=]\s*/i.exec(line)
    if (!sensitive) return line
    const value = line.slice(sensitive.index + sensitive[0].length)
    if (!value || /^[|>]/.test(value)) blockIndent = indent
    return line.slice(0, sensitive.index + sensitive[0].length) + '••••••••'
  })
}

const changes = computed(() => {
  if (!preview.value) return []
  const before = preview.value.before ? preview.value.before.split(/\r?\n/) : []
  const after = preview.value.after.split(/\r?\n/)
  let start = 0
  let end = 0
  while (start < Math.min(before.length, after.length) && before[start] === after[start]) start++
  while (end < Math.min(before.length, after.length) - start &&
    before[before.length - 1 - end] === after[after.length - 1 - end]) end++
  return [
    ...maskLines(before).slice(start, before.length - end).map((line) => ({ sign: '−', text: line })),
    ...maskLines(after).slice(start, after.length - end).map((line) => ({ sign: '+', text: line })),
  ]
})

async function load() {
  busy.value = true
  notice.value = ''
  try {
    preview.value = await PreviewClientConfig(tool.value)
  } catch (error) {
    preview.value = null
    notice.value = String(error)
  } finally {
    busy.value = false
  }
}

async function apply() {
  if (!preview.value) return
  busy.value = true
  try {
    backup.value = await ApplyClientConfig(tool.value, preview.value.fingerprint)
    localStorage.setItem(backupKey.value, backup.value)
    notice.value = '已应用配置。' + preview.value.instruction
    appliedBackup.value = backup.value
    preview.value = null
  } catch (error) {
    notice.value = String(error)
  } finally {
    busy.value = false
  }
}

async function restore(id) {
  busy.value = true
  try {
    await RestoreClientConfig(tool.value, id)
    if (id === localStorage.getItem(backupKey.value)) localStorage.removeItem(backupKey.value)
    notice.value = '已恢复原配置'
    preview.value = null
    backup.value = ''
    appliedBackup.value = ''
  } catch (error) {
    notice.value = String(error)
  } finally {
    busy.value = false
  }
}

async function copy() {
  try {
    if (!await ClipboardSetText(preview.value.after)) throw new Error('剪贴板不可用')
    notice.value = '已复制配置（包含代理访问密钥）'
  } catch (error) {
    notice.value = String(error)
  }
}
</script>

<template>
  <div class="page clients-page">
    <div class="page-title"><h1>客户端接入</h1></div>
    <section class="glass-panel client-step">
      <h2>选择客户端</h2>
      <div class="button-row wrap">
        <select v-model="tool" :disabled="busy" aria-label="客户端">
          <option value="claude">Claude Code</option>
          <option value="codex">Codex CLI</option>
          <option value="continue">Continue</option>
        </select>
        <button class="secondary-button" type="button" :disabled="busy" @click="load">查看配置差异</button>
      </div>
    </section>

    <section v-if="preview" class="glass-panel client-step">
      <h2>配置差异</h2>
      <code class="client-path">{{ preview.path }}</code>
      <p class="muted">{{ preview.exists ? '− 原内容 · + 应用后内容 · 密钥已遮罩' : '将新建配置文件 · 密钥已遮罩' }}</p>
      <pre v-if="changes.length" class="client-preview"><span v-for="(change, index) in changes" :key="index" :class="change.sign === '+' ? 'added' : 'removed'">{{ change.sign }} {{ change.text }}</span></pre>
      <p v-else class="muted">配置已一致。</p>
      <h2>备份并应用</h2>
      <p class="muted">{{ preview.instruction }}</p>
      <div class="button-row wrap">
        <button class="primary-button" type="button" :disabled="busy || !changes.length" @click="apply">备份并应用</button>
        <button class="secondary-button" type="button" :disabled="busy" @click="copy">复制完整配置（含密钥）</button>
      </div>
    </section>

    <section v-if="notice || appliedBackup" class="glass-panel client-step">
      <p v-if="notice" role="status">{{ notice }}</p>
      <button v-if="appliedBackup" class="secondary-button" type="button" :disabled="busy" @click="restore(appliedBackup)">恢复本次备份</button>
    </section>
    <details class="glass-panel client-step">
      <summary>从备份恢复</summary>
      <p class="muted">恢复前会检查配置是否存在后续修改。</p>
      <div class="field"><label for="client-backup">备份 ID</label><input id="client-backup" v-model.trim="backup" :disabled="busy" /></div>
      <button class="secondary-button" type="button" :disabled="busy || !backup" @click="restore(backup)">恢复此备份</button>
    </details>
  </div>
</template>

<style scoped>
.clients-page { display: grid; gap: 10px; }
.client-step h2 { margin: 0 0 10px; font-size: 16px; }
.client-step p { margin: 8px 0; overflow-wrap: anywhere; }
.client-step summary { cursor: pointer; }
.client-path { overflow-wrap: anywhere; }
.client-preview {
  max-height: 300px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: 12px;
  padding: 10px;
  border: 1px solid var(--line);
  border-radius: 8px;
}
.client-preview span { display: block; }
.added { background: rgba(41, 163, 99, .12); }
.removed { background: rgba(214, 65, 65, .12); }
</style>
