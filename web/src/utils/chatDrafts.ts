const CHAT_DRAFT_KEY_PREFIX = 'dxc.chatDraft:';

function getStorage(): Storage | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) {
      return null;
    }
    return window.localStorage;
  } catch {
    return null;
  }
}

export function getChatDraft(runId: string): string {
  if (!runId) {
    return '';
  }
  const storage = getStorage();
  if (!storage) {
    return '';
  }
  try {
    return storage.getItem(`${CHAT_DRAFT_KEY_PREFIX}${runId}`) ?? '';
  } catch {
    return '';
  }
}

export function setChatDraft(runId: string, value: string): void {
  if (!runId) {
    return;
  }
  const storage = getStorage();
  if (!storage) {
    return;
  }
  try {
    const key = `${CHAT_DRAFT_KEY_PREFIX}${runId}`;
    if (value.length === 0) {
      storage.removeItem(key);
    } else {
      storage.setItem(key, value);
    }
  } catch {
    // Ignore storage quota or privacy mode errors
  }
}

export function clearChatDraft(runId: string): void {
  if (!runId) {
    return;
  }
  const storage = getStorage();
  if (!storage) {
    return;
  }
  try {
    storage.removeItem(`${CHAT_DRAFT_KEY_PREFIX}${runId}`);
  } catch {
    // Ignore storage access errors
  }
}

export function pruneChatDrafts(validRunIds: Iterable<string>): void {
  const storage = getStorage();
  if (!storage) {
    return;
  }
  try {
    const validSet = new Set(validRunIds);
    const keysToRemove: string[] = [];
    for (let i = 0; i < storage.length; i += 1) {
      const key = storage.key(i);
      if (key && key.startsWith(CHAT_DRAFT_KEY_PREFIX)) {
        const runId = key.slice(CHAT_DRAFT_KEY_PREFIX.length);
        if (!validSet.has(runId)) {
          keysToRemove.push(key);
        }
      }
    }
    for (const key of keysToRemove) {
      storage.removeItem(key);
    }
  } catch {
    // Ignore storage access errors
  }
}
