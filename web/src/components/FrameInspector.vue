<script setup>
import { computed, onMounted, ref } from 'vue'
import { api, formatMs, msToLocalInput } from '../api.js'

const props = defineProps({
  bounds: { type: Object, default: null },
  // 参数表元信息：用来把代号补成中文名/单位/类型
  params: { type: Array, default: () => [] },
  // 总帧数：用于判断"下一帧"是否已到末尾
  totalFrames: { type: Number, default: 0 },
})
const emit = defineEmits(['close', 'deleted'])

const mode = ref('index')
const indexInput = ref('0')
const timeInput = ref('')
const loading = ref(false)
const err = ref('')
const detail = ref(null)
const query = ref('')
// 只看有值的参数（填充段常常是几百个 0xA5 或预留）
const onlyMeaningful = ref(false)

const metaByCode = computed(() => {
  const m = new Map()
  for (const p of props.params) m.set(p.code, p)
  return m
})

// 首帧/末帧时禁用对应的翻页按钮，避免点了没反应
const canPrev = computed(() => !!detail.value && detail.value.index > 0)
const canNext = computed(() => {
  if (!detail.value) return false
  if (!props.totalFrames) return true // 不知道总数时不拦
  return detail.value.index < props.totalFrames - 1
})

onMounted(() => {
  if (props.bounds) timeInput.value = msToLocalInput(props.bounds.minMs)
  load()
})

async function load() {
  loading.value = true
  err.value = ''
  try {
    if (mode.value === 'index') {
      const i = Number(indexInput.value)
      if (!Number.isInteger(i) || i < 0) throw new Error('帧序号必须是非负整数')
      detail.value = await api.frame({ index: i })
    } else {
      const t = timeInput.value ? timeInput.value.replace('T', ' ') : ''
      if (!t) throw new Error('请填写时间')
      detail.value = await api.frame({ time: t })
    }
  } catch (e) {
    err.value = e.message
    detail.value = null
  } finally {
    loading.value = false
  }
}

function step(delta) {
  if (!detail.value) return
  if (delta < 0 && !canPrev.value) return
  if (delta > 0 && !canNext.value) return
  indexInput.value = String(detail.value.index + delta)
  mode.value = 'index'
  load()
}

// 删除当前帧：先确认（不可撤销），成功后自动切到下一帧。
// 删除后原"下一帧"会前移到当前序号，所以 index 保持不变；
// 若删的是最后一帧，则回退到前一帧。
const deleting = ref(false)
async function deleteCurrent() {
  if (!detail.value || deleting.value) return
  const i = detail.value.index
  if (!window.confirm(`确定删除第 ${i} 帧？此操作会直接删除数据库中的原始数据，不可撤销。`)) {
    return
  }
  deleting.value = true
  err.value = ''
  try {
    const r = await api.deleteFrame(i)
    // 通知父组件刷新帧数（质量面板/时间范围）
    emit('deleted', { index: i, frames: r.frames })
    // 删完后原下一帧前移到位置 i；若 i 已是最后一帧则回退
    const target = i < r.frames ? i : Math.max(0, i - 1)
    indexInput.value = String(target)
    mode.value = 'index'
    if (r.frames <= 0) {
      detail.value = null
    } else {
      await load()
    }
  } catch (e) {
    err.value = e.message
  } finally {
    deleting.value = false
  }
}

// 「预留」类参数默认折叠掉，否则 284 行里近一半是占位
function isReserved(meta) {
  return !meta || /^预留/.test(meta.name || '')
}

// 越限判定：数值列且表里有正常值范围时，超出即越限。
function isOutOfRange(meta, value) {
  if (!meta || !meta.rangeValid) return false
  if (typeof value !== 'number' || !Number.isFinite(value)) return false
  return value < meta.rangeLo || value > meta.rangeHi
}

const rows = computed(() => {
  if (!detail.value) return []
  const vals = detail.value.values || {}
  const q = query.value.trim()
  const qUpper = q.toUpperCase()
  const out = []
  for (const [code, value] of Object.entries(vals)) {
    const meta = metaByCode.value.get(code)
    const name = meta?.name || ''
    if (q && !code.includes(qUpper) && !name.includes(q)) continue
    if (onlyMeaningful.value && isReserved(meta)) continue
    out.push({
      code,
      value,
      name,
      unit: meta?.unit && meta.unit !== '/' ? meta.unit : '',
      func: meta?.func || '',
      display: meta?.display || '',
      isReserved: isReserved(meta),
      outOfRange: isOutOfRange(meta, value),
      range: meta?.rangeValid ? `[${meta.rangeLo}, ${meta.rangeHi}]` : '',
    })
  }
  return out
})

const alertCount = computed(() => rows.value.filter((r) => r.outOfRange).length)

const totalCount = computed(() => Object.keys(detail.value?.values || {}).length)
const shownCount = computed(() => rows.value.length)

function fmtVal(v) {
  if (v === null || v === undefined) return '—'
  if (typeof v === 'string') return v
  return Number(v).toFixed(3)
}

// 取值是不是"填充/无效"：十六进制列的 0xa5a5 之类
function isPlaceholder(v) {
  if (typeof v !== 'string') return false
  return /^0x(a5)+$/i.test(v)
}

const funcLabel = {
  Func0001: '直读',
  Func0010: '线性',
  Func0015: '温度',
}

function copyRaw() {
  navigator.clipboard?.writeText(detail.value?.rawFrame || '')
}

// 导出当前帧为 CSV（后端生成，带 BOM，Excel 直接可读）
function exportCSV() {
  if (!detail.value) return
  api.exportFrameCSV({ index: detail.value.index })
}

// 复制当前可见行（代号 / 名称 / 取值），便于贴到报告里
async function copyTable() {
  const lines = rows.value.map(
    (r) => `${r.code}\t${r.name}\t${fmtVal(r.value)}${r.unit ? ' ' + r.unit : ''}`,
  )
  const header = '参数代号\t参数名称\t取值'
  try {
    await navigator.clipboard.writeText([header, ...lines].join('\n'))
    err.value = ''
  } catch {
    err.value = '复制失败：浏览器拒绝访问剪贴板'
  }
}
</script>

<template>
  <div class="overlay" @click.self="emit('close')">
    <div class="modal">
      <header>
        <strong>单帧查看</strong>
        <span class="hint" v-if="bounds">
          {{ formatMs(bounds.minMs) }} → {{ formatMs(bounds.maxMs) }}
        </span>
        <div class="spacer" />
        <button class="btn ghost" @click="emit('close')">关闭</button>
      </header>

      <div class="controls">
        <select v-model="mode">
          <option value="index">按帧序号</option>
          <option value="time">按时间</option>
        </select>
        <input
          v-if="mode === 'index'"
          v-model="indexInput"
          type="text"
          style="width: 100px"
          @keyup.enter="load"
        />
        <input v-else v-model="timeInput" type="datetime-local" step="1" />
        <button class="btn primary" :disabled="loading" @click="load">
          {{ loading ? '读取中…' : '读取' }}
        </button>
        <button class="btn ghost" :disabled="!canPrev" @click="step(-1)">← 上一帧</button>
        <button class="btn ghost" :disabled="!canNext" @click="step(1)">下一帧 →</button>
        <button
          class="btn danger"
          :disabled="!detail || deleting"
          @click="deleteCurrent"
          title="删除当前帧的原始数据（不可撤销）"
        >
          {{ deleting ? '删除中…' : '删除当前帧' }}
        </button>
        <div class="spacer" />
        <input v-model="query" type="search" placeholder="搜代号或名称" style="width: 150px" />
      </div>

      <div v-if="err" class="err">{{ err }}</div>

      <div class="meta" v-if="detail">
        <span class="chip strong">帧 #{{ detail.index }}</span>
        <span class="chip">{{ detail.time }}</span>
        <span class="chip">{{ detail.file }}</span>
        <span class="chip">偏移 {{ detail.offset }}</span>
        <span class="chip">seq {{ detail.seq }}</span>
        <span class="chip alert" v-if="alertCount">越限 {{ alertCount }}</span>
        <span class="chip warn" v-if="detail.flagLabels?.length" :title="detail.flagLabels.join('、')">
          {{ detail.flagLabels.join('、') }}
        </span>
        <div class="spacer" />
        <label class="chk">
          <input v-model="onlyMeaningful" type="checkbox" />
          只看有效项（{{ shownCount }}/{{ totalCount }}）
        </label>
        <button class="btn ghost" @click="copyRaw">复制原始帧</button>
        <button class="btn ghost" @click="copyTable">复制表格</button>
        <button class="btn primary" @click="exportCSV" title="导出本帧全部参数为 CSV">
          导出 CSV
        </button>
      </div>

      <div class="table-wrap" v-if="detail">
        <table>
          <thead>
            <tr>
              <th class="c-code">参数代号</th>
              <th class="c-name">参数名称</th>
              <th class="c-val">取值</th>
              <th class="c-unit">单位</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in rows"
              :key="r.code"
              :class="{
                reserved: r.isReserved,
                placeholder: isPlaceholder(r.value),
                alert: r.outOfRange,
              }"
            >
              <td class="c-code">{{ r.code }}</td>
              <td class="c-name" :title="r.name">
                {{ r.name || '—' }}
                <span class="func" v-if="funcLabel[r.func]">{{ funcLabel[r.func] }}</span>
                <span class="range" v-if="r.range">正常 {{ r.range }}</span>
              </td>
              <td class="c-val" :title="r.outOfRange ? '超出正常值范围 ' + r.range : ''">
                {{ fmtVal(r.value) }}<span v-if="r.outOfRange" class="alert-mark">▲</span>
              </td>
              <td class="c-unit">{{ r.unit || '' }}</td>
            </tr>
          </tbody>
        </table>
        <div v-if="!rows.length" class="empty">没有匹配的参数</div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.overlay {
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.28);
  backdrop-filter: blur(1.5px);
  display: grid;
  place-items: center;
  z-index: 50;
}
.modal {
  width: min(880px, 94vw);
  height: min(800px, 90vh);
  background: var(--bg-soft);
  border: 1px solid var(--line);
  border-radius: 10px;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  box-shadow: 0 24px 64px rgba(16, 24, 40, 0.18);
}
header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 11px 14px;
  border-bottom: 1px solid var(--line);
  flex: none;
}
.hint {
  color: var(--text-mute);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}
.spacer {
  flex: 1;
}
.controls {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 14px;
  border-bottom: 1px solid var(--line-soft);
  flex: none;
  flex-wrap: wrap;
  background: var(--bg-elev);
}
.meta {
  display: flex;
  gap: 7px;
  align-items: center;
  flex-wrap: wrap;
  padding: 8px 14px;
  border-bottom: 1px solid var(--line-soft);
  flex: none;
}
.chip {
  background: var(--bg-elev);
  border: 1px solid var(--line-soft);
  border-radius: 5px;
  padding: 1px 7px;
  font-size: 11px;
  color: var(--text-dim);
  font-variant-numeric: tabular-nums;
}
.chip.strong {
  background: var(--accent-soft);
  border-color: var(--accent-line);
  color: var(--accent);
  font-weight: 500;
}
.chk {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--text-dim);
  font-size: 12px;
  cursor: pointer;
  user-select: none;
}
.err {
  margin: 8px 14px;
  padding: 7px 10px;
  background: var(--danger-soft);
  border: 1px solid var(--danger-line);
  border-radius: 6px;
  color: #b91c1c;
  font-size: 12px;
}
.table-wrap {
  flex: 1;
  overflow: auto;
  min-height: 0;
  padding: 0 14px 14px;
}
table {
  width: 100%;
  border-collapse: collapse;
  font-size: 12px;
  table-layout: fixed;
}
thead th {
  position: sticky;
  top: 0;
  background: var(--bg-soft);
  text-align: left;
  padding: 7px 8px;
  color: var(--text-mute);
  font-weight: 500;
  border-bottom: 1px solid var(--line);
  font-size: 11px;
  z-index: 1;
}
tbody td {
  padding: 3px 8px;
  border-bottom: 1px solid var(--line-soft);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.c-code {
  width: 86px;
  font-variant-numeric: tabular-nums;
  color: var(--text-dim);
}
.c-name {
  color: var(--text);
}
.c-val {
  width: 110px;
  text-align: right;
  font-variant-numeric: tabular-nums;
  font-weight: 500;
}
.c-unit {
  width: 56px;
  color: var(--text-mute);
  font-size: 11px;
}
.func {
  display: inline-block;
  margin-left: 6px;
  padding: 0 5px;
  border-radius: 4px;
  font-size: 10px;
  color: var(--text-mute);
  background: var(--bg-elev);
  border: 1px solid var(--line-soft);
  vertical-align: 1px;
}
.range {
  display: inline-block;
  margin-left: 6px;
  font-size: 10px;
  color: var(--text-mute);
}
.alert-mark {
  margin-left: 4px;
  color: var(--danger);
  font-size: 9px;
}
/* 越限项标红 */
tr.alert td {
  background: var(--danger-soft);
}
tr.alert .c-val {
  color: var(--danger);
  font-weight: 600;
}
.chip.alert {
  background: var(--danger-soft);
  border-color: var(--danger-line);
  color: var(--danger);
  font-weight: 600;
}
.chip.warn {
  background: #fffbeb;
  border-color: #fde68a;
  color: #b45309;
}
tbody tr:hover {
  background: var(--bg-hover);
}
/* 预留/占位行弱化显示，但仍可见 */
tr.reserved td {
  color: var(--text-mute);
}
tr.reserved .c-name {
  color: var(--text-mute);
}
/* 填充值（0xa5a5…）同样弱化 */
tr.placeholder .c-val {
  color: var(--text-mute);
  font-weight: 400;
}
.empty {
  padding: 28px;
  text-align: center;
  color: var(--text-mute);
  font-size: 12px;
}
</style>
