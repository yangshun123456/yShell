<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { Braces, Search } from 'lucide-vue-next'

const props = defineProps({
  groups: { type: Array, default: () => [] },
  label: { type: String, default: '插入变量' }
})

const emit = defineEmits(['select'])

const open = ref(false)
const filter = ref('')
const rootEl = ref(null)

const filteredGroups = computed(() => {
  const q = filter.value.trim().toLowerCase()
  if (!q) return props.groups
  return props.groups
    .map(group => ({
      ...group,
      fields: group.fields.filter(
        f =>
          f.label.toLowerCase().includes(q) ||
          f.key.toLowerCase().includes(q) ||
          group.title.toLowerCase().includes(q)
      )
    }))
    .filter(group => group.fields.length > 0)
})

function toggle() {
  open.value = !open.value
  if (open.value) filter.value = ''
}

function choose(field) {
  emit('select', field.token, field)
  open.value = false
}

function handleOutsideClick(event) {
  if (!open.value || !rootEl.value) return
  if (!rootEl.value.contains(event.target)) {
    open.value = false
  }
}

onMounted(() => document.addEventListener('mousedown', handleOutsideClick))
onUnmounted(() => document.removeEventListener('mousedown', handleOutsideClick))
</script>

<template>
  <div ref="rootEl" class="wf-var-picker">
    <button type="button" class="wf-var-trigger" @click="toggle">
      <Braces :size="13" />
      <span>{{ label }}</span>
    </button>
    <div v-if="open" class="wf-var-popover" @mousedown.stop>
      <div class="wf-var-search">
        <Search :size="13" />
        <input v-model="filter" placeholder="搜索变量名或节点" autofocus />
      </div>
      <div class="wf-var-list">
        <p v-if="!filteredGroups.length" class="wf-var-empty">没有可用的上游变量</p>
        <div v-for="group in filteredGroups" :key="group.id" class="wf-var-group">
          <div class="wf-var-group-title">
            <i :style="{ background: group.color }"></i>
            <span>{{ group.title }}</span>
            <small>{{ group.id }}</small>
          </div>
          <button
            v-for="field in group.fields"
            :key="field.token"
            type="button"
            class="wf-var-item"
            @click="choose(field)"
          >
            <span>{{ field.label }}</span>
            <code>{{ field.token }}</code>
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
