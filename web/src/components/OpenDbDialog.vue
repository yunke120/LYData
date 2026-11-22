<script setup>
import { onMounted, ref } from 'vue'
import { api } from '../api.js'

const emit = defineEmits(['close', 'open'])

const loading = ref(true)
const opening = ref(false)
const files = ref([])
const current = ref('')
const err = ref('')
const selected = ref('')
const pickerInput = ref(null)

async function load() {
  loading.value = true
  err.value = ''
  try {
    const r = await api.dbList()
    files.value = r.files || []
    const cur = files.value.find((f) => f.current)
    current.value = cur?.path || ''
    if (!selected.value) selected.value = current.value || files.value[0]?.path || ''
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(load)

function chooseLocal(e) {
  const f = e.target.files?.[0]
  if (f) selected.value = f.path || f.name
  e.target.value = ''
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
        <strong>打开数据库</strong>
        <button class="x" :disabled="opening" @click="emit('close')">×</button>
      </header>
      <div class="body">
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
            <input ref="pickerInput" type="file" accept=".db,.sqlite,.db3" style="display:none" @change="chooseLocal" />
            <button class="btn ghost small" @click="$refs.pickerInput.click()">选择其它路径的 .db…</button>
            <input class="path" v-model="selected" placeholder="或粘贴数据库完整路径" />
          </div>
          <div v-if="err" class="err">{{ err }}</div>
        </template>
      </div>
      <footer>
        <span class="hint">切换后会重建索引并刷新页面数据</span>
        <div class="spacer"></div>
        <button class="btn ghost" :disabled="opening" @click="emit('close')">取消</button>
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
  width: min(560px, 94vw); background: var(--bg-soft); border: 1px solid var(--line);
  border-radius: 10px; display: flex; flex-direction: column; box-shadow: var(--shadow);
}
header { display: flex; align-items: center; padding: 12px 16px; border-bottom: 1px solid var(--line-soft); }
header strong { font-size: 14px; }
.x { margin-left: auto; background: none; border: none; font-size: 20px; line-height: 1; cursor: pointer; color: var(--text-mute); }
.body { padding: 12px 16px; min-height: 200px; }
.center { color: var(--text-mute); padding: 40px 0; text-align: center; }
.list { display: flex; flex-direction: column; gap: 4px; max-height: 300px; overflow: auto; }
.row {
  display: flex; align-items: center; gap: 8px; padding: 8px 10px;
  border: 1px solid var(--line-soft); border-radius: 6px; cursor: pointer; font-size: 12px;
}
.row:hover { background: var(--bg-elev); }
.row.sel { border-color: var(--accent); background: var(--accent-soft, rgba(37,99,235,.06)); }
.dot { width: 7px; height: 7px; border-radius: 50%; background: var(--line); flex: none; }
.dot.on { background: var(--ok, #16a34a); }
.name { font-weight: 500; word-break: break-all; }
.tag { font-size: 10px; color: var(--accent); border: 1px solid var(--accent); border-radius: 4px; padding: 0 4px; }
.size { margin-left: auto; color: var(--text-mute); white-space: nowrap; }
.empty { color: var(--text-mute); text-align: center; padding: 30px 0; font-size: 12px; }
.local { display: flex; gap: 8px; align-items: center; margin-top: 12px; }
.btn.small { padding: 4px 10px; font-size: 12px; white-space: nowrap; }
.path { flex: 1; min-width: 0; }
.err { color: #b91c1c; background: var(--danger-soft); padding: 8px 10px; border-radius: 6px; font-size: 12px; margin-top: 10px; }
footer { display: flex; align-items: center; gap: 8px; padding: 10px 16px; border-top: 1px solid var(--line-soft); }
.hint { color: var(--text-mute); font-size: 11px; }
.spacer { flex: 1; }
</style>
