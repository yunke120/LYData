<script setup>
import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import * as echarts from 'echarts'
import { api, formatMs, localInputToMs, msToLocalInput } from '../api.js'

const props = defineProps({
  params: { type: Array, default: () => [] },
  selected: { type: Array, default: () => [] },
  timeRange: { type: Object, default: () => ({ from: '', to: '' }) },
  bounds: { type: Object, default: null },
  validOnly: { type: Boolean, default: true },
})
const emit = defineEmits(['update:timeRange'])

const chartEl = ref(null)
const chart = shallowRef(null)

const loading = ref(false)
const err = ref('')
const resp = ref(null)
const showPoints = ref(4000)
const mode = ref('auto')

// 条件过滤：帧级 AND，只保留满足所有条件的帧。
// 每项 { key: 唯一id, code: 参数代号, min: 字符串, max: 字符串 }
let filterKey = 0
const filters = ref([])
function addFilter() {
  filters.value.push({ key: ++filterKey, code: '', min: '', max: '' })
}
function removeFilter(key) {
  filters.value = filters.value.filter((f) => f.key !== key)
}
const activeFilters = computed(() =>
  filters.value.filter((f) => f.code && (f.min !== '' || f.max !== ''))
)
const filteredOut = computed(() => resp.value?.filteredOut || 0)

const fromInput = ref('')
const toInput = ref('')
const paramMap = computed(() => {
  const m = new Map()
  for (const p of props.params) m.set(p.code, p)
  return m
})

// 明色背景下饱和度略高的调色板，8 条曲线仍可区分
const COLORS = [
  '#2563eb', '#16a34a', '#d97706', '#dc2626',
  '#7c3aed', '#0891b2', '#db2777', '#65a30d',
]

const GRID = '#e7edf4'
const AXIS = '#cbd5e1'
const LABEL = '#78859a'
const TOOLTIP_BG = 'rgba(255,255,255,0.98)'

function colorOf(i) {
  return COLORS[i % COLORS.length]
}

function syncInputs() {
  fromInput.value = msToLocalInput(localInputToMs(props.timeRange.from) || props.bounds?.minMs)
  toInput.value = msToLocalInput(localInputToMs(props.timeRange.to) || props.bounds?.maxMs)
}

function applyTime() {
  emit('update:timeRange', {
    from: fromInput.value ? fromInput.value.replace('T', ' ') : '',
    to: toInput.value ? toInput.value.replace('T', ' ') : '',
  })
}

function resetTime() {
  if (!props.bounds) return
  fromInput.value = msToLocalInput(props.bounds.minMs)
  toInput.value = msToLocalInput(props.bounds.maxMs)
  applyTime()
}

function zoomPreset(hours) {
  const end = props.bounds?.maxMs || Date.now()
  const start = end - hours * 3600 * 1000
  fromInput.value = msToLocalInput(start)
  toInput.value = msToLocalInput(end)
  applyTime()
}

// 请求序号：冷缓存时一次查询要 1 秒多，期间用户改区间会让旧响应后到、
// 用旧数据覆盖新图。回调时只认最新一次请求。
let reqSeq = 0

async function fetchData() {
  if (!props.selected.length) {
    resp.value = null
    render()
    return
  }
  const mySeq = ++reqSeq
  loading.value = true
  err.value = ''
  try {
    const data = await api.series({
      codes: props.selected,
      from: props.timeRange.from,
      to: props.timeRange.to,
      // 「全量」传 0，后端语义为不抽稀
      maxPoints: showPoints.value,
      mode: mode.value,
      validOnly: props.validOnly,
      filters: activeFilters.value,
    })
    if (mySeq !== reqSeq) return // 已有更新的请求，丢弃本次结果
    resp.value = data
    render()
  } catch (e) {
    if (mySeq !== reqSeq) return
    err.value = e.message
  } finally {
    if (mySeq === reqSeq) loading.value = false
  }
}

// 导出当前区间与所选参数为 CSV。默认按原始帧导出，不跟随界面上的点数档位，
// 只有显式勾选「按当前点数」才抽稀。
const exportSampled = ref(false)
const exporting = ref(false)

function exportXLSX() {
  if (!props.selected.length) return
  exporting.value = true
  try {
    api.exportSeriesXLSX({
      codes: props.selected,
      from: props.timeRange.from,
      to: props.timeRange.to,
      maxPoints: exportSampled.value ? showPoints.value : undefined,
      mode: exportSampled.value ? mode.value : 'raw',
      validOnly: props.validOnly,
      filters: activeFilters.value,
    })
  } finally {
    // 下载是浏览器异步行为，这里只恢复按钮状态
    setTimeout(() => (exporting.value = false), 600)
  }
}

// ---- 双光标测量 ----
const cursorMode = ref(false)
const measureCode = ref('')
const pointA = ref(null) // { idx, time, val }
const pointB = ref(null)

const measureInfo = computed(() => {
  const code = measureCode.value || props.selected[0]
  const p = paramMap.value.get(code)
  return {
    code,
    name: p?.name || code,
    unit: p?.unit && p.unit !== '/' ? p.unit : '',
    yAxisIndex: p?.unit === 'A' ? 1 : 0,
  }
})

// 测量结果：dx = 两次点击的索引差/时间差，dy = 曲线值差（B - A）
const measureResult = computed(() => {
  if (!pointA.value || !pointB.value) return null
  const a = pointA.value
  const b = pointB.value
  let timeMs = null
  try {
    const ta = new Date(a.time.replace(' ', 'T')).getTime()
    const tb = new Date(b.time.replace(' ', 'T')).getTime()
    if (Number.isFinite(ta) && Number.isFinite(tb)) timeMs = tb - ta
  } catch { /* 时间格式异常时不显示时间差 */ }
  return {
    dxIdx: b.idx - a.idx,
    dxTime: timeMs,
    dy: (b.val ?? 0) - (a.val ?? 0),
  }
})

function fmtVal(v) {
  if (v == null || !isFinite(v)) return '—'
  return Number(v).toFixed(3)
}
function fmtSigned(v) {
  if (v == null || !isFinite(v)) return '—'
  const s = Number(v).toFixed(3)
  return v > 0 ? `+${s}` : s
}

function fmtDuration(ms) {
  if (ms == null) return '—'
  const sign = ms < 0 ? '-' : ''
  let s = Math.abs(ms)
  const h = Math.floor(s / 3600000); s -= h * 3600000
  const m = Math.floor(s / 60000); s -= m * 60000
  const sec = Math.floor(s / 1000); const msec = Math.floor(s % 1000)
  const p = (n, w = 2) => String(n).padStart(w, '0')
  return `${sign}${p(h)}:${p(m)}:${p(sec)}.${p(msec, 3)}`
}

function toggleCursor() {
  cursorMode.value = !cursorMode.value
  if (cursorMode.value) {
    if (!props.selected.includes(measureCode.value)) measureCode.value = props.selected[0]
  } else {
    clearMeasure()
  }
  render()
}

function clearMeasure() {
  pointA.value = null
  pointB.value = null
  drawCursors()
}

// 在图表上叠加两条十字线（graphic merge，不重建整图）
function drawCursors() {
  if (!chart.value) return
  const graphics = []
  const el = chartEl.value
  const w = el?.clientWidth || 600
  const h = el?.clientHeight || 400
  const yAxisIndex = measureInfo.value.yAxisIndex
  const addCross = (pt, color, label) => {
    if (!pt) return
    const px = chart.value.convertToPixel({ xAxisIndex: 0 }, pt.idx)
    if (px == null || !isFinite(px)) return
    graphics.push({
      type: 'line',
      shape: { x1: px, y1: 38, x2: px, y2: h - 66 },
      style: { stroke: color, lineWidth: 1.2, lineDash: [4, 3] },
      silent: true, z: 100,
    })
    if (pt.val != null) {
      const py = chart.value.convertToPixel({ yAxisIndex }, pt.val)
      if (py != null && isFinite(py)) {
        graphics.push({
          type: 'line',
          shape: { x1: 62, y1: py, x2: w - 62, y2: py },
          style: { stroke: color, lineWidth: 1.2, lineDash: [4, 3] },
          silent: true, z: 100,
        })
      }
    }
    graphics.push({
      type: 'text',
      style: { text: label, x: px + 4, y: 40, fill: color, font: 'bold 12px sans-serif' },
      silent: true, z: 101,
    })
  }
  addCross(pointA.value, '#2563eb', 'A')
  addCross(pointB.value, '#dc2626', 'B')
  chart.value.setOption({ graphic: graphics }, { replaceMerge: ['graphic'] })
}

// zr 点击：把像素换算成 (索引, 曲线值)，依次落 A、B，第三次重新开始
let zrClickHandler = null
function bindChartEvents() {
  zrClickHandler = (e) => {
    if (!cursorMode.value || !resp.value) return
    // 只响应绘图区内的点击
    const w = chartEl.value.clientWidth
    const h = chartEl.value.clientHeight
    if (e.offsetX < 62 || e.offsetX > w - 62 || e.offsetY < 38 || e.offsetY > h - 66) return
    let data
    try {
      data = chart.value.convertFromPixel(
        { xAxisIndex: 0, yAxisIndex: measureInfo.value.yAxisIndex },
        [e.offsetX, e.offsetY])
    } catch { return }
    if (!data || !isFinite(data[0])) return
    const times = resp.value.times || []
    if (!times.length) return
    let idx = Math.round(data[0])
    if (idx < 0) idx = 0
    if (idx >= times.length) idx = times.length - 1
    const code = measureInfo.value.code
    const vals = resp.value.series?.[code] || []
    const pt = { idx, time: times[idx], val: vals[idx] ?? null }
    if (!pointA.value || pointB.value) {
      pointA.value = pt
      pointB.value = null
    } else {
      pointB.value = pt
    }
    drawCursors()
  }
  chart.value.getZr().on('click', zrClickHandler)

  // cursor 模式下点图例 = 切换测量曲线（不隐藏曲线）
  chart.value.on('legendselectchanged', (params) => {
    if (!cursorMode.value) return
    const name = params.name
    const code = props.selected.find((c) => {
      const p = paramMap.value.get(c)
      const label = p?.name ? `${p.name}${p.unit ? ` (${p.unit})` : ''}` : `${c}${p.unit ? ` (${p.unit})` : ''}`
      return label === name
    })
    if (code) {
      measureCode.value = code
      clearMeasure()
    }
    // 恢复图例为全选：cursor 模式下图例只用于选测量目标，不隐藏曲线
    const sel = {}
    legendNames().forEach((n) => { sel[n] = true })
    chart.value.dispatchAction({ type: 'legendAllSelect' })
  })
}

function legendNames() {
  return props.selected.map((c) => {
    const p = paramMap.value.get(c)
    return p?.name ? `${p.name}${p.unit ? ` (${p.unit})` : ''}` : `${c}${p.unit ? ` (${p.unit})` : ''}`
  })
}

function buildOption() {
  const r = resp.value
  if (!r || !r.times?.length) {
    return {
      backgroundColor: 'transparent',
      title: {
        text: props.selected.length ? '所选区间内没有数据' : '从左侧选择参数以绘制曲线',
        left: 'center',
        top: 'middle',
        textStyle: { color: LABEL, fontSize: 13, fontWeight: 'normal' },
      },
    }
  }
  const series = []
  const legend = []
  // series 的 name 是参数名称，tooltip 需要代号，用 seriesIndex 反查
  const seriesCodes = []
  // 单位 A 的归右轴（电流），其余归左轴（电压/温度等）
  const isCurrent = (p) => p?.unit === 'A'
  props.selected.forEach((code, i) => {
    const vals = r.series[code]
    if (!vals) return
    const p = paramMap.value.get(code)
    const unit = p?.unit ? ` (${p.unit})` : ''
    const alertData = r.alerts?.[code]
    // 图例显示参数名称，代号保留在 tooltip 里
    const name = p?.name ? `${p.name}${unit}` : `${code}${unit}`
    legend.push(name)

    // 阈值线：参数表正常值范围的上下限
    const markLine = []
    if (alertData?.enabled) {
      if (Number.isFinite(alertData.lo)) {
        markLine.push({
          yAxis: alertData.lo,
          name: '下限',
          lineStyle: { color: '#dc2626', type: 'dashed', width: 1 },
          label: { formatter: `下限 ${alertData.lo}`, color: '#dc2626', fontSize: 10, position: 'insideEndTop' },
        })
      }
      if (Number.isFinite(alertData.hi)) {
        markLine.push({
          yAxis: alertData.hi,
          name: '上限',
          lineStyle: { color: '#dc2626', type: 'dashed', width: 1 },
          label: { formatter: `上限 ${alertData.hi}`, color: '#dc2626', fontSize: 10, position: 'insideEndTop' },
        })
      }
    }

    // 越限高亮：用 markPoint 在越限的抽稀点上打红点。
    // spikeIdx 是区间相对下标；抽稀后 data 下标与相对下标不同，
    // 需要在 relPicked 里定位。后端没返回 relPicked，改用服务端
    // 给的 alerts.spikeIdx 配合 times 匹配（见下方 spikeIdxSet）。
    const markPoint = []
    if (alertData?.spikeIdx?.length) {
      const sIdx = new Set(alertData.spikeIdx)
      // resp.times 对应抽稀后的点，需要把相对下标映射回来；
      // 后端额外返回了 timeMs 数组，spikeIdx 指的是全区间相对下标。
      // 这里用 r.hitIdx（若有）精确映射，否则不高亮以免错位。
      const hits = r.hitIdx?.[code] || []
      for (const di of hits) {
        if (di < 0 || di >= vals.length) continue
        markPoint.push({
          coord: [di, vals[di]],
          symbol: 'circle',
          symbolSize: 7,
          itemStyle: { color: '#dc2626' },
          label: { show: false },
        })
      }
    }

    const s = {
      name,
      type: 'line',
      yAxisIndex: isCurrent(p) ? 1 : 0,
      showSymbol: false,
      sampling: 'lttb',
      data: vals,
      lineStyle: { width: 1.4, color: colorOf(i) },
      itemStyle: { color: colorOf(i) },
      connectNulls: false,
      emphasis: { focus: 'series', lineStyle: { width: 2.2 } },
    }
    if (markLine.length) s.markLine = { symbol: 'none', silent: true, data: markLine }
    if (markPoint.length) s.markPoint = { data: markPoint }
    series.push(s)
    seriesCodes.push(code)
  })
  return {
    backgroundColor: 'transparent',
    animation: false,
    grid: { left: 62, right: 62, top: 38, bottom: 66 },
    legend: {
      data: legend,
      top: 6,
      textStyle: { color: LABEL, fontSize: 11 },
      itemWidth: 14,
      itemHeight: 8,
      inactiveColor: '#c3cbd6',
    },
    tooltip: {
      show: !cursorMode.value,
      trigger: 'axis',
      axisPointer: {
        type: 'cross',
        lineStyle: { color: '#94a3b8', width: 1 },
        crossStyle: { color: '#94a3b8' },
        label: { backgroundColor: '#475569', color: '#fff' },
      },
      backgroundColor: TOOLTIP_BG,
      borderColor: AXIS,
      borderWidth: 1,
      padding: [9, 11],
      textStyle: { color: '#1c2430', fontSize: 12 },
      extraCssText: 'box-shadow: 0 4px 16px rgba(16,24,40,.12); border-radius:6px;',
      confine: true,
      formatter(ps) {
        if (!ps.length) return ''
        const idx = ps[0].dataIndex
        const t = r.times[idx]
        const frameNo = r.frameIdx?.[idx]
        const head =
          `<div style="color:${LABEL};margin-bottom:6px">` +
          `<span style="font-variant-numeric:tabular-nums">${t}</span>` +
          (frameNo !== undefined && frameNo !== null
            ? ` <span style="margin-left:10px;padding:1px 6px;border-radius:4px;` +
              `background:#e8f0fe;color:#2563eb;font-size:11px">第 ${frameNo.toLocaleString()} 帧</span>`
            : '') +
          `</div>`
        let html = head
        for (const p of ps) {
          const v = p.value
          const code = seriesCodes[p.seriesIndex] || ''
          const meta = paramMap.value.get(code)
          const label = code ? `${code} ${String(p.seriesName)}` : String(p.seriesName)
          const unit = meta?.unit && meta.unit !== '/' ? meta.unit : ''
          const num =
            v === null || v === undefined ? '—' : Number(v).toFixed(3)
          html +=
            `<div style="display:flex;gap:16px;justify-content:space-between;align-items:baseline;margin-top:2px">` +
            `<span style="max-width:230px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">` +
            `${p.marker}${label}</span>` +
            `<b style="font-variant-numeric:tabular-nums;white-space:nowrap">` +
            `${num}${unit ? ' ' + unit : ''}</b></div>`
        }
        return html
      },
    },
    xAxis: {
      type: 'category',
      data: r.times,
      axisLine: { lineStyle: { color: AXIS } },
      axisTick: { show: false },
      axisLabel: { color: LABEL, fontSize: 10, hideOverlap: true },
      splitLine: { show: false },
    },
    yAxis: [
      {
        type: 'value',
        name: '电压/温度',
        nameTextStyle: { color: LABEL, fontSize: 10 },
        scale: true,
        axisLine: { show: true, lineStyle: { color: AXIS } },
        axisTick: { show: false },
        axisLabel: { color: LABEL, fontSize: 10 },
        splitLine: { lineStyle: { color: GRID, type: 'solid' } },
      },
      {
        type: 'value',
        name: '电流 (A)',
        nameTextStyle: { color: LABEL, fontSize: 10 },
        scale: true,
        axisLine: { show: true, lineStyle: { color: AXIS } },
        axisTick: { show: false },
        axisLabel: { color: LABEL, fontSize: 10 },
        splitLine: { show: false },
      },
    ],
    dataZoom: [
      { type: 'inside', throttle: 60 },
      {
        type: 'slider',
        height: 22,
        bottom: 16,
        borderColor: GRID,
        backgroundColor: '#f8fafc',
        fillerColor: 'rgba(37,99,235,0.10)',
        handleStyle: { color: '#fff', borderColor: AXIS, borderWidth: 1 },
        moveHandleStyle: { color: '#e2e8f0' },
        textStyle: { color: LABEL, fontSize: 10 },
        dataBackground: {
          lineStyle: { color: '#cbd5e1' },
          areaStyle: { color: '#eef2f7' },
        },
        selectedDataBackground: {
          lineStyle: { color: '#93b4f5' },
          areaStyle: { color: '#dbeafe' },
        },
      },
    ],
    series,
  }
}

function render() {
  if (!chart.value) return
  chart.value.setOption(buildOption(), { notMerge: true })
  if (cursorMode.value) drawCursors()
}

let resizeObs = null
onMounted(() => {
  chart.value = echarts.init(chartEl.value, null, { renderer: 'canvas' })
  syncInputs()
  render()
  bindChartEvents()
  fetchData()
  resizeObs = new ResizeObserver(() => {
    chart.value?.resize()
    if (cursorMode.value) drawCursors()
  })
  resizeObs.observe(chartEl.value)
})

onBeforeUnmount(() => {
  resizeObs?.disconnect()
  chart.value?.dispose()
})

watch(
  () => [props.selected, props.timeRange, showPoints.value, mode.value, props.validOnly, activeFilters.value],
  () => {
    syncInputs()
    fetchData()
  },
  { deep: true },
)

const stepText = computed(() => {
  const r = resp.value
  if (!r) return ''
  return r.step > 1
    ? `共 ${r.total.toLocaleString()} 帧，按 1/${r.step} 抽稀为 ${r.returned.toLocaleString()} 点`
    : `共 ${r.total.toLocaleString()} 帧，逐帧返回`
})
</script>

<template>
  <div class="panel">
    <div class="toolbar">
      <div class="row">
        <label class="lb">区间</label>
        <input v-model="fromInput" type="datetime-local" step="1" @change="applyTime" />
        <span class="tilde">→</span>
        <input v-model="toInput" type="datetime-local" step="1" @change="applyTime" />
        <button class="btn ghost" @click="resetTime">全部</button>
      </div>
      <div class="row">
        <label class="lb">快捷</label>
        <button class="btn ghost" @click="zoomPreset(1)">末 1h</button>
        <button class="btn ghost" @click="zoomPreset(6)">末 6h</button>
        <button class="btn ghost" @click="zoomPreset(24)">末 24h</button>
      </div>
      <div class="row">
        <label class="lb">点数</label>
        <select v-model.number="showPoints">
          <option :value="800">800</option>
          <option :value="2000">2000</option>
          <option :value="4000">4000</option>
          <option :value="20000">20000</option>
          <option :value="0">全量</option>
        </select>
        <label class="lb">模式</label>
        <select v-model="mode">
          <option value="auto">抽稀</option>
          <option value="raw">原始</option>
        </select>
      </div>
      <div class="spacer" />
      <div class="row">
        <span v-if="loading" class="hint loading">加载中…</span>
        <span v-else-if="resp" class="hint">{{ stepText }}</span>
        <label class="chk" title="默认导出原始帧；勾选后按上面的点数档位抽稀">
          <input v-model="exportSampled" type="checkbox" />按点数
        </label>
        <button
          class="btn"
          :class="{ primary: cursorMode }"
          :disabled="!selected.length"
          @click="toggleCursor"
          title="双光标测量：点击曲线两次落 A/B 光标，测 dx/dy；点图例切换测量曲线"
        >
          {{ cursorMode ? '测量中' : 'Cursor' }}
        </button>
        <button
          class="btn"
          :disabled="!selected.length || exporting"
          @click="exportXLSX"
          title="导出 Excel：Sheet1 解析数据，Sheet2 原始帧"
        >
          导出 Excel
        </button>
        <button class="btn ghost" :disabled="loading" @click="fetchData">刷新</button>
      </div>
    </div>

    <div v-if="err" class="err">{{ err }}</div>

    <div class="content">
      <div class="chart-wrap">
        <div ref="chartEl" class="chart" :class="{ measuring: cursorMode }" />
        <div v-if="cursorMode" class="measure-box">
          <div class="m-head">
            <span class="m-dot a"></span>A / <span class="m-dot b"></span>B
            <span class="m-code">{{ measureInfo.name }}</span>
            <button class="m-close" @click="toggleCursor">×</button>
          </div>
          <div v-if="!pointA" class="m-tip">点击曲线落下 A 光标</div>
          <div v-else-if="!pointB" class="m-tip">再点一次落下 B 光标</div>
          <template v-else>
            <div class="m-row"><i>A</i><b>{{ pointA.time }} · {{ fmtVal(pointA.val) }}{{ measureInfo.unit }}</b></div>
            <div class="m-row"><i>B</i><b>{{ pointB.time }} · {{ fmtVal(pointB.val) }}{{ measureInfo.unit }}</b></div>
            <div class="m-row hl"><i>Δt</i><b>{{ fmtDuration(measureResult?.dxTime) }} ({{ measureResult?.dxIdx }} 点)</b></div>
            <div class="m-row hl"><i>Δy</i><b>{{ fmtSigned(measureResult?.dy) }}{{ measureInfo.unit }}</b></div>
            <button class="m-clear" @click="clearMeasure">清除</button>
          </template>
        </div>
      </div>

      <!-- 右侧条件过滤 -->
      <aside class="filter-panel">
        <div class="fp-head">
          <strong>条件过滤</strong>
          <button class="btn ghost sm" @click="addFilter" title="添加一个过滤条件">+ 添加条件</button>
        </div>
        <p class="fp-tip">只保留满足所有条件的帧；留空表示不限该边界。</p>
        <div class="fp-list">
          <div v-for="f in filters" :key="f.key" class="fp-item">
            <div class="fp-row">
              <select v-model="f.code" class="fp-code" title="选择参数">
                <option value="">选择参数…</option>
                <option v-for="p in params" :key="p.code" :value="p.code">
                  {{ p.code }}{{ p.name ? ' ' + p.name : '' }}
                </option>
              </select>
              <button class="fp-del" @click="removeFilter(f.key)" title="删除此条件">×</button>
            </div>
            <div class="fp-row">
              <label>最小</label>
              <input v-model="f.min" type="number" step="any" placeholder="不限" />
              <label>最大</label>
              <input v-model="f.max" type="number" step="any" placeholder="不限" />
            </div>
          </div>
          <div v-if="!filters.length" class="fp-empty">无过滤条件</div>
        </div>
        <div v-if="activeFilters.length" class="fp-foot">
          已启用 {{ activeFilters.length }} 条 · 过滤掉 {{ filteredOut.toLocaleString() }} 帧
        </div>
      </aside>
    </div>

  </div>
</template>

<style scoped>
.panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}
.toolbar {
  display: flex;
  align-items: center;
  gap: 14px;
  flex-wrap: wrap;
  padding: 9px 12px;
  border-bottom: 1px solid var(--line-soft);
  flex: none;
  background: var(--bg-soft);
}
.row {
  display: flex;
  align-items: center;
  gap: 6px;
}
.lb {
  color: var(--text-mute);
  font-size: 11px;
  white-space: nowrap;
}
.tilde {
  color: var(--text-mute);
}
.spacer {
  flex: 1;
}
.chk {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--text-dim);
  font-size: 12px;
  cursor: pointer;
}
.hint {
  color: var(--text-mute);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}
.hint.loading {
  color: var(--accent);
}
.err {
  margin: 8px 12px;
  padding: 8px 10px;
  background: var(--danger-soft);
  border: 1px solid var(--danger-line);
  border-radius: 6px;
  color: #b91c1c;
  font-size: 12px;
}
.content {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: row;
}
.chart-wrap {
  flex: 1;
  min-width: 0;
  min-height: 0;
  padding: 6px 8px 0;
  position: relative;
}
.chart {
  width: 100%;
  height: 100%;
}
.chart.measuring {
  cursor: crosshair;
}
.measure-box {
  position: absolute;
  left: 74px;
  top: 44px;
  background: rgba(255,255,255,0.96);
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 8px 10px;
  box-shadow: 0 4px 16px rgba(16,24,40,.14);
  font-size: 11px;
  min-width: 230px;
  z-index: 5;
}
.m-head {
  display: flex;
  align-items: center;
  gap: 5px;
  font-weight: 600;
  margin-bottom: 6px;
  color: var(--text-dim);
}
.m-dot { width: 8px; height: 8px; border-radius: 50%; display: inline-block; }
.m-dot.a { background: #2563eb; }
.m-dot.b { background: #dc2626; }
.m-code {
  margin-left: 6px;
  font-weight: 500;
  color: var(--accent);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 120px;
}
.m-close { margin-left: auto; background: none; border: none; cursor: pointer; font-size: 15px; color: var(--text-mute); }
.m-tip { color: var(--text-mute); padding: 4px 0; }
.m-row { display: flex; gap: 8px; justify-content: space-between; margin-top: 3px; }
.m-row i { font-style: normal; color: var(--text-mute); }
.m-row b { font-variant-numeric: tabular-nums; font-weight: 500; }
.m-row.hl b { color: var(--accent); font-weight: 600; }
.m-clear {
  margin-top: 7px; padding: 2px 8px; font-size: 11px;
  background: var(--bg-elev); border: 1px solid var(--line-soft);
  border-radius: 4px; cursor: pointer; color: var(--text-dim);
}
.filter-panel {
  flex: none;
  width: 250px;
  border-left: 1px solid var(--line-soft);
  background: var(--bg-soft);
  padding: 8px 10px;
  display: flex;
  flex-direction: column;
  gap: 6px;
  overflow: auto;
}
.fp-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
}
.fp-tip {
  margin: 0;
  font-size: 10px;
  line-height: 1.4;
  color: var(--text-mute);
}
.fp-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.fp-item {
  border: 1px solid var(--line-soft);
  border-radius: 5px;
  background: var(--bg-elev);
  padding: 5px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.fp-row {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: 10px;
  color: var(--text-dim);
}
.fp-row label {
  flex: none;
}
.fp-code {
  flex: 1;
  min-width: 0;
  font-size: 11px;
  padding: 2px;
}
.fp-row input {
  flex: 1;
  min-width: 0;
  width: 70px;
  font-size: 11px;
  padding: 2px 4px;
}
.fp-del {
  flex: none;
  border: none;
  background: transparent;
  color: var(--text-mute);
  font-size: 15px;
  line-height: 1;
  cursor: pointer;
  padding: 0 2px;
}
.fp-del:hover {
  color: var(--danger);
}
.fp-empty {
  font-size: 11px;
  color: var(--text-mute);
  padding: 6px 2px;
}
.fp-foot {
  margin-top: auto;
  font-size: 10px;
  color: var(--text-dim);
  border-top: 1px solid var(--line-soft);
  padding-top: 6px;
}
.btn.sm {
  font-size: 10px;
  padding: 2px 6px;
}
</style>
