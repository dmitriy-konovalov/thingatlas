import { afterEach, describe, expect, test, vi } from "vitest";
import { createSSRApp, defineComponent, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { createI18n } from "vue-i18n";
import { HistoryKind, HistorySource, type EntityHistoryEvent } from "~~/lib/api/types/data-contracts";
import en from "../../locales/en.json";
import ru from "../../locales/ru.json";
import russianOverrides from "../../localization/ru.json";
import englishOverrides from "../../localization/en.json";
import { mergeCatalogs } from "../../test/support/locale-catalogs";
import History from "./History.vue";

type HistoryReaderMock = {
  getMode: () => string;
  history: {
    get: ReturnType<typeof vi.fn>;
    info: ReturnType<typeof vi.fn>;
  };
};

const reader = vi.hoisted<HistoryReaderMock>(() => ({
  getMode: () => "local",
  history: {
    get: vi.fn(),
    info: vi.fn(),
  },
}));

vi.mock("~/composables/use-collection-reader", () => ({
  useCollectionReader: () => reader,
}));
vi.mock("~/composables/use-offline-view-version", () => ({
  useOfflineRefresh: () => {},
}));
vi.mock("~/components/global/DateTime.vue", () => ({
  default: { name: "DateTimeStub", props: ["date", "format", "datetimeType"], render: () => null },
}));
vi.mock("~/components/Entity/HistoryValue.vue", () => ({
  default: { name: "HistoryValueStub", props: ["fieldKey", "value"], render: () => null },
}));

const catalogs = {
  ru: mergeCatalogs(ru, russianOverrides),
  en: mergeCatalogs(en, englishOverrides),
};

function testIds(html: string): string[] {
  return [...html.matchAll(/data-testid="([^"]+)"/g)].map(match => match[1] ?? "");
}

function hasTestId(html: string, testId: string): boolean {
  return html.includes(`data-testid="${testId}"`);
}

function historyEvent(overrides: Partial<EntityHistoryEvent>): EntityHistoryEvent {
  return {
    id: "event-1",
    revisionId: "revision-1",
    occurredAt: "2026-12-20T12:00:00Z",
    kind: "moved",
    source: "web",
    actor: { id: "user-1", name: "Алиса", kind: "user" },
    payload: {},
    ...overrides,
  } as EntityHistoryEvent;
}

const attic = { id: "88888888-8888-4888-8888-888888888888", name: "Чердак" };
const shelf = { id: "77777777-7777-4777-8777-777777777777", name: "Полка" };

const offlineWindow = { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated: true };

async function renderHistory(): Promise<string> {
  const app = createSSRApp(
    defineComponent({
      render: () => h(History, { entityId: "entity-1" }),
    })
  );
  app.mixin({
    serverPrefetch() {
      return new Promise(resolve => setTimeout(resolve, 0));
    },
  });
  app.use(
    createI18n({
      legacy: false,
      locale: "ru",
      fallbackLocale: "en",
      messages: catalogs as never,
    })
  );
  return renderToString(app);
}

afterEach(() => {
  reader.getMode = () => "local";
  reader.history.get.mockReset();
  reader.history.info.mockReset();
});

describe("Entity history", () => {
  test("renders deduplicated placement fields and puts the offline window notice after the timeline and load more", async () => {
    reader.history.get.mockResolvedValue({
      error: false,
      data: {
        items: [
          historyEvent({
            id: "event-move",
            payload: {
              from: { location: attic, parent: shelf },
              to: { location: attic, parent: attic },
            },
          }),
          historyEvent({
            id: "event-created",
            revisionId: "revision-created",
            kind: HistoryKind.HistoryKindCreated,
            payload: { location: attic, parent: attic, sourceEntity: shelf },
          }),
        ],
        nextCursor: "page-2",
      },
    });
    reader.history.info.mockResolvedValue({ offline: true, available: true, window: offlineWindow });

    const html = await renderHistory();

    expect(hasTestId(html, "history-online-only")).toBe(false);
    expect(hasTestId(html, "history-timeline")).toBe(true);
    expect(hasTestId(html, "history-load-more")).toBe(true);
    expect(hasTestId(html, "history-offline-window")).toBe(true);
    expect(html).toContain('data-truncated="true"');
    expect(html).toContain("В офлайн-режиме доступна история за последние 12 месяцев");

    const ids = testIds(html);
    expect(ids.indexOf("history-timeline")).toBeGreaterThanOrEqual(0);
    expect(ids.indexOf("history-load-more")).toBeGreaterThan(ids.indexOf("history-timeline"));
    expect(ids.indexOf("history-offline-window")).toBeGreaterThan(ids.indexOf("history-load-more"));

    // Moved from a distinct pair keeps both fields; moved to the same object drops the duplicate parent.
    expect(hasTestId(html, "history-move-from-location")).toBe(true);
    expect(hasTestId(html, "history-move-from-parent")).toBe(true);
    expect(hasTestId(html, "history-move-to-location")).toBe(true);
    expect(hasTestId(html, "history-move-to-parent")).toBe(false);
    expect(html).toContain("Полка");
    expect(html).toContain("Чердак");

    // Created rows drop the duplicate parent but keep the source entity row.
    expect(hasTestId(html, "history-created-location")).toBe(true);
    expect(hasTestId(html, "history-created-parent")).toBe(false);
    expect(hasTestId(html, "history-created-sourceEntity")).toBe(true);
  });

  test("labels the application source and legacy offline events as Приложение", async () => {
    reader.history.get.mockResolvedValue({
      error: false,
      data: {
        items: [
          historyEvent({ id: "event-app", revisionId: "revision-shared", source: HistorySource.HistorySourceApp }),
          historyEvent({
            id: "event-legacy",
            revisionId: "revision-shared",
            source: "offline" as EntityHistoryEvent["source"],
          }),
        ],
        nextCursor: null,
      },
    });
    reader.history.info.mockResolvedValue({ offline: false, available: true, window: null });

    const html = await renderHistory();

    expect(html).toContain("Приложение");
    expect(html).not.toContain("Офлайн");
    expect(html).toContain('data-source="app"');
    expect(html.match(/data-testid="history-group"/g)).toHaveLength(1);
  });

  test("puts the offline window notice after the empty state", async () => {
    reader.history.get.mockResolvedValue({ error: false, data: { items: [], nextCursor: null } });
    reader.history.info.mockResolvedValue({ offline: true, available: true, window: offlineWindow });

    const html = await renderHistory();

    expect(hasTestId(html, "history-timeline")).toBe(false);
    expect(hasTestId(html, "history-empty")).toBe(true);
    expect(hasTestId(html, "history-offline-window")).toBe(true);
    const ids = testIds(html);
    expect(ids.indexOf("history-offline-window")).toBeGreaterThan(ids.indexOf("history-empty"));
  });

  test("keeps the online-only notice instead of the offline window notice", async () => {
    reader.history.get.mockResolvedValue({ error: false, data: { items: [], nextCursor: null } });
    reader.history.info.mockResolvedValue({ offline: true, available: false, window: null });

    const html = await renderHistory();

    expect(hasTestId(html, "history-online-only")).toBe(true);
    expect(hasTestId(html, "history-offline-window")).toBe(false);
    expect(hasTestId(html, "history-empty")).toBe(false);
    expect(hasTestId(html, "history-timeline")).toBe(false);
  });

  test("does not show the offline window notice online", async () => {
    reader.getMode = () => "online";
    reader.history.get.mockResolvedValue({
      error: false,
      data: {
        items: [
          historyEvent({
            id: "event-move",
            payload: {
              from: { location: null, parent: null },
              to: { location: attic, parent: shelf },
            },
          }),
        ],
        nextCursor: null,
      },
    });
    reader.history.info.mockResolvedValue({ offline: false, available: true, window: null });

    const html = await renderHistory();

    expect(hasTestId(html, "history-timeline")).toBe(true);
    expect(hasTestId(html, "history-offline-window")).toBe(false);
    expect(hasTestId(html, "history-online-only")).toBe(false);
    expect(hasTestId(html, "history-move-to-location")).toBe(true);
    expect(hasTestId(html, "history-move-to-parent")).toBe(true);
  });
});
