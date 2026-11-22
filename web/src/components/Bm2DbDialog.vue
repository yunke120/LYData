<script setup>
import { ref } from 'vue'
import { api, formatMs } from '../api.js'

const emit = defineEmits(['close', 'done'])

const dragging = ref(false)
const file = ref(null)          // { name, size, path } —— path 由上传接口返回
const uploading = ref(false)
const converting = ref(false)
const progress = ref(0)         // 0..100
const stage = ref('')           // 当前阶段文字
const err = ref('')
const result = ref(null)

function pickFile(e) {
  const f = e.target.files?.[0]
  if (f) acceptFile(f)
  e.target.value = ''
}

function onDrop(e) {
  dragging.value = false
  const f = e.dataTransfer?.files?.[0]
  if (f) acceptFile(f)
}

async function acceptFile(f) {
  err.value = ''
  result.value = null
  if (!f.name.toLowerCase().endsWith('.bm')) {
    err.value = '请选择 .bm 文件'
    return
  }
  file.value = { name: f.name, size: f.size, path: '' }
  // 先上传到后端 db 目录
  uploading.value = true
  progress.value = 5
  stage.value = '正在上传文件…'
  try {
    const fd = new FormData()
    fd.append('file', f)
    const r = await api.uploadBm(fd, (p) => {
      progress.value = Math.round(5 + p * 25) // 上传占 5%~30%
    })
    file.value.path = r.path
    file.value.name = r.name
    progress.value = 30
    stage.value = '上传完成，等待转换'
  } catch (e) {
    err.value = `上传失败：${e.message}`
  } finally {
    uploading.value = false
  }
}

async function startConvert() {
  if (!file.value?.path || converting.value) return
  converting.value = true
  err.value = ''
  progress.value = 32
  stage.value = '正在转换并重建索引…'
  // 用一个平滑增长模拟进度（转换在后端一次性完成），完成后置 100
  const timer = setInterval(() => {
    if (progress.value < 95) progress.value += 2
  }, 120)
  try {
    const r = await api.bm2db({ src: file.value.path, switchTo: true })
    clearInterval(timer)
    progress.value = 100
    stage.value = '完成'
    result.value = r.result || r
    emit('done')
  } catch (e) {
    clearInterval(timer)
    err.value = `转换失败：${e.message}`
    stage.value = '失败'
  } finally {
    converting.value = false
  }
}

function fmtSize(n) {
  if (!n && n !== 0) return ''
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}
</script>

<template>
  <div class="overlay" @click.self="!converting && emit('close')">
    <div class="modal">
      <header>
        <strong>bm2db · 转换采集文件</strong>
        <button class="x" :disabled="converting" @click="emit('close')">×</button>
      </header>

      <div class="body">
        <div
          class="dropzone"
          :class="{ dragging, has: !!file }"
          @dragover.prevent="dragging = true"
          @dragleave.prevent="dragging = false"
          @drop.prevent="onDrop"
        >
          <input ref="fileInput" type="file" accept=".bm" style="display:none" @change="pickFile" />
          <template v-if="!file">
            <div class="dz-icon">⇩</div>
            <div class="dz-title">拖入 .bm 文件，或</div>
            <button class="btn ghost" @click="$refs.fileInput.click()">选择文件</button>
          </template>
          <template v-else>
            <div class="dz-file">
              <span class="fname">{{ file.name }}</span>
              <span class="fsize">{{ fmtSize(file.size) }}</span>
            </div>
            <div class="dz-sub">{{ file.path || '等待上传…' }}</div>
            <button class="btn ghost small" :disabled="uploading || converting" @click="$refs.fileInput.click()">
              更换文件
            </button>
          </template>
        </div>

        <div v-if="err" class="err">{{ err }}</div>

        <div class="progress-block" v-if="file">
          <div class="bar"><div class="fill" :style="{ width: progress + '%' }"></div></div>
          <div class="ptext">{{ stage }} <span>{{ progress }}%</span></div>
        </div>

        <div v-if="result" class="result">
          <div><i>记录</i><b>{{ result.records }}</b></div>
          <div><i>帧</i><b>{{ result.frames }}</b></div>
          <div><i>用时</i><b>{{ result.elapsed }}</b></div>
          <div class="full"><i>输出</i><b>{{ result.output }}</b></div>
          <div class="full"><i>时间</i><b>{{ result.startTime }} → {{ result.endTime }}</b></div>
        </div>
      </div>

      <footer>
        <span class="hint">转换后自动切换到新数据库，原始数据保存到 BM_Raw 表</span>
        <div class="spacer"></div>
        <button class="btn ghost" :disabled="converting" @click="emit('close')">关闭</button>
        <button class="btn primary" :disabled="!file?.path || uploading || converting" @click="startConvert">
          {{ converting ? '转换中…' : uploading ? '上传中…' : '开始转换' }}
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
header {
  display: flex; align-items: center; gap: 10px; padding: 12px 16px;
  border-bottom: 1px solid var(--line-soft);
}
header strong { font-size: 14px; }
.x { margin-left: auto; background: none; border: none; font-size: 20px; line-height: 1; cursor: pointer; color: var(--text-mute); }
.x:disabled { opacity: .4; cursor: default; }
.body { padding: 16px; display: flex; flex-direction: column; gap: 12px; }
.dropzone {
  border: 2px dashed var(--line); border-radius: 10px; padding: 28px 16px;
  text-align: center; display: flex; flex-direction: column; align-items: center; gap: 10px;
  transition: border-color .15s, background .15s;
}
.dropzone.dragging { border-color: var(--accent); background: var(--accent-soft, rgba(37,99,235,.06)); }
.dropzone.has { border-style: solid; }
.dz-icon { font-size: 34px; color: var(--accent); }
.dz-title { color: var(--text-dim); font-size: 13px; }
.dz-file { display: flex; gap: 10px; align-items: baseline; }
.fname { font-weight: 600; }
.fsize { color: var(--text-mute); font-size: 12px; }
.dz-sub { color: var(--text-mute); font-size: 11px; word-break: break-all; max-width: 100%; }
.btn.small { padding: 4px 10px; font-size: 12px; }
.err { color: #b91c1c; background: var(--danger-soft); padding: 8px 10px; border-radius: 6px; font-size: 12px; }
.progress-block { display: flex; flex-direction: column; gap: 5px; }
.bar { height: 8px; background: var(--line-soft); border-radius: 5px; overflow: hidden; }
.fill { height: 100%; background: linear-gradient(90deg,#2563eb,#3b82f6); transition: width .15s; }
.ptext { font-size: 11px; color: var(--text-mute); display: flex; justify-content: space-between; }
.result {
  border: 1px solid var(--line-soft); border-radius: 8px; padding: 10px 12px;
  display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; font-size: 12px;
}
.result > div { display: flex; flex-direction: column; gap: 2px; }
.result i { font-style: normal; color: var(--text-mute); font-size: 11px; }
.result b { font-variant-numeric: tabular-nums; }
.result .full { grid-column: 1 / -1; word-break: break-all; }
footer {
  display: flex; align-items: center; gap: 8px; padding: 10px 16px;
  border-top: 1px solid var(--line-soft);
}
.hint { color: var(--text-mute); font-size: 11px; }
.spacer { flex: 1; }
</style>
