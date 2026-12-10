import { computed, nextTick, ref, watch, type Ref } from 'vue'
import type { ProjectInfo } from '../types'
import {
  applyMentionReplacement,
  detectMentionTrigger,
  filterMentionFiles,
  filterMentionProjects,
  type MentionTrigger,
} from '../utils/mentionSearch'

export type MentionItem =
  | { kind: 'project'; id: string; name: string; favorite?: boolean }
  | { kind: 'file'; path: string }

export interface UseMentionPickerOptions {
  textareaRef: Ref<HTMLTextAreaElement | null>
  text: Ref<string>
  enabled: Ref<boolean>
  projects: Ref<ProjectInfo[]>
  excludeProjectId: Ref<string>
  fileSourceKey: Ref<string>
  fetchFiles: () => Promise<string[]>
}

export function useMentionPicker(options: UseMentionPickerOptions) {
  const trigger = ref<MentionTrigger | null>(null)
  const activeIndex = ref(0)
  const loadingFiles = ref(false)

  const cachedKey = ref('')
  const cachedFiles = ref<string[]>([])
  let fetchSeq = 0

  const isOpen = computed(() => options.enabled.value && trigger.value !== null)

  const items = computed<MentionItem[]>(() => {
    const t = trigger.value
    if (!options.enabled.value || !t) return []
    if (t.kind === 'project') {
      return filterMentionProjects(options.projects.value, options.excludeProjectId.value, t.query).map((p) => ({
        kind: 'project',
        id: p.id,
        name: p.name || p.id,
        favorite: p.favorite,
      }))
    }
    return filterMentionFiles(cachedFiles.value, t.query).map((path) => ({
      kind: 'file',
      path,
    }))
  })

  watch(items, (next) => {
    if (next.length === 0) {
      activeIndex.value = 0
    } else if (activeIndex.value >= next.length) {
      activeIndex.value = next.length - 1
    }
  })

  watch(options.enabled, (enabled) => {
    if (!enabled) {
      close()
    }
  })

  watch(options.fileSourceKey, (newKey) => {
    if (newKey !== cachedKey.value) {
      cachedKey.value = ''
      cachedFiles.value = []
      fetchSeq++
      loadingFiles.value = false
    }
  })

  async function ensureFilesLoaded() {
    const key = options.fileSourceKey.value
    if (!key) return
    if (cachedKey.value === key) return

    const seq = ++fetchSeq
    loadingFiles.value = true
    try {
      const files = await options.fetchFiles()
      if (seq === fetchSeq && options.fileSourceKey.value === key) {
        cachedFiles.value = files
        cachedKey.value = key
      }
    } catch {
      if (seq === fetchSeq) {
        cachedFiles.value = []
      }
    } finally {
      if (seq === fetchSeq) {
        loadingFiles.value = false
      }
    }
  }

  function syncTrigger() {
    if (!options.enabled.value) {
      trigger.value = null
      return
    }
    const el = options.textareaRef.value
    if (!el) {
      trigger.value = null
      return
    }
    const caret = el.selectionStart ?? options.text.value.length
    const next = detectMentionTrigger(options.text.value, caret)
    const prevKind = trigger.value?.kind
    trigger.value = next
    if (next) {
      if (prevKind !== next.kind) {
        activeIndex.value = 0
      }
      if (next.kind === 'file') {
        void ensureFilesLoaded()
      }
    }
  }

  function close() {
    trigger.value = null
    activeIndex.value = 0
  }

  function selectItem(item: MentionItem) {
    const t = trigger.value
    if (!t) return
    const insertion = item.kind === 'project' ? item.id : item.path
    const result = applyMentionReplacement(options.text.value, t, insertion)
    options.text.value = result.text
    close()

    void nextTick(() => {
      const el = options.textareaRef.value
      if (el) {
        el.focus()
        el.setSelectionRange(result.caretPos, result.caretPos)
      }
    })
  }

  function selectIndex(idx: number) {
    const item = items.value[idx]
    if (item) {
      selectItem(item)
    }
  }

  function handleKeydown(e: KeyboardEvent): boolean {
    if (!isOpen.value) return false

    if (e.key === 'Escape') {
      e.preventDefault()
      close()
      return true
    }

    const list = items.value
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      if (list.length > 0) {
        activeIndex.value = (activeIndex.value + 1) % list.length
      }
      return true
    }

    if (e.key === 'ArrowUp') {
      e.preventDefault()
      if (list.length > 0) {
        activeIndex.value = (activeIndex.value - 1 + list.length) % list.length
      }
      return true
    }

    if (e.key === 'Enter' || e.key === 'Tab') {
      if (list.length > 0) {
        e.preventDefault()
        selectIndex(activeIndex.value)
        return true
      }
    }

    return false
  }

  function onBlur() {
    close()
  }

  return {
    isOpen,
    trigger,
    items,
    activeIndex,
    loadingFiles,
    syncTrigger,
    handleKeydown,
    selectItem,
    selectIndex,
    onBlur,
    close,
  }
}
