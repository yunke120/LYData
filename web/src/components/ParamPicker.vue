<script setup>
import { computed, ref } from 'vue'

const props = defineProps({
  groups: { type: Array, default: () => [] },
  selected: { type: Array, default: () => [] },
  paramMap: { type: Map, default: () => new Map() },
})
const emit = defineEmits(['toggle', 'clear'])

const query = ref('')
const expanded = ref(new Set(['单体电压']))

function toggleGroup(name) {
  const s = new Set(expanded.value)
  if (s.has(name)) s.delete(name)
  else s.add(name)
  expanded.value = s
}

const filtered = computed(() => {
  const q = query.value.trim().toUpperCase()
  if (!q) return props.groups
  return props.groups
    .map(([name, list]) => [
      name,
      list.filter(
        (p) =>
          p.code.toUpperCase().includes(q) ||
          (p.name || '').includes(query.value.trim()),
      ),
    ])
    .filter(([, list]) => list.length > 0)
})

const isExpanded = (name) => (query.value.trim() ? true : expanded.value.has(name))

function nameOf(code) {
  return props.paramMap.get(code)?.name || code
}
</script>

<template>
  <div class="picker">
    <div class="head">
      <div class="search">
        <svg viewBox="0 0 16 16" class="icon" aria-hidden="true">
          <circle cx="7" cy="7" r="4.5" fill="none" stroke="currentColor" stroke-width="1.6" />
          <path d="M10.5 10.5 L14 14" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
        </svg>
        <input v-model="query" type="search" placeholder="搜索代号或名称，如 ZDN118 / 单体电压" />
      </div>
    </div>

    <div class="chosen" v-if="selected.length">
      <div class="chosen-head">
        <span>已选 <b>{{ selected.length }}</b> / 8</span>
        <button class="btn ghost tiny" @click="emit('clear')">清空</button>
      </div>
      <div class="tags">
        <span
          v-for="code in selected"
          :key="code"
          class="tag"
          :title="nameOf(code)"
          @click="emit('toggle', code)"
        >
          {{ code }}
          <i>×</i>
        </span>
      </div>
    </div>

    <div class="list">
      <div v-for="[gname, list] in filtered" :key="gname" class="group">
        <div class="group-head" @click="toggleGroup(gname)">
          <span class="caret" :class="{ open: isExpanded(gname) }">▸</span>
          <span class="gname">{{ gname }}</span>
          <span class="count">{{ list.length }}</span>
        </div>
        <div v-show="isExpanded(gname)" class="items">
          <label
            v-for="p in list"
            :key="p.code"
            class="item"
            :class="{ on: props.selected.includes(p.code) }"
          >
            <input
              type="checkbox"
              :checked="props.selected.includes(p.code)"
              @change="emit('toggle', p.code)"
            />
            <span class="code">{{ p.code }}</span>
            <span class="pname" :title="p.name">{{ p.name }}</span>
            <span class="unit" v-if="p.unit">{{ p.unit }}</span>
          </label>
        </div>
      </div>
      <div v-if="!filtered.length" class="empty">没有匹配的参数</div>
    </div>
  </div>
</template>

<style scoped>
.picker {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}
.head {
  padding: 10px;
  border-bottom: 1px solid var(--line-soft);
  flex: none;
  background: var(--bg-soft);
}
.search {
  position: relative;
}
.search .icon {
  position: absolute;
  left: 8px;
  top: 50%;
  transform: translateY(-50%);
  width: 13px;
  height: 13px;
  color: var(--text-mute);
  pointer-events: none;
}
.search input {
  width: 100%;
  padding-left: 26px;
}
.chosen {
  border-bottom: 1px solid var(--line-soft);
  padding: 8px 10px;
  flex: none;
  background: var(--bg-elev);
}
.chosen-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 11px;
  color: var(--text-mute);
  margin-bottom: 6px;
}
.chosen-head b {
  color: var(--accent);
  font-weight: 600;
}
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}
.tag {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  background: var(--accent-soft);
  border: 1px solid var(--accent-line);
  color: var(--accent);
  border-radius: 5px;
  padding: 1px 6px;
  font-size: 11px;
  cursor: pointer;
  font-variant-numeric: tabular-nums;
  font-weight: 500;
}
.tag:hover {
  background: var(--danger-soft);
  border-color: var(--danger-line);
  color: var(--danger);
}
.tag i {
  font-style: normal;
  opacity: 0.7;
}
.list {
  flex: 1;
  overflow: auto;
  min-height: 0;
  padding: 4px 0 20px;
}
.group-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  cursor: pointer;
  user-select: none;
  color: var(--text-dim);
  font-size: 12px;
  font-weight: 500;
  position: sticky;
  top: 0;
  background: var(--bg-soft);
  z-index: 1;
}
.group-head:hover {
  color: var(--text);
  background: var(--bg-hover);
}
.caret {
  display: inline-block;
  transition: transform 0.12s;
  font-size: 9px;
  color: var(--text-mute);
}
.caret.open {
  transform: rotate(90deg);
}
.gname {
  flex: 1;
}
.count {
  font-size: 10px;
  color: var(--text-mute);
  background: var(--bg-elev);
  border: 1px solid var(--line-soft);
  border-radius: 8px;
  padding: 0 6px;
  font-variant-numeric: tabular-nums;
}
.item {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 3px 10px 3px 24px;
  cursor: pointer;
  font-size: 12px;
  border-left: 2px solid transparent;
}
.item:hover {
  background: var(--bg-hover);
}
.item.on {
  background: var(--accent-soft);
  border-left-color: var(--accent);
}
.item input {
  margin: 0;
  cursor: pointer;
}
.code {
  font-variant-numeric: tabular-nums;
  color: var(--text-mute);
  width: 56px;
  flex: none;
  font-size: 11px;
}
.item.on .code {
  color: var(--accent);
  font-weight: 500;
}
.pname {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-dim);
}
.item.on .pname {
  color: var(--text);
}
.unit {
  font-size: 10px;
  color: var(--text-mute);
  flex: none;
}
.empty {
  padding: 24px;
  text-align: center;
  color: var(--text-mute);
  font-size: 12px;
}
.tiny {
  padding: 1px 7px;
  font-size: 11px;
}
</style>
