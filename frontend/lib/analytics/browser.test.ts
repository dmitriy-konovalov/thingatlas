import { afterEach, describe, expect, test, vi } from "vitest";
import {
  cleanupYandexMetrikaBrowser,
  ensureYandexMetrika,
  isYandexMetrikaLoaded,
  pauseYandexMetrika,
  resumeYandexMetrika,
  sendYandexMetrikaHit,
} from "./browser";

class FakeStorage implements Storage {
  private values = new Map<string, string>();
  get length() {
    return this.values.size;
  }
  clear() {
    this.values.clear();
  }
  getItem(key: string) {
    return this.values.get(key) ?? null;
  }
  key(index: number) {
    return [...this.values.keys()][index] ?? null;
  }
  removeItem(key: string) {
    this.values.delete(key);
  }
  setItem(key: string, value: string) {
    this.values.set(key, value);
  }
}

function installBrowser() {
  const localStorage = new FakeStorage();
  const sessionStorage = new FakeStorage();
  localStorage.setItem("_ym_uid", "old");
  localStorage.setItem("yandex_shared", "old");
  localStorage.setItem("unrelated", "keep");
  sessionStorage.setItem("_ym_d", "old");
  sessionStorage.setItem("unrelated_session", "keep");
  const appended: Array<{ src: string; async: boolean }> = [];
  let cookieValue = "_ym_uid=old; _ym_custom=old";
  const cookieAssignments: string[] = [];
  const attributes: Record<string, string> = {};
  const document = {
    documentElement: {
      setAttribute(name: string, value: string) {
        attributes[name] = value;
      },
    },
    head: {
      appendChild(element: { src: string; async: boolean }) {
        appended.push(element);
      },
    },
    createElement() {
      return { src: "", async: false };
    },
    querySelector() {
      return appended.length > 0 ? appended[0] : null;
    },
  };
  Object.defineProperty(document, "cookie", {
    get: () => cookieValue,
    set: (value: string) => {
      cookieAssignments.push(value);
      cookieValue = value;
    },
  });
  const window = {
    localStorage,
    sessionStorage,
    location: { pathname: "/home" },
  } as unknown as Window & typeof globalThis;
  vi.stubGlobal("window", window);
  vi.stubGlobal("document", document);
  return {
    window,
    appended,
    cookieAssignments,
    attributes,
    localStorage,
    sessionStorage,
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Yandex Metrika browser runtime", () => {
  test("loads tag.js and initializes one counter with Webvisor off and a normalized path", () => {
    const { window, appended } = installBrowser();
    expect(isYandexMetrikaLoaded()).toBe(false);
    expect(
      ensureYandexMetrika(
        12345678,
        "11111111-1111-4111-8111-111111111111",
        "/collections/5b7d2e01-7a0b-4f38-a3a4-8b6cbf2e5e91?email=user@example.test"
      )
    ).toBe(true);
    expect(appended).toEqual([{ src: "https://mc.yandex.ru/metrika/tag.js", async: true }]);
    const queue = (window.ym as unknown as { a: unknown[][] }).a;
    expect(queue).toEqual([
      [
        12345678,
        "init",
        {
          defer: true,
          clickmap: true,
          trackLinks: true,
          accurateTrackBounce: true,
          webvisor: false,
        },
      ],
      [12345678, "hit", "/collections/:id"],
    ]);
    expect(isYandexMetrikaLoaded()).toBe(true);

    expect(sendYandexMetrikaHit(12345678, "/item/22222222-2222-4222-8222-222222222222?x=1")).toBe(true);
    expect(queue.at(-1)).toEqual([12345678, "hit", "/item/:id"]);
  });

  test("pauses on sensitive routes, resumes, and never sends hits while paused", () => {
    const { window } = installBrowser();
    ensureYandexMetrika(12345678, undefined, "/home");
    const queue = (window.ym as unknown as { a: unknown[][] }).a;
    pauseYandexMetrika();
    expect(queue.at(-1)).toEqual([12345678, "destruct"]);
    expect(isYandexMetrikaLoaded()).toBe(false);
    expect(sendYandexMetrikaHit(12345678, "/home")).toBe(false);
    const before = queue.length;
    resumeYandexMetrika();
    expect(sendYandexMetrikaHit(12345678, "/home")).toBe(false);
    expect(queue.length).toBe(before);
    ensureYandexMetrika(12345678, undefined, "/items");
    expect(queue.at(-2)).toEqual([
      12345678,
      "init",
      {
        defer: true,
        clickmap: true,
        trackLinks: true,
        accurateTrackBounce: true,
        webvisor: false,
      },
    ]);
    expect(queue.at(-1)).toEqual([12345678, "hit", "/items"]);
  });

  test("cleans accessible Metrika cookies and storage keys on host and parent domain", () => {
    const { cookieAssignments, localStorage, sessionStorage, attributes } = installBrowser();
    cleanupYandexMetrikaBrowser(".thingatlas.ru");
    expect(localStorage.getItem("_ym_uid")).toBeNull();
    expect(localStorage.getItem("yandex_shared")).toBe("old");
    expect(localStorage.getItem("unrelated")).toBe("keep");
    expect(sessionStorage.getItem("_ym_d")).toBeNull();
    expect(sessionStorage.getItem("unrelated_session")).toBe("keep");
    expect(
      cookieAssignments.some(
        value => value.startsWith("_ym_uid=;") && value.includes("Max-Age=0") && !value.includes("Domain=")
      )
    ).toBe(true);
    expect(
      cookieAssignments.some(value => value.startsWith("_ym_uid=;") && value.includes("Domain=.thingatlas.ru"))
    ).toBe(true);
    expect(cookieAssignments.some(value => value.startsWith("_ym_custom=;"))).toBe(true);
    expect(attributes["data-analytics"]).toBe("off");
  });
});
