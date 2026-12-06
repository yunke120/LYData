<script setup>
import { onMounted, ref } from 'vue'
import { api } from '../api.js'

const emit = defineEmits(['close', 'open'])

const loading = ref(true)
const opening = ref(false)
const files = ref([])
const selected = ref('')
const err = ref('')

// 目录浏览状态
const browsing = ref(false)
const browseDir = ref('')
const browseParent = ref('')
const browseEntries = ref([])
const browseLoading = ref(false)

async function load() {
  loading.value = true
  err.value = ''
  try {
    const r = await api.dbList()
    files.value = r.files || []
    const cur = files.value.find((f) => f.current)
    if (!selected.value) selected.value = cur?.path || files.value[0]?.path || ''
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(load)

async function browse(path = '') {
  browseLoading.value = true
  err.value = ''
  try {
    const r = await api.fsBrowse(path)
    browseDir.value = r.dir || ''
    browseParent.value = r.parent || ''
    browseEntries.value = r.entries || []
    browsing.value = true
  } catch (e) {
    err.value = e.message
  } finally {
    browseLoading.value = false
  }
}

function chooseDb(entry) {
  if (entry.isDir) {
    browse(entry.path)
  } else {
    // 选中文件：selected 直接是后端返回的绝对路径
    selected.value = entry.path
    browsing.value = false
  }
}

async function open() {
  if (!selected.value || opening.value) return
  opening.value = true
  err.value = ''
  try {
    await emit('open', selected.value)
    emit('close')
  } catch (e) {
    err.value = e.message
  } finally {
    opening.value = false
  }
}

function fmtSize(n) {
  if (!n) return ''
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}
</script>

<template>
  <div class="overlay" @click.self="!opening && emit('close')">
    <div class="modal">
      <header>
        <strong>{{ browsing ? '浏览数据库文件' : '打开数据库' }}</strong>
        <button class="x" :disabled="opening" @click="emit('close')">×</button>
      </header>
      <div class="body">
        <!-- 目录浏览模式 -->
        <template v-if="browsing">
          <div class="crumb">
            <button class="btn ghost small" @click="browse(browseParent)" :disabled="!browseParent || browseLoading">↑ 上级</button>
            <span class="pathnow" :title="browseDir">{{ browseDir || '此电脑' }}</span>
          </div>
          <div class="list browse">
            <div
              v-for="e in browseEntries" :key="e.path"
              class="row" :class="{ sel: !e.isDir && selected === e.path }"
              @click="chooseDb(e)"
            >
              <span class="ico">{{ e.isDir ? '📁' : '🗄' }}</span>
              <span class="name" :title="e.path">{{ e.name }}</span>
              <span class="size" v-if="!e.isDir">{{ fmtSize(e.size) }}</span>
            </div>
            <div v-if="!browseEntries.length" class="empty">此目录没有子目录或 .db 文件</div>
          </div>
          <div v-if="browseLoading" class="center small-tip">正在读取目录…</div>
        </template>

        <!-- 快捷列表模式 -->
        <template v-else>
          <div v-if="loading" class="center">正在扫描数据库文件…</div>
          <template v-else>
            <div class="list">
              <div
                v-for="f in files" :key="f.path"
                class="row" :class="{ sel: selected === f.path }"
                @click="selected = f.path"
              >
                <span class="dot" :class="{ on: f.current }"></span>
                <span class="name">{{ f.name }}</span>
                <span class="tag" v-if="f.current">当前</span>
                <span class="size">{{ fmtSize(f.size) }}</span>
              </div>
              <div v-if="!files.length" class="empty">数据源目录下没有 .db 文件</div>
            </div>
            <div class="local">
              <button class="btn ghost small" @click="browse()">浏览其它文件夹…</button>
            </div>
          </template>
        </template>

        <!-- 选中的绝对路径：始终可见 -->
        <label class="fld">
          <span>数据库绝对路径</span>
          <input class="path" v-model="selected" placeholder="浏览选择，或粘贴完整路径" />
        </label>
        <div v-if="selected" class="chosen" :title="selected">{{ selected }}</div>
        <div v-if="err" class="err">{{ err }}</div>
      </div>
      <footer>
        <span class="hint">切换后会重建索引并刷新页面数据</span>
        <div class="spacer"></div>
        <button class="btn ghost" :disabled="opening" @click="browsing ? (browsing = false) : emit('close')">
          {{ browsing ? '返回' : '取消' }}
        </button>
        <button class="btn primary" :disabled="!selected || opening" @click="open">
          {{ opening ? '打开中…' : '打开' }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.overlay {
  position: fixed; inset: 0; background: rgba(15,23,42,0.28);
  backdrop-filter: blur(1.5px); display: grid; place-items: center; z-index: 60;
}
.modal {
  width: min(600px, 94vw); background: var(--bg-soft); border: 1px solid var(--line);
  border-radius: 10px; display: flex; flex-direction: column; box-shadow: var(--shadow);
}
header { display: flex; align-items: center; padding: 12px 16px; border-bottom: 1px solid var(--line-soft); }
header strong { font-size: 14px; }
.x { margin-left: auto; background: none; border: none; font-size: 20px; line-height: 1; cursor: pointer; color: var(--text-mute); }
.body { padding: 12px 16px; min-height: 200px; display: flex; flex-direction: column; gap: 10px; }
.center { color: var(--text-mute); padding: 40px 0; text-align: center; }
.small-tip { padding: 8px 0; }
.list { display: flex; flex-direction: column; gap: 4px; max-height: 260px; overflow: auto; }
.list.browse { max-height: 300px; }
.row {
  display: flex; align-items: center; gap: 8px; padding: 7px 10px;
  border: 1px solid var(--line-soft); border-radius: 6px; cursor: pointer; font-size: 12px;
}
.row:hover { background: var(--bg-elev); }
.row.sel { border-color: var(--accent); background: var(--accent-soft, rgba(37,99,235,.06)); }
.ico { flex: none; }
.dot { width: 7px; height: 7px; border-radius: 50%; background: var(--line); flex: none; }
.dot.on { background: var(--ok, #16a34a); }
.name { font-weight: 500; word-break: break-all; }
.tag { font-size: 10px; color: var(--accent); border: 1px solid var(--accent); border-radius: 4px; padding: 0 4px; }
.size { margin-left: auto; color: var(--text-mute); white-space: nowrap; }
.empty { color: var(--text-mute); text-align: center; padding: 30px 0; font-size: 12px; }
.crumb { display: flex; align-items: center; gap: 8px; }
.pathnow { font-size: 11px; color: var(--text-dim); word-break: break-all; flex: 1; }
.local { display: flex; gap: 8px; align-items: center; }
.btn.small { padding: 4px 10px; font-size: 12px; white-space: nowrap; }
.fld { display: flex; flex-direction: column; gap: 5px; font-size: 12px; }
.fld span { color: var(--text-dim); }
.path { flex: 1; min-width: 0; font-variant-numeric: tabular-nums; }
.chosen { font-size: 11px; color: var(--accent); word-break: break-all; background: var(--bg-elev); padding: 6px 8px; border-radius: 5px; }
.err { color: #b91c1c; background: var(--danger-soft); padding: 8px 10px; border-radius: 6px; font-size: 12px; }
footer { display: flex; align-items: center; gap: 8px; padding: 10px 16px; border-top: 1px solid var(--line-soft); }
.hint { color: var(--text-mute); font-size: 11px; }
.spacer { flex: 1; }
</style>
