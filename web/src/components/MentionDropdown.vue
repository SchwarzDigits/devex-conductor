<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import type { MentionItem } from '../composables/useMentionPicker'
import type { MentionKind } from '../utils/mentionSearch'

const props = withDefaults(
  defineProps<{
    open: boolean
    kind: MentionKind | null
    items: MentionItem[]
    activeIndex: number
    loading?: boolean
    placement?: 'top' | 'bottom'
  }>(),
  {
    loading: false,
    placement: 'bottom',
  },
)

const emit = defineEmits<{
  (e: 'select', item: MentionItem): void
}>()

const listRef = ref<HTMLElement | null>(null)

watch(
  () => [props.open, props.activeIndex] as const,
  async ([isOpen, idx]) => {
    if (!isOpen) return
    await nextTick()
    const container = listRef.value
    if (!container) return
    const activeEl = container.querySelector<HTMLElement>(`[data-mention-index="${idx}"]`)
    if (activeEl) {
      activeEl.scrollIntoView({ block: 'nearest' })
    }
  },
)

function splitFilePath(path: string): { base: string; dir: string } {
  const idx = path.lastIndexOf('/')
  if (idx < 0) return { base: path, dir: '' }
  return {
    base: path.slice(idx + 1),
    dir: path.slice(0, idx),
  }
}
</script>

<template>
  <div
    v-if="open"
    class="mention-dropdown"
    :class="[placement === 'top' ? 'is-top' : 'is-bottom']"
    role="listbox"
  >
    <div class="mention-header">
      <span>{{ kind === 'project' ? 'Workspace Projects (#)' : 'Project Files (@)' }}</span>
      <span v-if="loading" class="mention-loading">Loading...</span>
    </div>

    <div ref="listRef" class="mention-list">
      <div v-if="loading && items.length === 0" class="mention-empty">
        Loading files...
      </div>
      <div v-else-if="items.length === 0" class="mention-empty">
        {{ kind === 'project' ? 'No matching projects' : 'No matching files' }}
      </div>
      <button
        v-for="(item, idx) in items"
        :key="item.kind === 'project' ? `p:${item.id}` : `f:${item.path}`"
        type="button"
        role="option"
        :aria-selected="idx === activeIndex"
        :data-mention-index="idx"
        class="mention-item"
        :class="{ 'is-active': idx === activeIndex }"
        @mousedown.prevent="emit('select', item)"
      >
        <template v-if="item.kind === 'project'">
          <span class="mention-sigil">#</span>
          <span class="mention-main">{{ item.id }}</span>
          <span v-if="item.favorite" class="mention-star" title="Favorite project">★</span>
        </template>
        <template v-else>
          <span class="mention-sigil">@</span>
          <span class="mention-file-parts">
            <span class="mention-main">{{ splitFilePath(item.path).base }}</span>
            <span v-if="splitFilePath(item.path).dir" class="mention-dir">
              {{ splitFilePath(item.path).dir }}
            </span>
          </span>
        </template>
      </button>
    </div>
  </div>
</template>

<style scoped>
.mention-dropdown {
  position: absolute;
  left: 0;
  right: 0;
  z-index: 100;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 8px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.28);
  overflow: hidden;
}

.mention-dropdown.is-bottom {
  top: calc(100% + 4px);
}

.mention-dropdown.is-top {
  bottom: calc(100% + 4px);
}

.mention-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 5px 10px;
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-soft);
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
  background: var(--onyx-color-base-background-tinted);
}

.mention-loading {
  font-weight: 500;
  opacity: 0.8;
}

.mention-list {
  max-height: 220px;
  overflow-y: auto;
  padding: 4px;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.mention-empty {
  padding: 10px 12px;
  font-size: 0.8rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  text-align: center;
}

.mention-item {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--onyx-color-text-icons-neutral-intense);
  font-size: 0.82rem;
  text-align: left;
  cursor: pointer;
}

.mention-item:hover,
.mention-item.is-active {
  background: var(--onyx-color-base-background-tinted);
}

.mention-item.is-active {
  outline: 1px solid var(--onyx-color-component-border-primary);
}

.mention-sigil {
  flex-shrink: 0;
  font-family: var(--onyx-font-family-mono, monospace);
  font-size: 0.78rem;
  color: var(--onyx-color-text-icons-primary-intense);
  opacity: 0.9;
}

.mention-file-parts {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  flex: 1;
}

.mention-main {
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mention-dir {
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: var(--onyx-font-family-mono, monospace);
}

.mention-star {
  margin-left: auto;
  color: var(--onyx-color-text-icons-warning-intense, #f59e0b);
  font-size: 0.8rem;
  flex-shrink: 0;
}
</style>
