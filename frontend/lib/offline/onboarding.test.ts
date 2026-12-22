import { describe, expect, test } from "vitest";
import {
  dismissOfflineOnboardingForever,
  isOfflineOnboardingPermanentlyDismissed,
  isOfflineOnboardingSnoozedForSession,
  isStandalonePwa,
  offlineOnboardingKeys,
  shouldShowOfflineOnboarding,
  snoozeOfflineOnboardingForSession,
  type OnboardingStorageLike,
} from "./onboarding";

function memoryStorage(): OnboardingStorageLike & { values: Map<string, string> } {
  const values = new Map<string, string>();
  return {
    values,
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => {
      values.set(key, value);
    },
    removeItem: key => {
      values.delete(key);
    },
  };
}

const ready = {
  isStandalone: true,
  isOnline: true,
  hasSavedCopy: false,
  hasCollections: true,
  permanentlyDismissed: false,
  snoozedForSession: false,
  preview: false,
};

describe("offline onboarding visibility", () => {
  test("shows in the installed PWA before the first offline copy exists", () => {
    expect(shouldShowOfflineOnboarding(ready)).toBe(true);
  });

  test("stays hidden in a browser tab, offline, with a saved copy or without collections", () => {
    expect(shouldShowOfflineOnboarding({ ...ready, isStandalone: false })).toBe(false);
    expect(shouldShowOfflineOnboarding({ ...ready, isOnline: false })).toBe(false);
    expect(shouldShowOfflineOnboarding({ ...ready, hasSavedCopy: true })).toBe(false);
    expect(shouldShowOfflineOnboarding({ ...ready, hasCollections: false })).toBe(false);
  });

  test("never shows without a collection, even in preview", () => {
    expect(shouldShowOfflineOnboarding({ ...ready, hasCollections: false, preview: true })).toBe(false);
  });

  test("respects both dismissal choices and a forced preview", () => {
    expect(shouldShowOfflineOnboarding({ ...ready, permanentlyDismissed: true })).toBe(false);
    expect(shouldShowOfflineOnboarding({ ...ready, snoozedForSession: true })).toBe(false);
    expect(
      shouldShowOfflineOnboarding({
        ...ready,
        isStandalone: false,
        hasSavedCopy: true,
        permanentlyDismissed: true,
        preview: true,
      })
    ).toBe(true);
  });

  test("detects standalone display mode and iOS navigator.standalone", () => {
    expect(isStandalonePwa(() => ({ matches: true }), false)).toBe(true);
    expect(isStandalonePwa(() => ({ matches: false }), true)).toBe(true);
    expect(isStandalonePwa(() => ({ matches: false }), false)).toBe(false);
    expect(isStandalonePwa(undefined, undefined)).toBe(false);
  });
});

describe("offline onboarding dismissal storage", () => {
  test("snoozes only the current session and keeps the permanent opt-out separate", () => {
    const session = memoryStorage();
    const permanent = memoryStorage();
    const keys = offlineOnboardingKeys("https://app.example", "user-1");

    expect(isOfflineOnboardingSnoozedForSession(keys.session, session)).toBe(false);
    snoozeOfflineOnboardingForSession(keys.session, session);
    expect(isOfflineOnboardingSnoozedForSession(keys.session, session)).toBe(true);
    expect(isOfflineOnboardingPermanentlyDismissed(keys.permanent, permanent)).toBe(false);

    dismissOfflineOnboardingForever(keys.permanent, permanent);
    expect(isOfflineOnboardingPermanentlyDismissed(keys.permanent, permanent)).toBe(true);
    expect(permanent.values.size).toBe(1);
  });

  test("scopes keys by instance and principal", () => {
    expect(offlineOnboardingKeys("https://a.example", "user-1").permanent).not.toBe(
      offlineOnboardingKeys("https://a.example", "user-2").permanent
    );
    expect(offlineOnboardingKeys("https://a.example", "user-1").session).not.toBe(
      offlineOnboardingKeys("https://b.example", "user-1").session
    );
  });
});
