<script setup>
import { onMounted, ref } from 'vue'
import { api, formatMs, msToLocalInput } from '../api.js'

const emit = defineEmits(['close', 'done'])

const dbs = ref([])
const src = ref('')
const splitAt = ref('')
const beforeName = ref('')
const afterName = ref('')
const busy = ref(false)
const err = ref('')
const result = ref(null)

onMounted(async () => {
  try {
    const r = await api.dbList()
    dbs.value = r.files || []
    const cur = dbs.value.find((f) => f.current)
    src.value = cur?.path || dbs.value[0]?.path || ''
    // 默认切分时间 = 当前库时间范围中点
    if (cur) {
      const m = await api.meta()
      const lo = m.timeRange?.minMs
      const hi = m.timeRange?.maxMs
      if (lo && hi) splitAt.value = msToLocalInput((lo + hi) / 2)
    }
  } catch (e) {
    err.value = e.message
  }
})

async function run() {
  if (!src.value || !splitAt.value || busy.value) return
  busy.value = true
  err.value = ''
  try {
    const r = await api.dbSplit({
      src: src.value,
      splitAt: splitAt.value.replace('T', ' '),
      before: beforeName.value || undefined,
      after: afterName.value || undefined,
    })
    result.value = r.result || r
    emit('done')
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="overlay" @click.self="!busy && emit('close')">
    <div class="modal">
      <header>
        <strong>数据库切片 · 按时间一分为二</strong>
        <button class="x" :disabled="busy" @click="emit('close')">×</button>
      </header>
      <div class="body">
        <label class="fld">
          <span>源数据库</span>
          <select v-model="src" :disabled="busy">
            <option v-for="f in dbs" :key="f.path" :value="f.path">{{ f.name }}</option>
          </select>
        </label>
        <label class="fld">
          <span>切分时间（早于此 → 库A，晚于此 → 库B）</span>
          <input v-model="splitAt" type="datetime-local" step="1" :disabled="busy" />
        </label>
        <div class="hint-row">留空则自动生成文件名：&lt;原名&gt;_before_时间戳.db / &lt;原名&gt;_after_时间戳.db</div>
        <div v-if="err" class="err">{{ err }}</div>
        <div v-if="result" class="result">
          <div><i>库A帧数</i><b>{{ result.beforeRows }}</b></div>
          <div><i>库B帧数</i><b>{{ result.afterRows }}</b></div>
          <div><i>时间异常</i><b>{{ result.invalidTimeRows }}</b></div>
          <div class="full"><i>库A</i><b>{{ result.before }}</b></div>
          <div class="full"><i>库B</i><b>{{ result.after }}</b></div>
          <div class="full"><i>用时</i><b>{{ result.elapsed }}</b></div>
        </div>
      </div>
      <footer>
        <span class="hint">源库只读，结果写入全新文件</span>
        <div class="spacer"></div>
        <button class="btn ghost" :disabled="busy" @click="emit('close')">关闭</button>
        <button class="btn primary" :disabled="!src || !splitAt || busy" @click="run">
          {{ busy ? '切片中…' : '开始切片' }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.overlay { position: fixed; inset: 0; background: rgba(15,23,42,.28); backdrop-filter: blur(1.5px); display: grid; place-items: center; z-index: 60; }
.modal { width: min(540px,94vw); background: var(--bg-soft); border: 1px solid var(--line); border-radius: 10px; display: flex; flex-direction: column; box-shadow: var(--shadow); }
header { display: flex; align-items: center; padding: 12px 16px; border-bottom: 1px solid var(--line-soft); }
header strong { font-size: 14px; }
.x { margin-left: auto; background: none; border: none; font-size: 20px; line-height: 1; cursor: pointer; color: var(--text-mute); }
.body { padding: 16px; display: flex; flex-direction: column; gap: 12px; }
.fld { display: flex; flex-direction: column; gap: 5px; font-size: 12px; }
.fld span { color: var(--text-dim); }
.hint-row { font-size: 11px; color: var(--text-mute); }
.err { color: #b91c1c; background: var(--danger-soft); padding: 8px 10px; border-radius: 6px; font-size: 12px; }
.result { border: 1px solid var(--line-soft); border-radius: 8px; padding: 10px 12px; display: grid; grid-template-columns: repeat(3,1fr); gap: 8px; font-size: 12px; }
.result > div { display: flex; flex-direction: column; gap: 2px; }
.result i { font-style: normal; color: var(--text-mute); font-size: 11px; }
.result b { font-variant-numeric: tabular-nums; word-break: break-all; }
.result .full { grid-column: 1 / -1; }
footer { display: flex; align-items: center; gap: 8px; padding: 10px 16px; border-top: 1px solid var(--line-soft); }
.hint { color: var(--text-mute); font-size: 11px; }
.spacer { flex: 1; }
</style>
