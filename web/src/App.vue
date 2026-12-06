<script setup>
import { computed, onMounted, ref } from 'vue'
import { api, formatMs, groupParams } from './api.js'
import CurvePanel from './components/CurvePanel.vue'
import ParamPicker from './components/ParamPicker.vue'
import FrameInspector from './components/FrameInspector.vue'
import Bm2DbDialog from './components/Bm2DbDialog.vue'
import OpenDbDialog from './components/OpenDbDialog.vue'
import DbSplitDialog from './components/DbSplitDialog.vue'
import DbMergeDialog from './components/DbMergeDialog.vue'

const loading = ref(true)
const error = ref('')
const meta = ref(null)
const params = ref([])
const groups = ref([])
const groupOrder = ref([])

const selected = ref(['ZDN118', 'ZDN129'])
const timeRange = ref({ from: '', to: '' })
const inspectorOpen = ref(false)
const bm2dbOpen = ref(false)
const openDbOpen = ref(false)
const dbSplitOpen = ref(false)
const dbMergeOpen = ref(false)
const validOnly = ref(true) // 默认只统计有效帧

const stats = computed(() => meta.value?.stats || null)
const quality = computed(() => meta.value?.quality || null)
const paramMap = computed(() => {
  const m = new Map()
  for (const p of params.value) m.set(p.code, p)
  return m
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const m = await api.meta()
    meta.value = m
    params.value = m.params || []
    groupOrder.value = m.groupOrder || []
    groups.value = groupParams(params.value, groupOrder.value)
    timeRange.value = {
      from: formatMs(m.timeRange.minMs),
      to: formatMs(m.timeRange.maxMs),
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(load)

function toggleCode(code) {
  const i = selected.value.indexOf(code)
  if (i >= 0) selected.value.splice(i, 1)
  else if (selected.value.length < 8) selected.value.push(code)
}

function clearSelection() {
  selected.value = []
}

async function reloadData() {
  try {
    const r = await api.reload()
    await load()
    error.value = ''
    alert(`已重新扫描：${r.frames} 帧，用时 ${r.elapsed}`)
  } catch (e) {
    error.value = e.message
  }
}

async function onBm2DbDone() {
  // 转换并切换数据源后，刷新 meta/曲线
  await load()
  error.value = ''
}

async function onOpenDb(path) {
  await api.openDb(path)
  await load()
  error.value = ''
}

// 单帧删除后刷新全局 meta（帧数/质量/时间范围），保持两处显示一致
async function onFrameDeleted() {
  await load()
}
</script>

<template>
  <div class="wrap">
    <header class="topbar">
      <div class="brand">
        <span class="mark">LY</span>
        <div class="titles">
          <strong>LYData</strong>
          <span class="sub">电池测试数据分析</span>
        </div>
      </div>

      <div class="meta" v-if="stats">
        <span class="chip"><i>帧</i><b>{{ stats.frames.toLocaleString() }}</b></span>
        <span class="chip"><i>参数</i><b>{{ stats.params }}</b></span>
        <span class="chip"><i>文件</i><b>{{ stats.fileCount }}</b></span>
        <span class="chip range">{{ stats.startTime }} → {{ stats.endTime }}</span>
      </div>

      <div class="actions">
        <button class="btn ghost" @click="openDbOpen = true" title="选择要使用的数据库">
          打开数据库
        </button>
        <button class="btn ghost" @click="dbSplitOpen = true" title="按时间把一个数据库切分为两个">
          数据库切片
        </button>
        <button class="btn ghost" @click="dbMergeOpen = true" title="把两个数据库合并为一个">
          数据库组合
        </button>
        <button class="btn ghost" @click="bm2dbOpen = true" title="拖入 .bm 文件，转换为可读取的 db">
          bm2db
        </button>
        <button class="btn ghost" @click="reloadData" title="重建索引，让数据库里新增的帧生效">
          重建索引
        </button>
        <button class="btn ghost" @click="inspectorOpen = true">单帧查看</button>
      </div>
    </header>

    <div v-if="error" class="banner danger">
      <span>{{ error }}</span>
      <button class="btn ghost" @click="load">重试</button>
    </div>

    <!-- 数据质量面板 -->
    <div v-if="quality && !loading" class="quality-bar">
      <span class="q-title">数据质量</span>
      <label class="q-toggle" title="排除全零帧、0xA5 填充、损坏帧后再统计与绘图">
        <input v-model="validOnly" type="checkbox" />
        仅有效帧
      </label>
      <span class="q-item ok"><i>有效</i><b>{{ quality.valid.toLocaleString() }}</b></span>
      <span class="q-item" :class="{ warn: quality.allZero > 0 }"><i>全零</i><b>{{ quality.allZero.toLocaleString() }}</b></span>
      <span class="q-item" :class="{ warn: quality.padA5 > 0 }"><i>A5填充</i><b>{{ quality.padA5.toLocaleString() }}</b></span>
      <span class="q-item" :class="{ danger: quality.hexCorrupt + quality.timeInvalid > 0 }"><i>损坏/时间异常</i><b>{{ (quality.hexCorrupt + quality.timeInvalid).toLocaleString() }}</b></span>
      <span class="q-item" title="产品 DY(598) 已按产品隔离全部过滤"><i>DY已过滤</i><b>{{ (quality.filteredDY || 0).toLocaleString() }}</b></span>
      <span class="q-hint" v-if="quality.total > 0">
        有效率 {{ (100 * quality.valid / quality.total).toFixed(1) }}%
      </span>
    </div>

    <div v-if="loading" class="center">
      <span class="spinner" />
      正在加载元数据……
    </div>

    <main v-else class="body">
      <aside class="side">
        <ParamPicker
          :groups="groups"
          :selected="selected"
          :param-map="paramMap"
          @toggle="toggleCode"
          @clear="clearSelection"
        />
      </aside>
      <section class="main">
        <CurvePanel
          :params="params"
          :selected="selected"
          :time-range="timeRange"
          :bounds="meta?.timeRange"
          :valid-only="validOnly"
          @update:timeRange="timeRange = $event"
        />
      </section>
    </main>

    <FrameInspector
      v-if="inspectorOpen"
      :bounds="meta?.timeRange"
      :params="params"
      :total-frames="stats?.frames || 0"
      @close="inspectorOpen = false"
      @deleted="onFrameDeleted"
    />

    <Bm2DbDialog
      v-if="bm2dbOpen"
      @close="bm2dbOpen = false"
      @done="onBm2DbDone"
    />

    <OpenDbDialog
      v-if="openDbOpen"
      @close="openDbOpen = false"
      @open="onOpenDb"
    />

    <DbSplitDialog
      v-if="dbSplitOpen"
      @close="dbSplitOpen = false"
      @done="onBm2DbDone"
    />

    <DbMergeDialog
      v-if="dbMergeOpen"
      @close="dbMergeOpen = false"
      @done="onBm2DbDone"
    />
  </div>
</template>

<style scoped>
.wrap {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.topbar {
  display: flex;
  align-items: center;
  gap: 18px;
  padding: 10px 16px;
  border-bottom: 1px solid var(--line);
  background: var(--bg-soft);
  flex: none;
  box-shadow: var(--shadow);
  z-index: 2;
}
.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  flex: none;
}
.mark {
  width: 26px;
  height: 26px;
  border-radius: 7px;
  background: linear-gradient(135deg, #2563eb, #3b82f6);
  color: #fff;
  font-size: 11px;
  font-weight: 700;
  display: grid;
  place-items: center;
  letter-spacing: 0.5px;
  box-shadow: 0 2px 6px rgba(37, 99, 235, 0.28);
}
.titles {
  display: flex;
  flex-direction: column;
  line-height: 1.2;
}
.titles strong {
  font-size: 14px;
  letter-spacing: 0.2px;
}
.titles .sub {
  color: var(--text-mute);
  font-size: 11px;
}
.meta {
  display: flex;
  gap: 7px;
  align-items: center;
  flex-wrap: wrap;
  flex: 1;
  min-width: 0;
}
.chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  background: var(--bg-elev);
  border: 1px solid var(--line-soft);
  border-radius: 5px;
  padding: 2px 8px;
  font-size: 12px;
  color: var(--text);
  white-space: nowrap;
}
.chip i {
  font-style: normal;
  color: var(--text-mute);
  font-size: 11px;
}
.chip b {
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}
.chip.range {
  color: var(--text-mute);
  font-variant-numeric: tabular-nums;
  font-size: 11px;
  background: transparent;
  border-color: transparent;
}
.actions {
  display: flex;
  gap: 8px;
  flex: none;
}
.banner {
  padding: 9px 16px;
  display: flex;
  gap: 12px;
  align-items: center;
  font-size: 12px;
  flex: none;
}
.quality-bar {
  display: flex;
  align-items: center;
  gap: 14px;
  flex-wrap: wrap;
  padding: 6px 16px;
  border-bottom: 1px solid var(--line-soft);
  background: var(--bg-elev);
  font-size: 11px;
  flex: none;
}
.q-title {
  font-weight: 600;
  color: var(--text-dim);
}
.q-toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--text);
  cursor: pointer;
  user-select: none;
  font-weight: 500;
}
.q-item {
  display: inline-flex;
  gap: 5px;
  align-items: baseline;
  color: var(--text-dim);
}
.q-item i {
  font-style: normal;
  color: var(--text-mute);
}
.q-item b {
  font-variant-numeric: tabular-nums;
  font-weight: 500;
}
.q-item.ok b {
  color: var(--ok);
}
.q-item.warn b {
  color: var(--warn);
}
.q-item.danger b {
  color: var(--danger);
}
.q-hint {
  color: var(--text-mute);
  margin-left: auto;
}
.banner.danger {
  background: var(--danger-soft);
  border-bottom: 1px solid var(--danger-line);
  color: #b91c1c;
}
.center {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  color: var(--text-mute);
}
.spinner {
  width: 14px;
  height: 14px;
  border: 2px solid var(--line);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
.body {
  flex: 1;
  display: flex;
  min-height: 0;
}
.side {
  width: 316px;
  flex: none;
  border-right: 1px solid var(--line);
  background: var(--bg-soft);
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg-soft);
}
</style>
