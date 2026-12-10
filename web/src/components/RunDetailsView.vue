<script setup lang="ts">
import { ref, watch, onMounted, onUnmounted, computed, nextTick } from 'vue';
import {
  OnyxBadge,
  OnyxButton,
  OnyxHeadline,
  OnyxIcon,
} from 'sit-onyx';
import { iconChevronDown, iconChevronUp, iconTriangleWarning, iconTrash, iconCopy, iconCheck, iconCircleAttention, iconCircleInformation } from '@sit-onyx/icons';
import ConfirmAlertModal from './ConfirmAlertModal.vue';
import MentionDropdown from './MentionDropdown.vue';
import type { RunState, TokenSummary, StepRecord, HarnessEvent, ActiveStepState, ContextFileInfo, StepConfig, ProjectInfo } from '../types';
import { renderMarkdown } from '../utils/markdown';
import { getChatDraft, setChatDraft, clearChatDraft } from '../utils/chatDrafts';
import { useMentionPicker } from '../composables/useMentionPicker';

const props = defineProps<{
  runId: string;
  initialRun?: RunState | null;
  projects?: ProjectInfo[];
  verifyModalOpen?: boolean;
  hasConfigError?: boolean;
  configVersion?: number;
}>();

const emit = defineEmits<{
  (e: 'close'): void;
  (e: 'run-updated'): void;
  (e: 'run-deleted', runId: string): void;
  (e: 'update:verifyModalOpen', open: boolean): void;
  (e: 'edit-project-config', repoDir: string): void;
}>();

const contextFiles = ref<ContextFileInfo[]>([]);

function formatContextSize(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${bytes} B`;
}

interface ChatMessage {
  sender: 'user' | 'assistant' | 'system' | 'workflow';
  text: string;
  time?: string;
  phase?: string;
  isError?: boolean;
  repeatCount?: number;
  telemetryIndex?: number;
}

const phaseLabels: Record<string, string> = {
  spec: 'Specify',
  implement: 'Implement',
  review: 'Review',
  verify: 'Verify',
  coverage: 'Coverage',
  finalize: 'Finalize',
  deliver: 'Finalize',
};

const run = ref<RunState | null>(null);
const activePhasesList = ref<string[]>([]);
const tokenSummary = ref<TokenSummary | null>(null);
const steps = ref<StepRecord[]>([]);
const activeStep = ref<ActiveStepState | null>(null);
const nowMs = ref(Date.now());
let stepTickTimer: number | null = null;
const isLoadingRunDetails = ref(false);
let runRequestSeq = 0;
let activeRunFetchController: AbortController | null = null;
let activeVerifyFetchController: AbortController | null = null;
let lastLoadedVerifyKey = '';
let deferredLoadRaf: number | null = null;
let deferredLoadTimer: number | null = null;
let silentRefreshTimer: number | null = null;
let pendingSseEvents: HarnessEvent[] = [];
let sseFlushRaf: number | null = null;
let sseFlushTimeout: number | null = null;
const chatMessages = ref<ChatMessage[]>([]);
const telemetryEvents = ref<HarnessEvent[]>([]);
const highlightedTelemetryIndex = ref<number | null>(null);
let telemetryHighlightTimer: number | null = null;
const verifyLogs = ref<string>('');
const telemetryLogRef = ref<HTMLElement | null>(null);
const isTelemetryAtBottom = ref(true);
const verifyModalLogRef = ref<HTMLElement | null>(null);
const isVerifyModalAtBottom = ref(true);

const chatInput = ref('');
const chatTextareaRef = ref<HTMLTextAreaElement | null>(null);
let isSyncingDraft = false;
let shouldRestoreChatFocus = false;
const isSendingChat = ref(false);
const isAgentWorking = ref(false);
const isCancelling = ref(false);
const isDeleting = ref(false);
const isCancelDialogOpen = ref(false);
const cancelError = ref('');
const isDeleteDialogOpen = ref(false);
const deleteError = ref('');
const localVerifyModalOpen = ref(false);
const isVerifyModalOpen = computed({
  get: () => (props.verifyModalOpen !== undefined ? props.verifyModalOpen : localVerifyModalOpen.value),
  set: (val: boolean) => {
    localVerifyModalOpen.value = val;
    emit('update:verifyModalOpen', val);
  },
});

const assistantStreamOpen = ref(false);
const chatLogRef = ref<HTMLElement | null>(null);
const visibleMessageIndices = ref<Set<number>>(new Set());
const topHiddenMessages = ref<Set<number>>(new Set());
const minimapViewportRef = ref<HTMLElement | null>(null);
const minimapCanScrollUp = ref(false);
const minimapCanScrollDown = ref(false);
const isChatAtBottom = ref(true);
const copiedMessageIndex = ref<number | null>(null);

let eventSource: EventSource | null = null;
let pollTimer: ReturnType<typeof setInterval> | null = null;
let copyResetTimer: ReturnType<typeof setTimeout> | null = null;
let chatResizeObserver: ResizeObserver | null = null;

const activePhases = computed(() => {
  if (activePhasesList.value.length > 0) {
    return activePhasesList.value;
  }
  if (run.value?.active_phases && run.value.active_phases.length > 0) {
    return run.value.active_phases;
  }
  return ['spec', 'implement', 'review', 'verify'];
});

const canApprove = computed(() =>
  run.value?.status === 'waiting_approval' &&
  run.value?.phase === 'spec' &&
  Boolean(run.value?.plan_path) &&
  !run.value?.spec_refining &&
  !isAgentWorking.value
);

const canChat = computed(() =>
  run.value?.phase === 'spec' &&
  run.value?.status === 'waiting_approval' &&
  run.value?.worktree_exists !== false &&
  !isAgentWorking.value &&
  !isSendingChat.value
);

const canRerunImplement = computed(() =>
  run.value?.status !== 'running' &&
  !isAgentWorking.value &&
  !(run.value?.phase === 'spec' && run.value?.status === 'waiting_approval')
);

const canRefineSpec = computed(() =>
  run.value?.status !== 'running' &&
  !isAgentWorking.value &&
  !(run.value?.phase === 'spec' && run.value?.status === 'waiting_approval')
);

const latestVerifyStep = computed(() => {
  for (let i = steps.value.length - 1; i >= 0; i--) {
    if (steps.value[i].phase === 'verify') {
      return steps.value[i];
    }
  }
  return null;
});

const currentPhaseIndex = computed(() => {
  if (!run.value) return -1;
  return activePhases.value.indexOf(run.value.phase);
});

function cancelPendingRunWork() {
  if (deferredLoadRaf !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(deferredLoadRaf);
    deferredLoadRaf = null;
  }
  if (deferredLoadTimer !== null) {
    clearTimeout(deferredLoadTimer);
    deferredLoadTimer = null;
  }
  if (activeRunFetchController) {
    activeRunFetchController.abort();
    activeRunFetchController = null;
  }
  if (activeVerifyFetchController) {
    activeVerifyFetchController.abort();
    activeVerifyFetchController = null;
  }
  if (silentRefreshTimer !== null) {
    clearTimeout(silentRefreshTimer);
    silentRefreshTimer = null;
  }
  pendingSseEvents = [];
  if (sseFlushRaf !== null && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(sseFlushRaf);
    sseFlushRaf = null;
  }
  if (sseFlushTimeout !== null) {
    clearTimeout(sseFlushTimeout);
    sseFlushTimeout = null;
  }
  cleanupSSE();
}

watch(
  () => props.runId,
  (newId, oldId) => {
    runRequestSeq += 1;
    const scheduledSeq = runRequestSeq;
    cancelPendingRunWork();

    if (oldId && oldId !== newId) {
      setChatDraft(oldId, chatInput.value);
    }
    shouldRestoreChatFocus =
      typeof document !== 'undefined' &&
      chatTextareaRef.value !== null &&
      document.activeElement === chatTextareaRef.value;

    isSyncingDraft = true;
    chatInput.value = newId ? getChatDraft(newId) : '';
    isSyncingDraft = false;
    nextTick(autoResizeChatInput);

    run.value = newId && props.initialRun && props.initialRun.id === newId ? { ...props.initialRun } : null;
    steps.value = [];
    tokenSummary.value = null;
    activePhasesList.value = [];
    highlightedTelemetryIndex.value = null;
    minimapCanScrollUp.value = false;
    minimapCanScrollDown.value = false;
    if (telemetryHighlightTimer !== null) {
      window.clearTimeout(telemetryHighlightTimer);
      telemetryHighlightTimer = null;
    }
    contextFiles.value = [];
    activeStep.value = null;
    chatMessages.value = [];
    telemetryEvents.value = [];
    verifyLogs.value = '';
    lastLoadedVerifyKey = '';
    assistantStreamOpen.value = false;
    isAgentWorking.value = false;
    isChatAtBottom.value = true;
    visibleMessageIndices.value = new Set();
    topHiddenMessages.value = new Set();
    copiedMessageIndex.value = null;
    if (copyResetTimer) {
      clearTimeout(copyResetTimer);
      copyResetTimer = null;
    }
    isCancelDialogOpen.value = false;
    cancelError.value = '';
    isDeleteDialogOpen.value = false;
    deleteError.value = '';

    if (newId) {
      isLoadingRunDetails.value = true;
      const startLoading = () => {
        if (props.runId !== newId || runRequestSeq !== scheduledSeq) return;
        loadRunDetails(newId, scheduledSeq);
        setupSSE(newId, scheduledSeq);
      };
      nextTick(() => {
        if (props.runId !== newId || runRequestSeq !== scheduledSeq) return;
        if (typeof requestAnimationFrame === 'function') {
          deferredLoadRaf = requestAnimationFrame(() => {
            deferredLoadRaf = null;
            startLoading();
          });
        } else {
          deferredLoadTimer = window.setTimeout(() => {
            deferredLoadTimer = null;
            startLoading();
          }, 0);
        }
      });
    } else {
      isLoadingRunDetails.value = false;
    }
  },
  { immediate: true }
);

watch(chatInput, (val) => {
  if (isSyncingDraft || !props.runId) return;
  setChatDraft(props.runId, val);
});

onMounted(() => {
  if (chatInput.value) {
    nextTick(autoResizeChatInput);
  }
  if (typeof ResizeObserver !== 'undefined' && chatLogRef.value) {
    chatResizeObserver = new ResizeObserver(() => {
      updateVisibleMessages();
    });
    chatResizeObserver.observe(chatLogRef.value);
    if (minimapViewportRef.value) {
      chatResizeObserver.observe(minimapViewportRef.value);
    }
  }
  pollTimer = setInterval(() => {
    if (run.value && (run.value.status === 'running' || run.value.status === 'waiting_approval')) {
      loadRunStateSilent();
    }
  }, 3000);
});

watch(minimapViewportRef, (nextEl, prevEl) => {
  if (!chatResizeObserver) return;
  if (prevEl) {
    chatResizeObserver.unobserve(prevEl);
  }
  if (nextEl) {
    chatResizeObserver.observe(nextEl);
    nextTick(updateVisibleMessages);
  }
});

watch(
  () => chatMessages.value.length,
  () => {
    nextTick(updateVisibleMessages);
  },
);

onUnmounted(() => {
  if (telemetryHighlightTimer !== null) {
    window.clearTimeout(telemetryHighlightTimer);
    telemetryHighlightTimer = null;
  }
  cancelPendingRunWork();
  if (chatResizeObserver) {
    chatResizeObserver.disconnect();
    chatResizeObserver = null;
  }
  if (pollTimer) clearInterval(pollTimer);
  if (stepTickTimer) clearInterval(stepTickTimer);
  if (copyResetTimer) clearTimeout(copyResetTimer);
});

function cleanupSSE() {
  if (eventSource) {
    eventSource.close();
    eventSource = null;
  }
}

function scheduleSseFlush() {
  if (sseFlushRaf !== null || sseFlushTimeout !== null) return;
  if (typeof requestAnimationFrame === 'function') {
    sseFlushRaf = requestAnimationFrame(() => {
      sseFlushRaf = null;
      flushSseEvents();
    });
  } else {
    sseFlushTimeout = window.setTimeout(() => {
      sseFlushTimeout = null;
      flushSseEvents();
    }, 0);
  }
}

function enqueueSseEvent(ev: HarnessEvent) {
  pendingSseEvents.push(ev);
  scheduleSseFlush();
}

function flushSseEvents() {
  if (pendingSseEvents.length === 0) return;
  const start = typeof performance !== 'undefined' ? performance.now() : Date.now();
  const frameBudgetMs = 12;
  let chatChanged = false;
  let telemetryChanged = false;

  while (pendingSseEvents.length > 0) {
    const ev = pendingSseEvents.shift()!;
    try {
      if (ev.type === 'text_delta' && ev.text) {
        let mergedText = ev.text;
        while (pendingSseEvents.length > 0 && pendingSseEvents[0].type === 'text_delta' && pendingSseEvents[0].text && (pendingSseEvents[0].phase || '') === (ev.phase || '')) {
          mergedText += pendingSseEvents.shift()!.text!;
        }
        handleStreamEvent({ ...ev, text: mergedText }, { deferScroll: true });
        chatChanged = true;
      } else {
        handleStreamEvent(ev, { deferScroll: true });
        if (ev.type === 'tool_call' || ev.type === 'tool_result') {
          telemetryChanged = true;
        }
        if (ev.type === 'step_started' || ev.type === 'error') {
          chatChanged = true;
        }
      }
    } catch (err) {
      console.error('Failed to handle SSE event:', err, ev);
    }

    const elapsed = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - start;
    if (elapsed >= frameBudgetMs && pendingSseEvents.length > 0) {
      break;
    }
  }

  if (chatChanged) {
    scheduleChatScrollAndVisibility();
  }
  if (telemetryChanged) {
    scheduleTelemetryScroll();
  }
  if (pendingSseEvents.length > 0) {
    scheduleSseFlush();
  }
}

function setupSSE(id: string, expectedSeq: number) {
  cleanupSSE();
  try {
    eventSource = new EventSource(`/api/runs/${encodeURIComponent(id)}/events`);
    eventSource.onopen = () => {
      if (props.runId !== id || runRequestSeq !== expectedSeq) return;
      pendingSseEvents = [];
      chatMessages.value = [];
      telemetryEvents.value = [];
      assistantStreamOpen.value = false;
      visibleMessageIndices.value = new Set();
      topHiddenMessages.value = new Set();
      minimapCanScrollUp.value = false;
      minimapCanScrollDown.value = false;
    };
    eventSource.onmessage = (event) => {
      if (props.runId !== id || runRequestSeq !== expectedSeq) return;
      try {
        const ev: HarnessEvent = JSON.parse(event.data);
        enqueueSseEvent(ev);
      } catch (_) {}
    };
    eventSource.onerror = () => {
      // EventSource automatically retries
    };
  } catch (err) {
    console.error('SSE initialization error:', err);
  }
}

function updateVisibleMessages() {
  const container = chatLogRef.value;
  if (!container) return;
  const containerRect = container.getBoundingClientRect();
  const nextVisible = new Set<number>();
  const nextTopHidden = new Set<number>();
  const bubbles = container.querySelectorAll<HTMLElement>('[data-msg-index]');
  bubbles.forEach((el) => {
    const idx = Number(el.dataset.msgIndex);
    const elRect = el.getBoundingClientRect();
    if (elRect.bottom > containerRect.top + 4 && elRect.top < containerRect.bottom - 4) {
      nextVisible.add(idx);
    }
    if (elRect.top < containerRect.top - 4 && elRect.bottom > containerRect.top + 36) {
      nextTopHidden.add(idx);
    }
  });
  visibleMessageIndices.value = nextVisible;
  topHiddenMessages.value = nextTopHidden;
  syncMinimapScroll();
}

function syncMinimapScroll() {
  const chat = chatLogRef.value;
  const viewport = minimapViewportRef.value;
  if (!chat || !viewport) return;

  const maxMinimapScroll = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
  if (maxMinimapScroll <= 1) {
    viewport.scrollTop = 0;
    minimapCanScrollUp.value = false;
    minimapCanScrollDown.value = false;
    return;
  }

  const maxChatScroll = Math.max(0, chat.scrollHeight - chat.clientHeight);
  if (maxChatScroll <= 1) {
    viewport.scrollTop = 0;
    minimapCanScrollUp.value = false;
    minimapCanScrollDown.value = true;
    return;
  }

  let p = 0;
  if (chat.scrollTop <= 0.5) {
    p = 0;
  } else if (chat.scrollTop >= maxChatScroll - 0.5) {
    p = 1;
  } else {
    const scrollProgress = Math.min(1, Math.max(0, chat.scrollTop / maxChatScroll));
    const sampleChatY = chat.scrollTop + scrollProgress * chat.clientHeight;
    const chatRect = chat.getBoundingClientRect();
    const viewportRect = viewport.getBoundingClientRect();
    const bubbles = chat.querySelectorAll<HTMLElement>('[data-msg-index]');
    const markers = viewport.querySelectorAll<HTMLElement>('.minimap-item');

    const pairs: Array<{
      bubbleTop: number;
      bubbleBottom: number;
      markerTop: number;
      markerBottom: number;
    }> = [];

    bubbles.forEach((el) => {
      const idx = Number(el.dataset.msgIndex);
      const marker = markers[idx];
      if (!marker) return;
      const bRect = el.getBoundingClientRect();
      const mRect = marker.getBoundingClientRect();
      const bubbleTop = bRect.top - chatRect.top + chat.scrollTop;
      const bubbleBottom = bubbleTop + Math.max(1, bRect.height);
      const markerTop = mRect.top - viewportRect.top + viewport.scrollTop;
      const markerBottom = markerTop + Math.max(1, mRect.height);
      pairs.push({ bubbleTop, bubbleBottom, markerTop, markerBottom });
    });

    if (pairs.length === 0) {
      p = scrollProgress;
    } else {
      const firstMarkerTop = pairs[0].markerTop;
      const lastMarkerBottom = pairs[pairs.length - 1].markerBottom;
      const totalMarkerSpan = lastMarkerBottom - firstMarkerTop;

      if (totalMarkerSpan <= 0) {
        p = scrollProgress;
      } else {
        let markerY = firstMarkerTop;
        if (sampleChatY <= pairs[0].bubbleTop) {
          markerY = firstMarkerTop;
        } else if (sampleChatY >= pairs[pairs.length - 1].bubbleBottom) {
          markerY = lastMarkerBottom;
        } else {
          for (let i = 0; i < pairs.length; i += 1) {
            const cur = pairs[i];
            if (sampleChatY <= cur.bubbleBottom) {
              const span = Math.max(1, cur.bubbleBottom - cur.bubbleTop);
              const t = Math.min(1, Math.max(0, (sampleChatY - cur.bubbleTop) / span));
              markerY = cur.markerTop + t * (cur.markerBottom - cur.markerTop);
              break;
            }
            const next = pairs[i + 1];
            if (next && sampleChatY < next.bubbleTop) {
              const gap = Math.max(1, next.bubbleTop - cur.bubbleBottom);
              const t = Math.min(1, Math.max(0, (sampleChatY - cur.bubbleBottom) / gap));
              markerY = cur.markerBottom + t * (next.markerTop - cur.markerBottom);
              break;
            }
          }
        }
        p = Math.min(1, Math.max(0, (markerY - firstMarkerTop) / totalMarkerSpan));
      }
    }
  }

  const targetScrollTop = p * maxMinimapScroll;
  viewport.scrollTop = targetScrollTop;
  minimapCanScrollUp.value = targetScrollTop > 1;
  minimapCanScrollDown.value = targetScrollTop < maxMinimapScroll - 1;
}

function checkChatAtBottom() {
  const container = chatLogRef.value;
  if (!container) return;
  const distance = container.scrollHeight - container.scrollTop - container.clientHeight;
  isChatAtBottom.value = distance <= 28;
}

function scrollToBottom(smooth = true) {
  const container = chatLogRef.value;
  if (!container) return;
  container.scrollTo({
    top: container.scrollHeight,
    behavior: smooth ? 'smooth' : 'auto',
  });
  isChatAtBottom.value = true;
}

function handleChatScroll() {
  checkChatAtBottom();
  updateVisibleMessages();
}

function handleTelemetryScroll() {
  const el = telemetryLogRef.value;
  if (!el) return;
  isTelemetryAtBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight <= 24;
}

function scrollTelemetryToBottom(smooth = true) {
  const el = telemetryLogRef.value;
  if (!el) return;
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' });
  isTelemetryAtBottom.value = true;
}

function scheduleTelemetryScroll() {
  if (!isTelemetryAtBottom.value) return;
  nextTick(() => scrollTelemetryToBottom(false));
}

function handleVerifyModalScroll() {
  const el = verifyModalLogRef.value;
  if (!el) return;
  isVerifyModalAtBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight <= 24;
}

function scrollVerifyModalToBottom(smooth = true) {
  const el = verifyModalLogRef.value;
  if (!el) return;
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' });
  isVerifyModalAtBottom.value = true;
}

watch(verifyLogs, () => {
  if (isVerifyModalOpen.value && isVerifyModalAtBottom.value) {
    nextTick(() => scrollVerifyModalToBottom(false));
  }
});

async function loadVerifyLog(id: string, expectedSeq = runRequestSeq) {
  if (!id) return;
  if (activeVerifyFetchController) {
    activeVerifyFetchController.abort();
  }
  const controller = new AbortController();
  activeVerifyFetchController = controller;
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(id)}/verify-log`, {
      signal: controller.signal,
    });
    if (!res.ok) return;
    const text = await res.text();
    if (props.runId !== id || runRequestSeq !== expectedSeq) return;
    if (text) {
      verifyLogs.value = text;
    }
  } catch (err: any) {
    if (err?.name === 'AbortError') return;
    // Fallback to output_tail already loaded in applyRunStateSnapshot
  } finally {
    if (activeVerifyFetchController === controller) {
      activeVerifyFetchController = null;
    }
  }
}

watch(isVerifyModalOpen, (open) => {
  if (open) {
    if (latestVerifyStep.value) {
      loadVerifyLog(props.runId);
    }
    isVerifyModalAtBottom.value = true;
    nextTick(() => scrollVerifyModalToBottom(false));
  }
});

function formatTokens(val?: number): string {
  const num = Math.round(val || 0);
  return num.toString().replace(/\B(?=(\d{3})+(?!\d))/g, ' ');
}

function scrollToMessage(idx: number) {
  const container = chatLogRef.value;
  if (!container) return;
  const target = container.querySelector<HTMLElement>(`[data-msg-index="${idx}"]`);
  if (target) {
    container.scrollTo({
      top: target.offsetTop - container.offsetTop,
      behavior: 'smooth',
    });
  }
}

function scheduleChatScrollAndVisibility() {
  const shouldStick = isChatAtBottom.value;
  nextTick(() => {
    if (shouldStick) {
      scrollToBottom(false);
    }
    updateVisibleMessages();
  });
}

function finalizeOpenAssistantMessage() {
  if (!assistantStreamOpen.value) return;
  const last = chatMessages.value[chatMessages.value.length - 1];
  if (last && last.sender === 'assistant') {
    last.text = last.text.trim();
    if (last.text === '') {
      chatMessages.value.pop();
    }
  }
  assistantStreamOpen.value = false;
}

function isTerminalStatus(status?: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'cancelled';
}

function scheduleSilentRunRefresh() {
  if (silentRefreshTimer !== null) return;
  const targetId = props.runId;
  const targetSeq = runRequestSeq;
  silentRefreshTimer = window.setTimeout(() => {
    silentRefreshTimer = null;
    if (props.runId !== targetId || runRequestSeq !== targetSeq) return;
    loadRunStateSilent(targetId, targetSeq);
  }, 150);
}

function handleStreamEvent(ev: HarnessEvent, options?: { deferScroll?: boolean }) {
  const deferScroll = options?.deferScroll ?? false;
  const evPhase = ev.phase || run.value?.phase;
  const terminal = isTerminalStatus(run.value?.status);
  if (ev.type === 'text_delta' && ev.text) {
    const last = chatMessages.value[chatMessages.value.length - 1];
    if (ev.text.startsWith('User: ')) {
      finalizeOpenAssistantMessage();
      if (!terminal) isAgentWorking.value = true;
      const userText = ev.text.slice(6).trim();
      if (userText.length > 0) {
        chatMessages.value.push({ sender: 'user', text: userText, phase: evPhase });
      }
    } else if (!assistantStreamOpen.value || !last || last.sender !== 'assistant' || (evPhase && last.phase && last.phase !== evPhase)) {
      finalizeOpenAssistantMessage();
      if (!terminal) isAgentWorking.value = true;
      const initialText = ev.text.trimStart();
      if (initialText.length > 0) {
        chatMessages.value.push({ sender: 'assistant', text: initialText, phase: evPhase });
        assistantStreamOpen.value = true;
      }
    } else {
      last.text += ev.text;
    }
    if (!deferScroll) scheduleChatScrollAndVisibility();
  } else if (ev.type === 'tool_call') {
    finalizeOpenAssistantMessage();
    if (!terminal) isAgentWorking.value = true;
    telemetryEvents.value.push(ev);
    if (!deferScroll) scheduleTelemetryScroll();
    if (run.value && run.value.status === 'running') {
      let label = `Tool: ${ev.tool_name}`;
      if (ev.phase === 'verify' && ev.tool_name) {
        label = ev.tool_args ? `${ev.tool_name} ${ev.tool_args}` : ev.tool_name;
        if (label.length > 120) {
          label = label.slice(0, 117) + '...';
        }
      }
      run.value.current_activity = {
        kind: 'tool',
        label,
        tool_name: ev.tool_name,
        phase: ev.phase,
      };
    }
  } else if (ev.type === 'thinking') {
    if (!terminal) isAgentWorking.value = true;
    if (run.value && run.value.status === 'running') {
      run.value.current_activity = {
        kind: 'thinking',
        label: 'Thinking...',
        phase: ev.phase,
      };
    }
  } else if (ev.type === 'token_usage' && ev.tokens) {
    scheduleSilentRunRefresh();
  } else if (ev.type === 'step_started') {
    finalizeOpenAssistantMessage();
    if (!terminal) isAgentWorking.value = true;
    const stepPhase = ev.phase || run.value?.phase || '';
    const stepTs = ev.timestamp || new Date().toISOString();
    if (stepPhase) {
      if (!activeStep.value || activeStep.value.phase !== stepPhase) {
        activeStep.value = { phase: stepPhase, started_at: stepTs, config: ev.config ?? null };
      } else if (ev.config) {
        activeStep.value = { ...activeStep.value, config: ev.config };
      }
      if (ev.config) {
        chatMessages.value.push({
          sender: 'workflow',
          text: formatStepStartedSystemMessage(stepPhase, ev.config),
          time: stepTs,
          phase: stepPhase,
        });
      }
    }
    if (!deferScroll) scheduleChatScrollAndVisibility();
    scheduleSilentRunRefresh();
  } else if (ev.type === 'step_completed') {
    finalizeOpenAssistantMessage();
    isAgentWorking.value = false;
    activeStep.value = null;
    if (run.value) {
      run.value.current_activity = null;
    }
    scheduleSilentRunRefresh();
    if (ev.phase === 'verify') {
      loadVerifyLog(props.runId);
    }
  } else if (ev.type === 'message_complete') {
    finalizeOpenAssistantMessage();
    isAgentWorking.value = false;
  } else if (ev.type === 'tool_result') {
    finalizeOpenAssistantMessage();
    if (ev.tool_name) {
      telemetryEvents.value.push({
        ...ev,
        tool_args: ev.tool_args || (ev.tool_out ? ev.tool_out.slice(0, 120) : ''),
      });
      if (!deferScroll) scheduleTelemetryScroll();
      if (run.value && run.value.status === 'running' && ev.phase === 'verify') {
        run.value.current_activity = {
          kind: 'tool',
          label: `${ev.tool_name}: ${ev.tool_out || 'done'}`,
          tool_name: ev.tool_name,
          phase: ev.phase,
        };
      }
    }
  } else if (ev.type === 'error') {
    finalizeOpenAssistantMessage();
    const rawError = ev.error || 'Unknown harness error occurred.';
    const telemetryIndex = findTelemetryIndexForToolError(ev);
    const last = chatMessages.value[chatMessages.value.length - 1];
    if (last && last.sender === 'system' && last.isError && last.text === rawError) {
      last.repeatCount = (last.repeatCount ?? 1) + 1;
      if (telemetryIndex !== undefined) {
        last.telemetryIndex = telemetryIndex;
      }
    } else {
      chatMessages.value.push({
        sender: 'system',
        text: rawError,
        phase: evPhase,
        isError: true,
        repeatCount: 1,
        telemetryIndex,
      });
    }
    if (!deferScroll) scheduleChatScrollAndVisibility();
  }
}

function applyRunPayload(data: any) {
  const runObj: RunState | null = data?.run ? data.run : data;
  if (runObj) {
    if (data?.current_activity !== undefined) {
      runObj.current_activity = data.current_activity;
    }
    if (typeof data?.worktree_exists === 'boolean') {
      runObj.worktree_exists = data.worktree_exists;
    }
    contextFiles.value = Array.isArray(data?.context_files) ? data.context_files : [];
    run.value = runObj;
  }
  if (Array.isArray(data?.active_phases)) {
    activePhasesList.value = data.active_phases;
  }
  if (data?.tokens) {
    tokenSummary.value = data.tokens;
  }
  if (Array.isArray(data?.steps)) {
    steps.value = data.steps;
    const verifyStep = [...steps.value].reverse().find((s) => s.phase === 'verify');
    if (verifyStep) {
      verifyLogs.value = verifyStep.output_tail || verifyStep.feedback || 'Verify completed without log output.';
      const verifyKey = `${props.runId}:${verifyStep.phase}:${verifyStep.iteration}:${verifyStep.status}:${verifyStep.finished_at ?? ''}`;
      if (verifyKey !== lastLoadedVerifyKey) {
        lastLoadedVerifyKey = verifyKey;
        loadVerifyLog(props.runId);
      }
    } else {
      lastLoadedVerifyKey = '';
    }
  }
  activeStep.value = data?.active_step ?? null;
  if (isTerminalStatus(run.value?.status)) {
    isAgentWorking.value = false;
    finalizeOpenAssistantMessage();
  }
}

watch(
  activeStep,
  (val) => {
    if (val) {
      nowMs.value = Date.now();
      if (!stepTickTimer) {
        stepTickTimer = window.setInterval(() => {
          nowMs.value = Date.now();
        }, 1000);
      }
    } else if (stepTickTimer) {
      clearInterval(stepTickTimer);
      stepTickTimer = null;
    }
  },
  { immediate: true },
);

watch(
  () => props.runId,
  () => {
    activeStep.value = null;
  },
);

watch(
  () => props.configVersion,
  (val, oldVal) => {
    if (val !== undefined && val !== oldVal && props.runId) {
      loadRunStateSilent();
    }
  },
);

function findTelemetryIndexForToolError(ev: HarnessEvent): number | undefined {
  if (!ev.tool_name) return undefined;
  const list = telemetryEvents.value;
  if (ev.tool_call_id) {
    for (let i = list.length - 1; i >= 0; i--) {
      if (list[i].tool_call_id === ev.tool_call_id && list[i].type === 'tool_call') {
        return i;
      }
    }
    for (let i = list.length - 1; i >= 0; i--) {
      if (list[i].tool_call_id === ev.tool_call_id) {
        return i;
      }
    }
  }
  const evPhase = ev.phase || run.value?.phase || '';
  for (let i = list.length - 1; i >= 0; i--) {
    if (list[i].tool_name === ev.tool_name && (!evPhase || list[i].phase === evPhase) && list[i].type === 'tool_call') {
      return i;
    }
  }
  for (let i = list.length - 1; i >= 0; i--) {
    if (list[i].tool_name === ev.tool_name && (!evPhase || list[i].phase === evPhase)) {
      return i;
    }
  }
  return undefined;
}

function scrollToTelemetryItem(idx: number) {
  const container = telemetryLogRef.value;
  if (!container) return;
  const target = container.querySelector(`[data-telemetry-index="${idx}"]`) as HTMLElement | null;
  if (!target) return;
  target.scrollIntoView({ behavior: 'smooth', block: 'center' });
  highlightedTelemetryIndex.value = idx;
  if (telemetryHighlightTimer !== null) {
    window.clearTimeout(telemetryHighlightTimer);
  }
  telemetryHighlightTimer = window.setTimeout(() => {
    highlightedTelemetryIndex.value = null;
    telemetryHighlightTimer = null;
  }, 2000);
}

function formatStepConfigParts(phase: string, cfg: StepConfig | null): string[] {
  if (!cfg) return [];
  if (phase === 'verify') {
    const cmds = cfg.commands || [];
    if (cmds.length === 0) return ['commands: default'];
    if (cmds.length === 1) return [cmds[0]];
    return [`${cmds.length} cmds: ${cmds[0]}`];
  }
  if (phase === 'finalize' || phase === 'deliver') {
    const mode = cfg.mode || 'message';
    if (mode === 'none') return ['mode: none'];
    const parts = [
      `mode: ${mode}`,
      cfg.harness || 'opencode',
      `agent: ${cfg.agent || 'default'}`,
      `model: ${cfg.model || 'default'}`,
      `effort: ${cfg.effort || 'default'}`,
    ];
    return parts;
  }
  const harness = cfg.harness || 'opencode';
  const parts = [harness, `agent: ${cfg.agent || 'default'}`];
  parts.push(`model: ${cfg.model || 'default'}`);
  parts.push(`effort: ${cfg.effort || 'default'}`);
  return parts;
}

function formatStepStartedSystemMessage(phase: string, cfg: StepConfig): string {
  const label = phaseLabels[phase] || phase;
  const parts = formatStepConfigParts(phase, cfg);
  if (parts.length === 0) {
    return `Started ${label}`;
  }
  return `Started ${label} (${parts.join(', ')})`;
}

function getPhaseDurationMs(phase: string): number {
  let total = 0;
  for (const s of steps.value) {
    const p = s.phase === 'deliver' ? 'finalize' : s.phase;
    if (p === phase && typeof s.duration_ms === 'number' && s.duration_ms > 0) {
      total += s.duration_ms;
    }
  }
  if (activeStep.value) {
    const ap = activeStep.value.phase === 'deliver' ? 'finalize' : activeStep.value.phase;
    if (ap === phase) {
      const started = Date.parse(activeStep.value.started_at);
      if (!Number.isNaN(started)) {
        total += Math.max(0, nowMs.value - started);
      }
    }
  }
  return total;
}

function formatStepDuration(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  const hours = Math.floor(totalSec / 3600);
  const minutes = Math.floor((totalSec % 3600) / 60);
  const seconds = totalSec % 60;
  if (hours > 0) {
    return `${hours}h ${minutes}m ${seconds}s`;
  }
  if (minutes > 0) {
    return `${minutes}m ${seconds}s`;
  }
  return `${seconds}s`;
}

async function loadRunDetails(targetId = props.runId, expectedSeq = runRequestSeq) {
  await loadRunState(targetId, expectedSeq);
}

async function loadRunState(targetId = props.runId, expectedSeq = runRequestSeq) {
  if (!targetId) {
    isLoadingRunDetails.value = false;
    return;
  }
  if (activeRunFetchController) {
    activeRunFetchController.abort();
  }
  const controller = new AbortController();
  activeRunFetchController = controller;
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(targetId)}`, {
      signal: controller.signal,
    });
    if (!res.ok) return;
    const data = await res.json();
    if (props.runId !== targetId || runRequestSeq !== expectedSeq) return;
    applyRunPayload(data);
    if (run.value?.feedback && chatMessages.value.length === 0) {
      chatMessages.value.push({
        sender: 'system',
        text: `Previous feedback / requirements: ${run.value.feedback}`,
      });
    }
    await nextTick();
    if (props.runId !== targetId || runRequestSeq !== expectedSeq) return;
    updateVisibleMessages();
    if (shouldRestoreChatFocus) {
      shouldRestoreChatFocus = false;
      if (canChat.value) {
        chatTextareaRef.value?.focus();
      }
    }
    autoResizeChatInput();
  } catch (err: any) {
    if (err?.name === 'AbortError') return;
  } finally {
    if (activeRunFetchController === controller) {
      activeRunFetchController = null;
    }
    if (props.runId === targetId && runRequestSeq === expectedSeq) {
      isLoadingRunDetails.value = false;
    }
  }
}

async function loadRunStateSilent(targetId = props.runId, expectedSeq = runRequestSeq) {
  if (!targetId) return;
  if (activeRunFetchController) {
    activeRunFetchController.abort();
  }
  const controller = new AbortController();
  activeRunFetchController = controller;
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(targetId)}`, {
      signal: controller.signal,
    });
    if (!res.ok) return;
    const data = await res.json();
    if (props.runId !== targetId || runRequestSeq !== expectedSeq) return;
    applyRunPayload(data);
  } catch (err: any) {
    if (err?.name === 'AbortError') return;
  } finally {
    if (activeRunFetchController === controller) {
      activeRunFetchController = null;
    }
  }
}

async function copyMessageText(text: string, index: number) {
  const trimmed = text.trim();
  if (!trimmed) return;
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(trimmed);
    } else {
      const textarea = document.createElement('textarea');
      textarea.value = trimmed;
      textarea.style.position = 'fixed';
      textarea.style.opacity = '0';
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand('copy');
      document.body.removeChild(textarea);
    }
  } catch (err) {
    console.error('Failed to copy message text to clipboard:', err);
    return;
  }

  if (copyResetTimer) {
    clearTimeout(copyResetTimer);
  }
  copiedMessageIndex.value = index;
  copyResetTimer = setTimeout(() => {
    if (copiedMessageIndex.value === index) {
      copiedMessageIndex.value = null;
    }
    copyResetTimer = null;
  }, 2000);
}

async function sendChat() {
  if (!canChat.value) return;
  const prompt = chatInput.value.trim();
  if (!prompt || isSendingChat.value) return;

  const targetRunId = props.runId;
  const rawDraft = chatInput.value;

  chatInput.value = '';
  clearChatDraft(targetRunId);
  nextTick(autoResizeChatInput);
  isSendingChat.value = true;
  isChatAtBottom.value = true;

  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(targetRunId)}/chat`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ prompt }),
    });
    if (!res.ok) {
      setChatDraft(targetRunId, rawDraft);
      if (props.runId === targetRunId && chatInput.value === '') {
        chatInput.value = rawDraft;
        nextTick(autoResizeChatInput);
      }
      chatMessages.value.push({
        sender: 'system',
        text: `Error sending chat: HTTP ${res.status}`,
      });
    }
  } catch (err: any) {
    setChatDraft(targetRunId, rawDraft);
    if (props.runId === targetRunId && chatInput.value === '') {
      chatInput.value = rawDraft;
      nextTick(autoResizeChatInput);
    }
    chatMessages.value.push({
      sender: 'system',
      text: `Failed to connect: ${err.message}`,
    });
  } finally {
    isSendingChat.value = false;
  }
}

function autoResizeChatInput() {
  const el = chatTextareaRef.value;
  if (!el) return;
  el.style.height = 'auto';
  const maxHeight = 176; // ~8 lines
  el.style.height = `${Math.min(el.scrollHeight, maxHeight)}px`;
  el.style.overflowY = el.scrollHeight > maxHeight ? 'auto' : 'hidden';
}

const mention = useMentionPicker({
  textareaRef: chatTextareaRef,
  text: chatInput,
  enabled: canChat,
  projects: computed(() => props.projects ?? []),
  excludeProjectId: computed(() => run.value?.project_id ?? ''),
  fileSourceKey: computed(() => (props.runId ? `run:${props.runId}:${run.value?.work_dir ?? ''}` : '')),
  fetchFiles: async () => {
    if (!props.runId) return [];
    const res = await fetch(`/api/runs/${encodeURIComponent(props.runId)}/files`);
    if (!res.ok) return [];
    const data = (await res.json()) as { files?: string[] };
    return Array.isArray(data.files) ? data.files : [];
  },
});

function onChatInput() {
  autoResizeChatInput();
  mention.syncTrigger();
}

function handleKeydown(e: KeyboardEvent) {
  if (mention.handleKeydown(e)) {
    return;
  }
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault();
    if (!canChat.value) return;
    sendChat();
  }
}

async function approvePlan(options?: { from?: string; note?: string }) {
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(props.runId)}/approve`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(options || {}),
    });
    if (res.ok) {
      await loadRunState();
      emit('run-updated');
    }
  } catch (err) {
    console.error('Failed to approve/reenter run:', err);
  }
}

function requestCancelRun() {
  cancelError.value = '';
  isCancelDialogOpen.value = true;
}

async function confirmCancelRun() {
  isCancelling.value = true;
  cancelError.value = '';
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(props.runId)}/cancel`, {
      method: 'POST',
    });
    if (res.ok) {
      isCancelDialogOpen.value = false;
      await loadRunState();
      emit('run-updated');
    } else {
      const text = await res.text().catch(() => '');
      cancelError.value = text.trim() || `Failed to cancel run (HTTP ${res.status}).`;
    }
  } catch (err) {
    cancelError.value = err instanceof Error ? err.message : 'Network error while cancelling run.';
  } finally {
    isCancelling.value = false;
  }
}

function requestDeleteRun() {
  deleteError.value = '';
  isDeleteDialogOpen.value = true;
}

async function confirmDeleteRun() {
  isDeleting.value = true;
  deleteError.value = '';
  try {
    const res = await fetch(`/api/runs/${encodeURIComponent(props.runId)}`, {
      method: 'DELETE',
    });
    if (res.ok) {
      clearChatDraft(props.runId);
      isDeleteDialogOpen.value = false;
      emit('run-deleted', props.runId);
    } else {
      const text = await res.text().catch(() => '');
      deleteError.value = text.trim() || `Failed to delete run (HTTP ${res.status}).`;
    }
  } catch (err) {
    deleteError.value = err instanceof Error ? err.message : 'Network error while deleting run.';
  } finally {
    isDeleting.value = false;
  }
}
</script>

<template>
  <div v-if="run" class="run-details-view">
    <div class="run-page-title">
      <OnyxHeadline is="h2">{{ run.title || run.id }}</OnyxHeadline>
      <div class="title-right-actions">
        <OnyxBadge
          :color="run.status === 'completed' ? 'success' : run.status === 'failed' ? 'danger' : run.status === 'waiting_approval' ? 'warning' : 'primary'"
          :label="run.status"
          density="compact"
        />
        <OnyxButton
          label="Project Config"
          :color="hasConfigError ? 'danger' : 'neutral'"
          :icon="hasConfigError ? iconCircleAttention : undefined"
          mode="outline"
          density="compact"
          @click="emit('edit-project-config', run.repo_dir)"
        />
        <OnyxButton
          v-if="!isTerminalStatus(run.status)"
          label="Cancel Run"
          color="danger"
          mode="outline"
          density="compact"
          :loading="isCancelling"
          @click="requestCancelRun"
        />
        <OnyxButton
          label="Delete Run"
          color="danger"
          mode="plain"
          density="compact"
          :loading="isDeleting"
          @click="requestDeleteRun"
        />
        <OnyxButton
          label="Close"
          color="neutral"
          mode="outline"
          density="compact"
          @click="emit('close')"
        />
      </div>
    </div>

    <div class="content-grid">
      <!-- Left Column: Interactive Specify & Chat (full height aligned with right column) -->
      <div class="left-column">
        <div class="card chat-card">
          <OnyxHeadline is="h3">Interactive Specify &amp; Workflow Control</OnyxHeadline>

          <div class="chat-body">
            <div ref="chatLogRef" class="chat-log" @scroll="handleChatScroll">
              <div
                v-for="(msg, i) in chatMessages"
                :key="i"
                :data-msg-index="i"
                class="chat-bubble"
                :class="`bubble-${msg.sender}`"
              >
                <div class="bubble-header">
                  <div class="bubble-sender">
                    <span>{{ msg.sender.toUpperCase() }}</span>
                    <span v-if="msg.phase" class="bubble-phase">[{{ msg.phase }}]</span>
                  </div>
                  <button
                    v-if="msg.sender === 'system' && msg.telemetryIndex !== undefined"
                    type="button"
                    class="bubble-info-btn"
                    title="Jump to tool call in Recent Tool Activity"
                    aria-label="Jump to tool call in Recent Tool Activity"
                    @click="scrollToTelemetryItem(msg.telemetryIndex)"
                  >
                    <OnyxIcon :icon="iconCircleInformation" size="12px" />
                  </button>
                  <button
                    v-if="msg.sender === 'assistant' && msg.text.trim().length > 0"
                    type="button"
                    class="bubble-copy-btn"
                    :class="{ 'is-copied': copiedMessageIndex === i }"
                    :title="copiedMessageIndex === i ? 'Copied!' : 'Copy raw message'"
                    :aria-label="copiedMessageIndex === i ? 'Copied!' : 'Copy raw message'"
                    @click="copyMessageText(msg.text, i)"
                  >
                    <OnyxIcon :icon="copiedMessageIndex === i ? iconCheck : iconCopy" size="12px" />
                  </button>
                </div>
                <div v-if="msg.sender === 'system' || msg.sender === 'workflow'" class="bubble-text bubble-text-plain">
                  <strong v-if="msg.isError" class="bubble-error-prefix">Error: </strong>{{ msg.text.trim() }}<span v-if="msg.repeatCount && msg.repeatCount > 1" class="bubble-repeat-count"> (×{{ msg.repeatCount }})</span>
                </div>
                <div v-else class="bubble-text markdown-body" v-html="renderMarkdown(msg.text.trim())"></div>
                <div v-if="topHiddenMessages.has(i)" class="bubble-scroll-up-anchor">
                  <button
                    type="button"
                    class="bubble-scroll-up-btn"
                    title="Scroll to start of message"
                    aria-label="Scroll to start of message"
                    @click="scrollToMessage(i)"
                  >
                    <OnyxIcon :icon="iconChevronUp" size="12px" />
                  </button>
                </div>
              </div>
              <div v-if="isAgentWorking && !assistantStreamOpen" class="chat-bubble bubble-assistant bubble-thinking">
                <div class="bubble-header">
                  <div class="bubble-sender">
                    <span>ASSISTANT</span>
                    <span v-if="run?.current_activity?.phase || run?.phase" class="bubble-phase">[{{ run?.current_activity?.phase || run?.phase }}]</span>
                  </div>
                </div>
                <div class="bubble-text">Thinking...</div>
              </div>
              <div v-if="chatMessages.length === 0 && !isAgentWorking" class="chat-placeholder">
                {{ isLoadingRunDetails ? 'Loading conversation...' : 'No specification dialog messages yet. Type a question or requirement below.' }}
              </div>
            </div>

            <button
              v-if="!isChatAtBottom && chatMessages.length > 0"
              type="button"
              class="scroll-bottom-flyover"
              @click="scrollToBottom(true)"
            >
              <OnyxIcon :icon="iconChevronDown" size="12px" />
            </button>

            <div v-if="chatMessages.length > 0" class="chat-minimap" aria-label="Message navigation">
              <div
                ref="minimapViewportRef"
                class="chat-minimap-viewport"
                :class="{
                  'can-scroll-up': minimapCanScrollUp,
                  'can-scroll-down': minimapCanScrollDown,
                }"
              >
                <button
                  v-for="(msg, i) in chatMessages"
                  :key="i"
                  type="button"
                  class="minimap-item"
                  :class="[
                    `minimap-${msg.sender}`,
                    { 'is-visible': visibleMessageIndices.has(i) },
                  ]"
                  :title="`#${i + 1} ${msg.sender.toUpperCase()}${msg.phase ? ' [' + msg.phase + ']' : ''}: ${msg.text.slice(0, 60)}`"
                  @click="scrollToMessage(i)"
                />
              </div>
            </div>
          </div>

          <div v-if="contextFiles.length > 0" class="context-files-bar">
            <div class="context-files-header">
              <span>Context Files (<code>.dxc/context/</code>)</span>
              <span class="context-files-count">{{ contextFiles.length }}</span>
            </div>
            <div class="context-files-list">
              <a
                v-for="file in contextFiles"
                :key="file.name"
                class="context-file-chip"
                :href="`/api/runs/${run.id}/context/${encodeURIComponent(file.name)}`"
                target="_blank"
                rel="noopener noreferrer"
                :title="file.rel_path"
              >
                <img
                  v-if="file.is_image"
                  :src="`/api/runs/${run.id}/context/${encodeURIComponent(file.name)}`"
                  :alt="file.name"
                  class="context-file-thumb"
                />
                <span v-else class="context-file-badge">FILE</span>
                <span class="context-file-name">{{ file.name }}</span>
                <span class="context-file-size">{{ formatContextSize(file.size) }}</span>
              </a>
            </div>
          </div>

          <div class="chat-input-container" style="position: relative">
            <MentionDropdown
              :open="mention.isOpen.value"
              :kind="mention.trigger.value?.kind ?? null"
              :items="mention.items.value"
              :active-index="mention.activeIndex.value"
              :loading="mention.loadingFiles.value"
              placement="top"
              @select="mention.selectItem"
            />
            <textarea
              ref="chatTextareaRef"
              v-model="chatInput"
              class="chat-textarea"
              :disabled="!canChat"
              :placeholder="canChat ? 'Type your requirements, adjustments, or questions... (Enter to send, Shift+Enter for newline)' : 'Chat is available when Specify is waiting for approval'"
              rows="2"
              @input="onChatInput"
              @click="mention.syncTrigger"
              @keyup="mention.syncTrigger"
              @blur="mention.onBlur"
              @keydown="handleKeydown"
            ></textarea>
            <OnyxButton
              label="Send"
              color="primary"
              density="compact"
              :disabled="!canChat || !chatInput.trim()"
              :loading="isSendingChat"
              @click="sendChat"
            />
          </div>
        </div>
      </div>

      <!-- Right Column: Header, Stepper, Telemetry & Verification Logs -->
      <div class="right-column">
        <!-- Top Bar / Header -->
        <div class="details-header">
          <div class="header-main">
            <div class="meta-grid">
              <span class="meta-label">Project</span>
              <span class="meta-value">{{ run.project_name || run.project_id || 'Workspace' }}</span>
              <span class="meta-label">Branch</span>
              <span class="meta-value"><code>{{ run.branch }}</code></span>
              <span class="meta-label">Worktree</span>
              <span class="meta-value" :title="run.work_dir"><code>{{ run.work_dir ? run.work_dir.split(/[\\/]/).filter(Boolean).pop() : '-' }}</code></span>
            </div>
          </div>
        </div>

        <!-- Active Pulse Bar -->
        <div v-if="run.current_activity" class="activity-pulse-bar">
          <span class="pulse-indicator"></span>
          <span class="activity-label">{{ run.current_activity.label || run.current_activity.kind }}</span>
          <span
            v-if="run.current_activity.tool_name && !(run.current_activity.label || '').startsWith(run.current_activity.tool_name)"
            class="activity-tool"
          >({{ run.current_activity.tool_name }})</span>
        </div>

        <!-- Dynamic Stepper & Workflow Steering -->
        <div class="card stepper-card">
          <div class="stepper-container">
            <div
              v-for="(phase, idx) in activePhases"
              :key="phase"
              class="step-item"
              :class="{
                'step-completed': (currentPhaseIndex !== -1 && idx < currentPhaseIndex) || (run.status === 'completed' && (currentPhaseIndex === -1 || idx <= currentPhaseIndex)),
                'step-active': idx === currentPhaseIndex && run.status === 'running',
                'step-waiting': idx === currentPhaseIndex && run.status === 'waiting_approval',
                'step-pending': run.status !== 'completed' && (currentPhaseIndex === -1 || idx > currentPhaseIndex),
              }"
            >
              <div class="step-circle">
                <span v-if="(currentPhaseIndex !== -1 && idx < currentPhaseIndex) || (run.status === 'completed' && (currentPhaseIndex === -1 || idx <= currentPhaseIndex))">✓</span>
                <span v-else>{{ idx + 1 }}</span>
              </div>
              <div class="step-text">
                <span class="step-name">
                  {{ phase }}
                  <span
                    v-if="(run.phase_iterations?.[phase] ?? 0) > 0 || (idx === currentPhaseIndex && ['review', 'verify', 'coverage'].includes(phase))"
                    class="step-phase-iter"
                    :title="`Phase retries: ${run.phase_iterations?.[phase] ?? 0}/${run.max_iterations}`"
                  >{{ run.phase_iterations?.[phase] ?? 0 }}/{{ run.max_iterations }}</span>
                </span>
                <span class="step-timer">{{ formatStepDuration(getPhaseDurationMs(phase)) }}</span>
              </div>
            </div>
          </div>

          <div class="workflow-actions">
            <OnyxButton
              class="steering-btn"
              label="Approve Plan &amp; Start Pipeline"
              color="primary"
              density="compact"
              :disabled="!canApprove || run.worktree_exists === false"
              @click="approvePlan()"
            />
            <OnyxButton
              class="steering-btn"
              label="Re-run Implement"
              color="neutral"
              mode="outline"
              density="compact"
              :disabled="!canRerunImplement || run.worktree_exists === false"
              @click="approvePlan({ from: 'implement' })"
            />
            <OnyxButton
              class="steering-btn"
              label="Refine Plan in Specify"
              color="neutral"
              mode="outline"
              density="compact"
              :disabled="!canRefineSpec || run.worktree_exists === false"
              @click="approvePlan({ from: 'spec' })"
            />
          </div>
        </div>

        <!-- Missing Worktree Warning -->
        <div v-if="run.worktree_exists === false" class="warning-banner">
          <strong>Worktree Missing:</strong> The worktree directory (<code>{{ run.work_dir }}</code>) no longer exists on disk. Worktree-dependent actions are disabled, but you can still delete this run.
        </div>

        <!-- Feedback Banner if waiting for approval -->
        <div v-if="run.status === 'waiting_approval' && run.plan_path && !run.spec_refining" class="approval-banner">
          <strong>Plan Ready for Review:</strong> The Spec phase produced an implementation plan (<code>{{ run.plan_path }}</code>). Review the requirements or click "Approve Plan &amp; Start Pipeline" to proceed.
        </div>
        <div v-else-if="run.status === 'waiting_approval' && run.spec_refining" class="info-banner">
          <strong>Specify Phase Active (Refining):</strong> Refining preserved plan (<code>{{ run.plan_path }}</code>). Describe your changes in the dialog; approval will re-enable once the plan file is updated.
        </div>
        <div v-else-if="run.status === 'waiting_approval'" class="info-banner">
          <strong>Specify Phase Active:</strong> Describe your requirements or answer questions in the dialog. Once an implementation plan is created, you can review and approve it here.
        </div>

        <div class="card telemetry-card">
          <OnyxHeadline is="h3">Live Telemetry &amp; Token Metrics</OnyxHeadline>

          <div class="telemetry-stats">
            <div class="stat-card">
              <span class="stat-label">Input</span>
              <span class="stat-value">{{ formatTokens(tokenSummary?.total.input) }}</span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Output</span>
              <span class="stat-value">{{ formatTokens(tokenSummary?.total.output) }}</span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Cache Read</span>
              <span class="stat-value">{{ formatTokens(tokenSummary?.total.cache_read) }}</span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Cache Write</span>
              <span class="stat-value">{{ formatTokens(tokenSummary?.total.cache_write) }}</span>
            </div>
            <div class="stat-card highlight">
              <span class="stat-label">Total Tokens</span>
              <span class="stat-value">
                {{
                  formatTokens(
                    (tokenSummary?.total.input || 0) +
                    (tokenSummary?.total.output || 0) +
                    (tokenSummary?.total.cache_write || 0)
                  )
                }}
              </span>
            </div>
            <div class="stat-card">
              <span class="stat-label">Iteration</span>
              <span class="stat-value">{{ run.iteration }}</span>
            </div>
          </div>

          <!-- Telemetry Tool Calls Stream -->
          <div class="telemetry-events-header">Recent Tool Activity</div>
          <div class="telemetry-log-wrapper">
            <div ref="telemetryLogRef" class="telemetry-log" @scroll="handleTelemetryScroll">
              <div
                v-for="(ev, idx) in telemetryEvents"
                :key="idx"
                :data-telemetry-index="idx"
                class="telemetry-item"
                :class="{ 'is-highlighted': highlightedTelemetryIndex === idx }"
              >
                <span class="ev-tool">{{ ev.tool_name }}</span>
                <span class="ev-phase">[{{ ev.phase }}]</span>
                <span class="ev-payload" :title="ev.tool_args">{{ ev.tool_args }}</span>
              </div>
              <div v-if="telemetryEvents.length === 0" class="no-events">
                {{ isLoadingRunDetails ? 'Loading tool telemetry...' : 'No tool executions recorded yet.' }}
              </div>
            </div>
            <button
              v-if="!isTelemetryAtBottom && telemetryEvents.length > 0"
              type="button"
              class="scroll-bottom-flyover telemetry-scroll-btn"
              @click="scrollTelemetryToBottom(true)"
            >
              <OnyxIcon :icon="iconChevronDown" size="12px" />
            </button>
          </div>
        </div>

        <!-- Verify Output Logs -->
        <div class="card verify-card">
          <div class="verify-header">
            <div class="verify-title-group">
              <OnyxHeadline is="h3">Verification Logs</OnyxHeadline>
              <span class="verify-status-indicator" :class="{ 'has-logs': !!verifyLogs }">
                {{ verifyLogs ? 'Log available' : 'No logs yet' }}
                <template v-if="latestVerifyStep">
                  &middot; {{ latestVerifyStep.status === 'passed' ? 'Passed' : 'Failed' }}
                </template>
              </span>
            </div>
            <OnyxButton
              label="Fullscreen"
              color="neutral"
              mode="outline"
              density="compact"
              @click="isVerifyModalOpen = true"
            />
          </div>
        </div>
      </div>
    </div>

    <!-- Verification Logs Fullscreen Modal -->
    <div v-if="isVerifyModalOpen" class="modal-backdrop" @click.self="isVerifyModalOpen = false">
      <div class="verify-modal-dialog">
        <div class="verify-modal-header">
          <OnyxHeadline is="h3">Verification Logs &mdash; {{ run.title || run.id }}</OnyxHeadline>
          <OnyxButton
            label="Close"
            color="neutral"
            mode="outline"
            @click="isVerifyModalOpen = false"
          />
        </div>
        <div class="verify-modal-body">
          <pre ref="verifyModalLogRef" class="verify-terminal-full" @scroll="handleVerifyModalScroll">{{ verifyLogs || 'No verification logs available yet.' }}</pre>
          <button
            v-if="!isVerifyModalAtBottom && verifyLogs"
            type="button"
            class="scroll-bottom-flyover verify-scroll-btn"
            @click="scrollVerifyModalToBottom(true)"
          >
            <OnyxIcon :icon="iconChevronDown" size="12px" />
          </button>
        </div>
      </div>
    </div>

    <ConfirmAlertModal
      v-model:open="isCancelDialogOpen"
      title="Cancel Run?"
      :message="`Are you sure you want to cancel '${run.title || run.id}'?`"
      :icon="{ icon: iconTriangleWarning, color: 'warning' }"
      cancel-label="Keep Run"
      confirm-label="Cancel Run"
      confirm-color="danger"
      :loading="isCancelling"
      :error-message="cancelError"
      @confirm="confirmCancelRun"
      @cancel="cancelError = ''"
    />

    <ConfirmAlertModal
      v-model:open="isDeleteDialogOpen"
      title="Delete Run Permanently?"
      message="Are you sure you want to permanently delete this run and its isolated worktree? This action cannot be undone."
      :icon="{ icon: iconTrash, color: 'danger' }"
      cancel-label="Cancel"
      confirm-label="Delete Run"
      confirm-color="danger"
      :loading="isDeleting"
      :error-message="deleteError"
      @confirm="confirmDeleteRun"
      @cancel="deleteError = ''"
    />
  </div>
  <div v-else-if="isLoadingRunDetails" class="run-loading-fallback">
    Loading run details...
  </div>
</template>

<style scoped>
.run-details-view {
  display: flex;
  flex-direction: column;
  gap: 14px;
  flex: 1;
  min-height: 0;
}

.run-page-title {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
  flex-shrink: 0;
}

.title-right-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.details-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: 12px;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 10px;
  padding: 12px 16px;
}

.header-main {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.title-line {
  display: flex;
  align-items: center;
  gap: 12px;
}

.meta-grid {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 5px 12px;
  align-items: center;
  font-size: 0.8125rem;
  line-height: 1.4;
}

.meta-label {
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.meta-value {
  color: var(--onyx-color-text-icons-neutral-intense);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.meta-value code {
  background: var(--onyx-color-base-background-tinted);
  padding: 1px 6px;
  border-radius: 4px;
  color: var(--onyx-color-text-icons-primary-intense);
  font-family: var(--onyx-font-family-mono);
  font-size: 0.75rem;
  line-height: 1.35;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.activity-pulse-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-primary);
  border-radius: 8px;
  padding: 10px 16px;
  color: var(--onyx-color-text-icons-primary-intense);
  font-size: 0.85rem;
}

.pulse-indicator {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  background: var(--onyx-color-base-primary-500);
  box-shadow: 0 0 10px var(--onyx-color-base-primary-500);
  animation: pulse 1.5s infinite;
}

@keyframes pulse {
  0% { transform: scale(0.95); opacity: 0.8; }
  50% { transform: scale(1.3); opacity: 1; }
  100% { transform: scale(0.95); opacity: 0.8; }
}

.stepper-card {
  gap: 10px;
}

.stepper-container {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px;
  margin: -10px;
  overflow-x: auto;
}

.step-item {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  opacity: 0.5;
  transition: opacity 0.2s;
}

.step-circle {
  width: 20px;
  height: 20px;
  flex-shrink: 0;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-weight: 600;
  font-size: 0.7rem;
  background: var(--onyx-color-base-neutral-300);
  color: var(--onyx-color-text-icons-neutral-intense);
}

.step-text {
  display: flex;
  flex-direction: column;
  line-height: 1.15;
}

.step-name {
  font-size: 0.78rem;
  font-weight: 500;
  text-transform: capitalize;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.step-phase-iter {
  font-size: 0.7rem;
  font-weight: 500;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-variant-numeric: tabular-nums;
}

.step-timer {
  font-size: 0.68rem;
  font-weight: 400;
  color: var(--onyx-color-text-icons-neutral-soft);
  font-variant-numeric: tabular-nums;
}

.step-completed {
  opacity: 1;
}
.step-completed .step-circle {
  background: var(--onyx-color-base-success-500);
  color: var(--onyx-color-text-icons-neutral-inverted);
}

.step-active {
  opacity: 1;
}
.step-active .step-circle {
  background: var(--onyx-color-base-primary-500);
  color: var(--onyx-color-text-icons-neutral-inverted);
  box-shadow: 0 0 8px var(--onyx-color-base-primary-500);
}

.step-waiting {
  opacity: 1;
}
.step-waiting .step-circle {
  background: var(--onyx-color-base-warning-500);
  color: var(--onyx-color-text-icons-neutral-inverted);
}

.warning-banner {
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 0.8125rem;
  line-height: 1.45;
  background: var(--onyx-color-base-warning-100);
  border: 1px solid var(--onyx-color-base-warning-400);
  color: var(--onyx-color-text-icons-warning-intense);
  flex-shrink: 0;
}

.approval-banner {
  background: var(--onyx-color-base-warning-100);
  border: 1px solid var(--onyx-color-base-warning-500);
  color: var(--onyx-color-text-icons-warning-intense);
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 0.8125rem;
  line-height: 1.45;
}

.info-banner {
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-primary);
  color: var(--onyx-color-text-icons-neutral-intense);
  padding: 10px 14px;
  border-radius: 8px;
  font-size: 0.8125rem;
  line-height: 1.45;
}

.warning-banner code,
.approval-banner code,
.info-banner code {
  font-family: var(--onyx-font-family-mono);
  font-size: 0.75rem;
  word-break: break-all;
}

.content-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  align-items: stretch;
  flex: 1;
  min-height: 0;
}

.left-column {
  position: relative;
  min-height: 360px;
}

.right-column {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
  overflow: hidden;
}

.details-header,
.activity-pulse-bar,
.stepper-card,
.approval-banner,
.info-banner {
  flex-shrink: 0;
}

.telemetry-card {
  flex: 1 1 0;
  min-height: 120px;
}

.card {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 10px;
  padding: 12px 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.chat-card {
  position: absolute;
  inset: 0;
}

@media (max-width: 900px) {
  .content-grid {
    grid-template-columns: 1fr;
  }
  .right-column {
    overflow: visible;
  }
  .telemetry-card {
    flex: none;
    min-height: 220px;
  }
  .chat-card {
    position: static;
    height: 520px;
  }
}

.chat-body {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 0;
  gap: 8px;
}

.verify-card {
  flex-shrink: 0;
  padding: 12px 16px;
}

.verify-title-group {
  display: flex;
  align-items: center;
  gap: 10px;
}

.verify-status-indicator {
  font-size: 0.78rem;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.verify-status-indicator.has-logs {
  color: var(--onyx-color-text-icons-success-intense);
}

.telemetry-log-wrapper {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.telemetry-scroll-btn,
.verify-scroll-btn {
  right: 12px;
  bottom: 12px;
}

.verify-modal-body {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.bubble-phase {
  margin-left: 6px;
  font-weight: 500;
  opacity: 0.8;
}

.scroll-bottom-flyover {
  position: absolute;
  right: 28px;
  bottom: 12px;
  z-index: 10;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-primary);
  color: var(--onyx-color-text-icons-primary-intense);
  border-radius: 999px;
  cursor: pointer;
  box-shadow: 0 4px 14px rgba(0, 0, 0, 0.35);
  transition: transform 0.15s, background-color 0.15s;
}

.scroll-bottom-flyover:hover {
  transform: translateY(-1px);
  background: var(--onyx-color-base-background-tinted);
}

.chat-log {
  flex: 1;
  min-height: 0;
  overflow-y: scroll;
  scrollbar-gutter: stable;
  background: var(--onyx-color-base-background-tinted);
  border-radius: 8px;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.chat-minimap {
  width: 14px;
  display: flex;
  flex-direction: column;
  padding: 4px 0;
  background: var(--onyx-color-base-background-tinted);
  border-radius: 6px;
  flex-shrink: 0;
  min-height: 0;
}

.chat-minimap-viewport {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 2px 2px;
}

.chat-minimap-viewport.can-scroll-up {
  -webkit-mask-image: linear-gradient(to bottom, transparent 0, #000 18px, #000 100%);
  mask-image: linear-gradient(to bottom, transparent 0, #000 18px, #000 100%);
}

.chat-minimap-viewport.can-scroll-down {
  -webkit-mask-image: linear-gradient(to bottom, #000 0, #000 calc(100% - 18px), transparent 100%);
  mask-image: linear-gradient(to bottom, #000 0, #000 calc(100% - 18px), transparent 100%);
}

.chat-minimap-viewport.can-scroll-up.can-scroll-down {
  -webkit-mask-image: linear-gradient(
    to bottom,
    transparent 0,
    #000 18px,
    #000 calc(100% - 18px),
    transparent 100%
  );
  mask-image: linear-gradient(
    to bottom,
    transparent 0,
    #000 18px,
    #000 calc(100% - 18px),
    transparent 100%
  );
}

.minimap-item {
  width: 100%;
  flex: 1 1 0;
  min-height: 6px;
  max-height: 18px;
  border: none;
  border-radius: 3px;
  padding: 0;
  cursor: pointer;
  opacity: 0.35;
  transition: opacity 0.15s, transform 0.15s;
}

.minimap-item:hover {
  opacity: 0.85;
  transform: scaleX(1.2);
}

.minimap-item.is-visible {
  opacity: 1;
  box-shadow: 0 0 0 1px var(--onyx-color-text-icons-neutral-intense);
}

.minimap-user {
  background: var(--onyx-color-base-primary-500);
}

.minimap-assistant {
  background: var(--onyx-color-base-success-500);
}

.minimap-system {
  background: var(--onyx-color-text-icons-neutral-soft);
}

.minimap-workflow {
  background: var(--onyx-color-base-info-500, var(--onyx-color-base-primary-400));
}

.chat-bubble {
  display: flex;
  flex-direction: column;
  border-radius: 6px;
  padding: 8px 12px;
  font-size: 0.85rem;
  line-height: 1.4;
}

.bubble-scroll-up-anchor {
  position: sticky;
  bottom: 8px;
  align-self: flex-end;
  height: 0;
  overflow: visible;
  z-index: 2;
  pointer-events: none;
}

.bubble-scroll-up-btn {
  pointer-events: auto;
  transform: translateY(-100%);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-primary);
  color: var(--onyx-color-text-icons-primary-intense);
  border-radius: 999px;
  cursor: pointer;
  box-shadow: 0 4px 14px rgba(0, 0, 0, 0.35);
  transition: transform 0.15s, background-color 0.15s;
}

.bubble-scroll-up-btn:hover {
  transform: translateY(calc(-100% - 1px));
  background: var(--onyx-color-base-background-tinted);
}

.bubble-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 8px;
  margin-bottom: 4px;
}

.bubble-user {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-primary);
  border-left: 3px solid var(--onyx-color-base-primary-500);
  align-self: flex-end;
  max-width: 85%;
}

.bubble-user .bubble-sender {
  color: var(--onyx-color-text-icons-primary-intense);
}

.bubble-assistant {
  background: var(--onyx-color-base-background-blank);
  border-left: 3px solid var(--onyx-color-base-success-500);
  align-self: flex-start;
  max-width: 85%;
}

.bubble-system {
  background: var(--onyx-color-base-neutral-200);
  border-left: 3px solid var(--onyx-color-component-border-neutral);
  font-style: italic;
  font-size: 0.8rem;
}

.bubble-workflow {
  background: var(--onyx-color-base-neutral-200);
  border-left: 3px solid var(--onyx-color-base-info-500, var(--onyx-color-base-primary-400));
  font-size: 0.8rem;
}

.bubble-text-plain {
  white-space: pre-wrap;
  word-break: break-word;
  font-family: var(--onyx-font-family-mono, 'Source Code Pro Variable', monospace);
  font-style: normal;
  font-size: 0.72rem;
  line-height: 1.4;
}

.bubble-error-prefix {
  color: var(--onyx-color-text-icons-danger-intense);
}

.bubble-repeat-count {
  color: var(--onyx-color-text-icons-neutral-soft);
  font-weight: 600;
}

.bubble-info-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: none;
  border-radius: 4px;
  background: transparent;
  color: var(--onyx-color-text-icons-info-intense, var(--onyx-color-text-icons-primary-intense));
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.bubble-info-btn:hover {
  background: var(--onyx-color-base-neutral-300);
}

.bubble-sender {
  font-size: 0.7rem;
  font-weight: 700;
  color: var(--onyx-color-text-icons-neutral-soft);
}

.bubble-copy-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  background: transparent;
  border: 1px solid transparent;
  border-radius: 3px;
  padding: 1px;
  cursor: pointer;
  color: var(--onyx-color-text-icons-neutral-soft);
  transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
  line-height: 1;
}

.bubble-copy-btn:hover {
  background: var(--onyx-color-base-background-tinted);
  border-color: var(--onyx-color-component-border-neutral);
  color: var(--onyx-color-text-icons-neutral-intense);
}

.bubble-copy-btn:focus-visible {
  outline: 2px solid var(--onyx-color-component-border-primary);
  outline-offset: 1px;
}

.bubble-copy-btn.is-copied {
  color: var(--onyx-color-text-icons-success-intense);
}

.bubble-text {
  word-break: break-word;
}

.bubble-thinking {
  opacity: 0.75;
  font-style: italic;
}

.markdown-body :deep(p) {
  margin: 0 0 8px 0;
}
.markdown-body :deep(p:last-child) {
  margin-bottom: 0;
}
.markdown-body :deep(h1),
.markdown-body :deep(h2),
.markdown-body :deep(h3),
.markdown-body :deep(h4) {
  margin: 10px 0 6px 0;
  font-weight: 700;
  line-height: 1.3;
}
.markdown-body :deep(h1) { font-size: 1.15rem; }
.markdown-body :deep(h2) { font-size: 1.05rem; }
.markdown-body :deep(h3) { font-size: 0.95rem; }
.markdown-body :deep(ul),
.markdown-body :deep(ol) {
  margin: 4px 0 8px 0;
  padding-left: 20px;
}
.markdown-body :deep(li) {
  margin: 2px 0;
}
.markdown-body :deep(li.task-item) {
  list-style: none;
  margin-left: -16px;
}
.markdown-body :deep(code) {
  font-family: var(--onyx-font-family-mono, 'Source Code Pro Variable', monospace);
  font-size: 0.82em;
  background: var(--onyx-color-base-background-tinted);
  padding: 1px 5px;
  border-radius: 4px;
}
.markdown-body :deep(pre) {
  margin: 8px 0;
  padding: 10px 12px;
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 6px;
  overflow-x: auto;
}
.markdown-body :deep(pre code) {
  background: transparent;
  padding: 0;
  font-size: 0.8rem;
}
.markdown-body :deep(blockquote) {
  margin: 6px 0;
  padding: 4px 10px;
  border-left: 3px solid var(--onyx-color-component-border-neutral);
  color: var(--onyx-color-text-icons-neutral-medium);
}
.markdown-body :deep(hr) {
  border: none;
  border-top: 1px solid var(--onyx-color-component-border-neutral);
  margin: 10px 0;
}
.markdown-body :deep(a) {
  color: var(--onyx-color-text-icons-primary-intense);
  text-decoration: underline;
}

.chat-placeholder {
  color: var(--onyx-color-text-icons-neutral-soft);
  font-size: 0.85rem;
  font-style: italic;
  text-align: center;
  margin: auto;
}

.context-files-bar {
  margin-bottom: 0.5rem;
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--onyx-color-base-neutral-300, #334155);
  border-radius: 0.375rem;
  background: var(--onyx-color-base-background-tinted, rgba(255, 255, 255, 0.02));
}

.context-files-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 0.75rem;
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
  margin-bottom: 0.375rem;
}

.context-files-header code {
  font-family: var(--onyx-font-family-mono);
  font-size: 0.75rem;
}

.context-files-count {
  font-weight: 600;
}

.context-files-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.context-file-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.25rem 0.5rem;
  border-radius: 0.375rem;
  border: 1px solid var(--onyx-color-component-border-neutral);
  background: var(--onyx-color-base-background-blank);
  color: inherit;
  text-decoration: none;
  font-size: 0.75rem;
}

.context-file-chip:hover {
  border-color: var(--onyx-color-base-primary-500, #3b82f6);
}

.context-file-thumb {
  width: 1.5rem;
  height: 1.5rem;
  object-fit: cover;
  border-radius: 0.25rem;
}

.context-file-badge {
  font-size: 0.625rem;
  font-weight: 600;
  padding: 0.125rem 0.25rem;
  border-radius: 0.25rem;
  background: rgba(148, 163, 184, 0.2);
}

.context-file-name {
  max-width: 12rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.context-file-size {
  color: var(--onyx-color-text-icons-neutral-medium, #94a3b8);
}

.chat-input-container {
  display: flex;
  gap: 10px;
  align-items: flex-end;
}

.chat-textarea {
  flex: 1;
  background: var(--onyx-color-base-background-tinted);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 6px;
  color: var(--onyx-color-text-icons-neutral-intense);
  padding: 8px 12px;
  font-family: inherit;
  font-size: 0.85rem;
  line-height: 1.4;
  resize: none;
  overflow-y: hidden;
  max-height: 176px;
}

.chat-textarea:focus {
  outline: none;
  border-color: var(--onyx-color-component-border-primary);
}

.chat-textarea:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.workflow-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.steering-btn {
  flex: 1 0 auto;
}

.telemetry-stats {
  display: grid;
  grid-template-columns: repeat(6, minmax(0, 1fr));
  gap: 6px;
}

.stat-card {
  background: var(--onyx-color-base-background-tinted);
  border-radius: 6px;
  padding: 6px 8px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.stat-card.highlight {
  border: 1px solid var(--onyx-color-component-border-primary);
  background: var(--onyx-color-base-background-tinted);
}

.stat-card.highlight .stat-label {
  color: var(--onyx-color-text-icons-primary-intense);
}

.stat-label {
  font-size: 0.65rem;
  color: var(--onyx-color-text-icons-neutral-soft);
  text-transform: uppercase;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.stat-value {
  font-size: 0.95rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  color: var(--onyx-color-text-icons-neutral-intense);
}

.telemetry-events-header {
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--onyx-color-text-icons-neutral-soft);
  text-transform: uppercase;
  flex-shrink: 0;
}

.telemetry-log {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  background: var(--onyx-color-base-background-tinted);
  border-radius: 6px;
  padding: 6px 8px;
  display: flex;
  flex-direction: column;
  gap: 3px;
  font-family: var(--onyx-font-family-mono);
  font-size: 0.75rem;
}

.telemetry-item {
  display: flex;
  gap: 8px;
  color: var(--onyx-color-text-icons-neutral-medium);
  border-radius: 4px;
  padding: 2px 4px;
  transition: background-color 0.25s ease;
}

.telemetry-item.is-highlighted {
  background: var(--onyx-color-base-warning-200, rgba(245, 158, 11, 0.2));
}

.ev-tool {
  color: var(--onyx-color-text-icons-primary-intense);
  font-weight: 600;
}

.ev-phase {
  color: var(--onyx-color-text-icons-neutral-soft);
}

.ev-payload {
  color: var(--onyx-color-text-icons-neutral-soft);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.no-events {
  color: var(--onyx-color-text-icons-neutral-soft);
  font-style: italic;
  font-size: 0.8rem;
}

.verify-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  flex-shrink: 0;
}

.verify-terminal {
  flex: 1;
  min-height: 0;
  background: var(--onyx-color-base-background-tinted);
  border-radius: 6px;
  padding: 8px 10px;
  font-family: var(--onyx-font-family-mono);
  font-size: 0.78rem;
  color: var(--onyx-color-text-icons-neutral-intense);
  overflow-y: auto;
  white-space: pre-wrap;
  margin: 0;
}

.modal-backdrop {
  position: fixed;
  inset: 0;
  background: var(--onyx-color-component-opacity-backdrop-medium, rgba(0, 0, 0, 0.7));
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
  padding: 20px;
}

.verify-modal-dialog {
  background: var(--onyx-color-base-background-blank);
  border: 1px solid var(--onyx-color-component-border-neutral);
  border-radius: 12px;
  width: 92vw;
  height: 88vh;
  display: flex;
  flex-direction: column;
  padding: 18px 20px;
  gap: 14px;
}

.verify-modal-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--onyx-color-component-border-neutral);
}

.verify-terminal-full {
  flex: 1;
  min-height: 0;
  background: var(--onyx-color-base-background-tinted);
  border-radius: 8px;
  padding: 14px 16px;
  font-family: var(--onyx-font-family-mono);
  font-size: 0.85rem;
  line-height: 1.5;
  color: var(--onyx-color-text-icons-neutral-intense);
  overflow-y: auto;
  white-space: pre-wrap;
  margin: 0;
}
</style>
