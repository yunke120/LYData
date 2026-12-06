// 与 Go 后端 /api 的薄封装
const BASE = import.meta.env.VITE_API_BASE || ''

async function req(path, params) {
  const url = new URL(BASE + path, window.location.origin)
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      if (v !== undefined && v !== null && v !== '') url.searchParams.set(k, v)
    }
  }
  const res = await fetch(url.toString())
  const text = await res.text()
  let data
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    throw new Error(`响应不是 JSON：${text.slice(0, 200)}`)
  }
  if (!res.ok) {
    throw new Error(data?.error || `请求失败 (${res.status})`)
  }
  return data
}

export const api = {
  health: () => req('/api/health'),
  meta: () => req('/api/meta'),
  params: () => req('/api/params'),
  stats: () => req('/api/stats'),
  reload: () => req('/api/reload'),
  source: () => req('/api/source'),
  bmFiles: () => req('/api/bm/files'),
  // 把 .bm 转换成可读取的 db；src/dst 缺省时自动推断，switch=1 转换后切换数据源
  bm2db: ({ src, dst, switchTo = true } = {}) =>
    req('/api/bm2db', {
      src,
      dst,
      switch: switchTo ? '1' : '0',
    }),
  dbList: () => req('/api/db/list'),
  openDb: (path) => req('/api/db/open', { path }),
  fsBrowse: (path) => req('/api/fs/browse', { path }),
  dbSplit: ({ src, splitAt, before, after } = {}) =>
    req('/api/db/split', { src, splitAt, before, after }),
  dbMerge: ({ a, b, output } = {}) =>
    req('/api/db/merge', { a, b, output }),
  // 上传 .bm，onProgress(0..1) 用 XHR 的上传进度回调
  uploadBm: (formData, onProgress) =>
    new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest()
      xhr.open('POST', BASE + '/api/bm/upload')
      if (xhr.upload && onProgress) {
        xhr.upload.onprogress = (e) => {
          if (e.lengthComputable) onProgress(e.loaded / e.total)
        }
      }
      xhr.onload = () => {
        let data
        try { data = JSON.parse(xhr.responseText) } catch { data = null }
        if (xhr.status >= 200 && xhr.status < 300) resolve(data)
        else reject(new Error(data?.error || `上传失败 (${xhr.status})`))
      }
      xhr.onerror = () => reject(new Error('上传网络错误'))
      xhr.send(formData)
    }),

  // codes: string[]；from/to 可以是 'YYYY-MM-DD HH:mm:ss' 或毫秒
  // validOnly: 只统计有效帧（排除全零/A5填充/损坏帧）
  // validOnly: 只统计有效帧；filters: [{code,min,max}] 帧级条件过滤
  series: ({ codes, from, to, maxPoints = 4000, mode = 'auto', validOnly = false, filters = [] }) => {
    const p = {
      codes: codes.join(','),
      from,
      to,
      maxPoints,
      mode,
      validOnly: validOnly ? '1' : undefined,
    }
    if (filters.length) {
      p.filters = filters
        .filter((f) => f.code)
        .map((f) => `${f.code}:${f.min ?? ''}:${f.max ?? ''}`)
        .join(',')
    }
    return req('/api/series', p)
  },

  frame: ({ index, time }) => req('/api/frame', { index, time }),

  // 删除库中原始帧（不可撤销）
  deleteFrame: (index) =>
    fetch(BASE + `/api/frame/delete?index=${index}`, {
      method: 'POST',
    }).then(async (res) => {
      const text = await res.text()
      let data
      try {
        data = text ? JSON.parse(text) : null
      } catch {
        throw new Error(`响应不是 JSON：${text.slice(0, 200)}`)
      }
      if (!res.ok) throw new Error(data?.error || `删除失败 (${res.status})`)
      return data
    }),

  table: ({ codes, from, to, limit = 100, offset = 0 }) =>
    req('/api/table', { codes: codes.join(','), from, to, limit, offset }),

  // 单帧导出 CSV
  exportFrameCSV: ({ index, time }) => download('/api/export/frame.csv', { index, time }),

  // 曲线导出 Excel：Sheet1 解析数据 + Sheet2 原始帧
  exportSeriesXLSX: ({ codes, from, to, maxPoints, mode, validOnly, filters = [] }) => {
    const p = {
      codes: Array.isArray(codes) ? codes.join(',') : codes,
      from,
      to,
      maxPoints,
      mode,
      validOnly: validOnly ? '1' : undefined,
    }
    if (filters.length) {
      p.filters = filters
        .filter((f) => f.code)
        .map((f) => `${f.code}:${f.min ?? ''}:${f.max ?? ''}`)
        .join(',')
    }
    return download('/api/export/series.xlsx', p)
  },
}

// download 用隐藏链接触发下载，避免整页跳走。
//
// 过滤条件与 req() 一致：只丢掉 undefined / null / 空串。
// 不能把 0 也过滤掉——index=0 是合法的第 0 帧，
// 之前多一个 v !== 0 会让「导出第 0 帧」发成无参请求、后端回 400。
function download(pathname, params) {
  const url = new URL(BASE + pathname, window.location.origin)
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      if (v !== undefined && v !== null && v !== '') url.searchParams.set(k, v)
    }
  }
  const a = document.createElement('a')
  a.href = url.toString()
  a.rel = 'noopener'
  a.style.display = 'none'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  return url.toString()
}

// ---- 时间工具 ----

export function msToLocalInput(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n) => String(n).padStart(2, '0')
  return (
    `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}` +
    `T${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
  )
}

export function localInputToMs(v) {
  if (!v) return undefined
  // datetime-local 是 'YYYY-MM-DDTHH:mm:ss'，空格分隔的写法 Safari 不认，
  // 统一换成 T 再交给 Date
  const norm = v.includes('T') ? v : v.replace(' ', 'T')
  const ms = new Date(norm).getTime()
  return Number.isFinite(ms) ? ms : undefined
}

export function formatMs(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n, w = 2) => String(n).padStart(w, '0')
  return (
    `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ` +
    `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
  )
}

// 参数分组：优先用后端从 分组.xlsx 读到的 p.group，按 groupOrder 排序。
// 没有 group 字段时（老后端）回退到按名称前缀推断，保证兼容。
export function groupParams(params, groupOrder = []) {
  const groups = new Map()
  for (const p of params) {
    let key = (p.group || '').trim()
    if (!key) {
      const n = p.name || ''
      if (/^单体电压/.test(n)) key = '单体电压'
      else if (/温度/.test(n)) key = '温度'
      else if (/^预留/.test(n)) key = '预留'
      else if (/^电流基准|^充电|^放电|充放电/.test(n)) key = '充放电'
      else if (/状态|标识|标志/.test(n)) key = '状态量'
      else if (/电压/.test(n)) key = '电压'
      else if (/电流/.test(n)) key = '电流'
      else key = '其他'
    }
    groups.set(key, groups.get(key) || [])
    groups.get(key).push(p)
  }
  // 顺序：优先 groupOrder，未列出的组排最后（保持插入顺序）
  const order = groupOrder && groupOrder.length
    ? groupOrder
    : ['单体电压', '电压', '电流', '充放电', '状态量', '温度', '其他', '预留']
  return [...groups.entries()].sort((a, b) => {
    const ia = order.indexOf(a[0])
    const ib = order.indexOf(b[0])
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib)
  })
}
