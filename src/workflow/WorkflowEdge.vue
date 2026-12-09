<script setup>
import { computed } from 'vue'
import { BaseEdge, EdgeLabelRenderer, getBezierPath } from '@vue-flow/core'
import { X } from 'lucide-vue-next'

defineOptions({ inheritAttrs: false })

const props = defineProps({
  id: { type: String, required: true },
  sourceX: { type: Number, required: true },
  sourceY: { type: Number, required: true },
  targetX: { type: Number, required: true },
  targetY: { type: Number, required: true },
  sourcePosition: { type: String, default: 'right' },
  targetPosition: { type: String, default: 'left' },
  markerEnd: { type: String, default: '' },
  style: { type: Object, default: () => ({}) },
  selected: { type: Boolean, default: false },
  showDelete: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false }
})

const emit = defineEmits(['delete-edge', 'button-enter', 'button-leave'])

const edgePath = computed(() =>
  getBezierPath({
    sourceX: props.sourceX,
    sourceY: props.sourceY,
    sourcePosition: props.sourcePosition,
    targetX: props.targetX,
    targetY: props.targetY,
    targetPosition: props.targetPosition
  })
)
</script>

<template>
  <BaseEdge
    :id="id"
    :path="edgePath[0]"
    :marker-end="markerEnd"
    :style="style"
    :interaction-width="24"
  />
  <EdgeLabelRenderer>
    <div
      v-if="!disabled && (selected || showDelete)"
      class="wf-edge-label nodrag nopan"
      :style="{
        transform: `translate(-50%, -50%) translate(${edgePath[1]}px, ${edgePath[2]}px)`
      }"
      @mouseenter="emit('button-enter', id)"
      @mouseleave="emit('button-leave', id)"
    >
      <button
        type="button"
        class="wf-edge-delete-btn"
        title="删除连线 (Delete)"
        aria-label="删除连线"
        @mousedown.stop
        @click.stop="emit('delete-edge', id)"
      >
        <X :size="12" :stroke-width="2.5" />
      </button>
    </div>
  </EdgeLabelRenderer>
</template>
