/**
 * Visibility and dismissal rules for the offline-mode onboarding in the
 * installed PWA. The onboarding is shown only while the user has no saved
 * offline copy; "В следующий раз" snoozes it for the current app session,
 * while "Настрою сам" stops automatic prompts for this user and device.
 */
export interface OnboardingStorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export interface OfflineOnboardingEnvironment {
  isStandalone: boolean;
  isOnline: boolean;
  hasSavedCopy: boolean;
  hasCollections: boolean;
  permanentlyDismissed: boolean;
  snoozedForSession: boolean;
  preview: boolean;
}

export function offlineOnboardingKeys(instanceId: string, principalId: string) {
  const scope = `${encodeURIComponent(instanceId)}/${encodeURIComponent(principalId)}`;
  return {
    permanent: `homebox/offline/onboarding/${scope}`,
    session: `homebox/offline/onboarding-session/${scope}`,
  } as const;
}

export function isStandalonePwa(
  matchMedia: ((query: string) => { matches: boolean }) | undefined = typeof window !== "undefined" &&
  typeof window.matchMedia === "function"
    ? window.matchMedia.bind(window)
    : undefined,
  navigatorStandalone: boolean | undefined = typeof navigator !== "undefined"
    ? (navigator as Navigator & { standalone?: boolean }).standalone
    : undefined
): boolean {
  if (navigatorStandalone === true) {
    return true;
  }
  if (!matchMedia) {
    return false;
  }
  try {
    return matchMedia("(display-mode: standalone)").matches;
  } catch {
    return false;
  }
}

export function shouldShowOfflineOnboarding(environment: OfflineOnboardingEnvironment): boolean {
  if (!environment.hasCollections) {
    return false;
  }
  if (environment.preview) {
    return true;
  }
  return (
    environment.isStandalone &&
    environment.isOnline &&
    !environment.hasSavedCopy &&
    !environment.permanentlyDismissed &&
    !environment.snoozedForSession
  );
}

function safeStorage(storage: OnboardingStorageLike | null | undefined): OnboardingStorageLike | null {
  return storage ?? null;
}

export function isOfflineOnboardingPermanentlyDismissed(
  key: string,
  storage: OnboardingStorageLike | null | undefined = typeof localStorage !== "undefined" ? localStorage : null
): boolean {
  const safe = safeStorage(storage);
  if (!safe) return false;
  try {
    return safe.getItem(key) === "dismissed";
  } catch {
    return false;
  }
}

export function isOfflineOnboardingSnoozedForSession(
  key: string,
  storage: OnboardingStorageLike | null | undefined = typeof sessionStorage !== "undefined" ? sessionStorage : null
): boolean {
  const safe = safeStorage(storage);
  if (!safe) return false;
  try {
    return safe.getItem(key) === "snoozed";
  } catch {
    return false;
  }
}

export function dismissOfflineOnboardingForever(
  key: string,
  storage: OnboardingStorageLike | null | undefined = typeof localStorage !== "undefined" ? localStorage : null
): void {
  const safe = safeStorage(storage);
  if (!safe) return;
  try {
    safe.setItem(key, "dismissed");
  } catch {
    // Storage can be unavailable in private modes; the onboarding still closes.
  }
}

export function snoozeOfflineOnboardingForSession(
  key: string,
  storage: OnboardingStorageLike | null | undefined = typeof sessionStorage !== "undefined" ? sessionStorage : null
): void {
  const safe = safeStorage(storage);
  if (!safe) return;
  try {
    safe.setItem(key, "snoozed");
  } catch {
    // Storage can be unavailable in private modes; the onboarding still closes.
  }
}
