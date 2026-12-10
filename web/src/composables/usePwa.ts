import { computed, ref } from 'vue';

interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>;
}

const deferredPrompt = ref<BeforeInstallPromptEvent | null>(null);
const isInstalled = ref(false);
const isOffline = ref(typeof navigator !== 'undefined' ? !navigator.onLine : false);
let initialized = false;

export function registerPwa(): void {
  if (initialized || typeof window === 'undefined') {
    return;
  }
  initialized = true;

  const isStandalone =
    window.matchMedia?.('(display-mode: standalone)').matches ||
    Boolean((window.navigator as Navigator & { standalone?: boolean }).standalone);
  if (isStandalone) {
    isInstalled.value = true;
  }

  window.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault();
    deferredPrompt.value = event as BeforeInstallPromptEvent;
  });

  window.addEventListener('appinstalled', () => {
    isInstalled.value = true;
    deferredPrompt.value = null;
  });

  window.addEventListener('online', () => {
    isOffline.value = false;
  });

  window.addEventListener('offline', () => {
    isOffline.value = true;
  });

  if ('serviceWorker' in navigator) {
    window.addEventListener('load', () => {
      navigator.serviceWorker.register('/sw.js').catch(() => {
        // Ignore registration errors in unsupported or restricted contexts.
      });
    });
  }
}

export function usePwa() {
  registerPwa();

  const canInstall = computed(() => !isInstalled.value && deferredPrompt.value !== null);

  async function promptInstall(): Promise<boolean> {
    const promptEvent = deferredPrompt.value;
    if (!promptEvent) {
      return false;
    }
    await promptEvent.prompt();
    const { outcome } = await promptEvent.userChoice;
    deferredPrompt.value = null;
    if (outcome === 'accepted') {
      isInstalled.value = true;
      return true;
    }
    return false;
  }

  return {
    canInstall,
    isInstalled,
    isOffline,
    promptInstall,
  };
}
