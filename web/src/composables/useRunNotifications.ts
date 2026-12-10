import { ref, onUnmounted } from 'vue';
import type { GlobalNotificationEvent } from '../types';

const STORAGE_KEY = 'dxc.osNotificationsEnabled';

export type NotificationPermissionState = NotificationPermission | 'unsupported';

export interface UseRunNotificationsOptions {
  onRunAttention?: (ev: GlobalNotificationEvent) => void;
  onSelectRun?: (runId: string) => void;
  onBlocked?: (reason: 'denied' | 'unsupported') => void;
}

function isNotificationSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    'Notification' in window &&
    window.isSecureContext
  );
}

function readStoredEnabled(): boolean {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === null) return true;
    return raw === 'true';
  } catch {
    return true;
  }
}

function writeStoredEnabled(val: boolean): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, String(val));
  } catch {
    // Ignore storage quota or privacy mode errors.
  }
}

function formatNotificationContent(ev: GlobalNotificationEvent): {
  title: string;
  body: string;
} {
  const runLabel = ev.run_title?.trim() || ev.run_id;
  const projectPrefix = ev.project_name ? `${ev.project_name}: ` : '';

  switch (ev.kind) {
    case 'spec_question':
      return {
        title: `Input Needed - ${projectPrefix}${runLabel}`,
        body: 'Spec agent is waiting for your answer.',
      };
    case 'plan_ready':
      return {
        title: `Plan Ready - ${projectPrefix}${runLabel}`,
        body: ev.plan_path
          ? `Review ${ev.plan_path} and approve to start the pipeline.`
          : 'Spec agent produced a plan ready for approval.',
      };
    case 'run_completed':
      return {
        title: `Run Completed - ${projectPrefix}${runLabel}`,
        body: ev.branch
          ? `Pipeline finished on branch ${ev.branch}.`
          : 'All enabled workflow phases completed.',
      };
    case 'run_failed':
      return {
        title: `Run Failed - ${projectPrefix}${runLabel}`,
        body: ev.message?.trim() || 'Pipeline reached a terminal failure.',
      };
  }
}

export function useRunNotifications(options: UseRunNotificationsOptions = {}) {
  const permission = ref<NotificationPermissionState>(
    isNotificationSupported() ? Notification.permission : 'unsupported',
  );
  const enabled = ref<boolean>(readStoredEnabled());

  let eventSource: EventSource | null = null;

  function syncPermission(): NotificationPermissionState {
    const next: NotificationPermissionState = isNotificationSupported()
      ? Notification.permission
      : 'unsupported';
    permission.value = next;
    return next;
  }

  function showOSNotification(ev: GlobalNotificationEvent): void {
    if (!isNotificationSupported()) return;
    if (syncPermission() !== 'granted' || !enabled.value) return;

    const { title, body } = formatNotificationContent(ev);
    const tag = `dxc-${ev.run_id}-${ev.kind}-${ev.timestamp}`;

    if ('serviceWorker' in navigator) {
      navigator.serviceWorker
        .getRegistration()
        .then((registration) => {
          if (registration && 'showNotification' in registration) {
            return registration.showNotification(title, {
              body,
              tag,
              icon: '/icons/icon-192.png',
              data: { runId: ev.run_id },
            });
          }
          showFallbackNotification(title, body, tag, ev.run_id);
          return undefined;
        })
        .catch(() => {
          showFallbackNotification(title, body, tag, ev.run_id);
        });
      return;
    }

    showFallbackNotification(title, body, tag, ev.run_id);
  }

  function showFallbackNotification(
    title: string,
    body: string,
    tag: string,
    runId: string,
  ): void {
    const notification = new Notification(title, {
      body,
      tag,
      icon: '/icons/icon-192.png',
    });
    notification.onclick = () => {
      try {
        window.focus();
      } catch {
        // Ignore focus errors in restricted contexts.
      }
      options.onSelectRun?.(runId);
      notification.close();
    };
  }

  function handleServiceWorkerMessage(event: MessageEvent): void {
    const payload = event.data as { type?: string; runId?: string } | undefined;
    if (payload?.type === 'dxc:select-run' && payload.runId) {
      options.onSelectRun?.(payload.runId);
    }
  }

  if (typeof navigator !== 'undefined' && 'serviceWorker' in navigator) {
    navigator.serviceWorker.addEventListener('message', handleServiceWorkerMessage);
    onUnmounted(() => {
      navigator.serviceWorker.removeEventListener('message', handleServiceWorkerMessage);
    });
  }

  function connect(): void {
    if (eventSource || typeof EventSource === 'undefined') return;
    eventSource = new EventSource('/api/events');
    eventSource.onmessage = (msg: MessageEvent) => {
      try {
        const ev = JSON.parse(msg.data) as GlobalNotificationEvent;
        if (ev && ev.type === 'notification' && ev.run_id) {
          options.onRunAttention?.(ev);
          showOSNotification(ev);
        }
      } catch {
        // Ignore malformed SSE payloads.
      }
    };
  }

  function disconnect(): void {
    if (eventSource) {
      eventSource.close();
      eventSource = null;
    }
  }

  async function toggleNotifications(): Promise<void> {
    const current = syncPermission();
    if (current === 'unsupported') {
      options.onBlocked?.('unsupported');
      return;
    }
    if (current === 'denied') {
      options.onBlocked?.('denied');
      return;
    }
    if (current === 'default') {
      const result = await Notification.requestPermission();
      permission.value = result;
      if (result === 'granted') {
        enabled.value = true;
        writeStoredEnabled(true);
      } else if (result === 'denied') {
        options.onBlocked?.('denied');
      }
      return;
    }
    enabled.value = !enabled.value;
    writeStoredEnabled(enabled.value);
  }

  onUnmounted(() => {
    disconnect();
  });

  return {
    permission,
    enabled,
    connect,
    disconnect,
    toggleNotifications,
  };
}
