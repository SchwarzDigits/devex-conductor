import { computed, onMounted, onUnmounted, ref, watch } from 'vue';
import { useThemeTransition, type ColorSchemeValue } from 'sit-onyx';

export type ColorSchemePreference = ColorSchemeValue;

const STORAGE_KEY = 'dxc:color-scheme';
const DARK_THEME_COLOR = '#081723';
const LIGHT_THEME_COLOR = '#ffffff';

function readStoredPreference(): ColorSchemePreference {
  if (typeof window === 'undefined') return 'auto';
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === 'auto' || raw === 'light' || raw === 'dark') {
      return raw;
    }
  } catch {
    // Ignore storage access errors.
  }
  return 'auto';
}

function getSystemDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true;
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

const preference = ref<ColorSchemePreference>(readStoredPreference());
const systemPrefersDark = ref<boolean>(getSystemDark());

let mediaQuery: MediaQueryList | null = null;
let listenerCount = 0;

function handleMediaChange(event: MediaQueryListEvent): void {
  systemPrefersDark.value = event.matches;
}

function applyThemeToDocument(resolved: 'light' | 'dark'): void {
  if (typeof document === 'undefined') return;
  const isDark = resolved === 'dark';
  document.documentElement.classList.toggle('dark', isDark);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', isDark ? DARK_THEME_COLOR : LIGHT_THEME_COLOR);
  }
}

export function useColorScheme() {
  const resolvedScheme = computed<'light' | 'dark'>(() => {
    if (preference.value === 'auto') {
      return systemPrefersDark.value ? 'dark' : 'light';
    }
    return preference.value;
  });

  useThemeTransition(resolvedScheme);

  watch(
    resolvedScheme,
    (resolved) => {
      applyThemeToDocument(resolved);
    },
    { immediate: true },
  );

  watch(preference, (next) => {
    if (typeof window === 'undefined') return;
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // Ignore storage access errors.
    }
  });

  onMounted(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    if (listenerCount === 0) {
      mediaQuery = window.matchMedia('(prefers-color-scheme: dark)');
      systemPrefersDark.value = mediaQuery.matches;
      mediaQuery.addEventListener('change', handleMediaChange);
    }
    listenerCount += 1;
  });

  onUnmounted(() => {
    listenerCount = Math.max(0, listenerCount - 1);
    if (listenerCount === 0 && mediaQuery) {
      mediaQuery.removeEventListener('change', handleMediaChange);
      mediaQuery = null;
    }
  });

  function cyclePreference(): void {
    if (preference.value === 'auto') {
      preference.value = 'light';
    } else if (preference.value === 'light') {
      preference.value = 'dark';
    } else {
      preference.value = 'auto';
    }
  }

  return {
    preference,
    resolvedScheme,
    cyclePreference,
  };
}
