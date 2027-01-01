import { createSSRApp, defineComponent, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { createI18n } from "vue-i18n";
import { describe, expect, test, vi } from "vitest";
import Tabs from "./Tabs.vue";
import { itemTabs, locationTabs, type EntityTab } from "~/lib/entity-tabs";
import en from "../../locales/en.json";
import ru from "../../locales/ru.json";
import englishOverrides from "../../localization/en.json";
import russianOverrides from "../../localization/ru.json";

function mergeCatalogs(base: object, overrides: object): Record<string, unknown> {
  const merged: Record<string, unknown> = { ...base };
  for (const [key, value] of Object.entries(overrides)) {
    const current = merged[key];
    merged[key] =
      typeof value === "object" && value !== null && typeof current === "object" && current !== null
        ? mergeCatalogs(current, value)
        : value;
  }
  return merged;
}

const catalogs = {
  ru: mergeCatalogs(ru, russianOverrides),
  en: mergeCatalogs(en, englishOverrides),
};

function linkTags(html: string): Array<{ id: string; attrs: string; label: string }> {
  return [...html.matchAll(/<a\b([^>]*data-tab-id="([^"]+)"[^>]*)>([\s\S]*?)<\/a>/g)].map(match => ({
    attrs: match[1] ?? "",
    id: match[2] ?? "",
    label: (match[3] ?? "")
      .replace(/<!--.*?-->/g, "")
      .replace(/<[^>]+>/g, "")
      .trim(),
  }));
}

async function renderTabs(tabs: EntityTab[], path: string, locale = "ru"): Promise<string> {
  vi.stubGlobal("useRoute", () => ({ path }));
  const app = createSSRApp(
    defineComponent({
      render: () => h(Tabs, { tabs }),
    })
  );
  app.use(
    createI18n({
      legacy: false,
      locale,
      fallbackLocale: "en",
      messages: catalogs as never,
    })
  );
  app.component(
    "NuxtLink",
    defineComponent({
      props: { to: { type: String, required: true } },
      setup(props, { slots, attrs }) {
        return () => h("a", { href: props.to, ...attrs }, slots.default?.());
      },
    })
  );
  return renderToString(app);
}

describe("Entity tabs", () => {
  test("renders item tabs in the agreed order with the route-determined active tab", async () => {
    const html = await renderTabs(itemTabs("item-1", false), "/item/item-1/history");
    const links = linkTags(html);

    expect(links.map(link => link.id)).toEqual(["details", "maintenance", "edit", "history"]);
    expect(links.map(link => link.label)).toEqual(["Подробности", "Обслуживание", "Редактировать", "История"]);
    expect(links.map(link => link.attrs.match(/href="([^"]+)"/)?.[1])).toEqual([
      "/item/item-1",
      "/item/item-1/maintenance",
      "/item/item-1/edit",
      "/item/item-1/history",
    ]);
    expect(links.find(link => link.id === "history")?.attrs).toContain('aria-current="page"');
    expect(links.filter(link => link.attrs.includes('aria-current="page"'))).toHaveLength(1);
    expect(html).toContain('aria-label="Разделы карточки"');
    expect(html).toContain("grid-cols-2");
    expect(links.some(link => link.attrs.includes("col-span-2"))).toBe(false);
  });

  test("spans the last of three tabs across the second mobile row and keeps history last", async () => {
    const html = await renderTabs(itemTabs("item-1", true), "/item/item-1");
    const links = linkTags(html);

    expect(links.map(link => link.id)).toEqual(["details", "maintenance", "history"]);
    expect(links.find(link => link.id === "details")?.attrs).toContain('aria-current="page"');
    expect(links.find(link => link.id === "history")?.attrs).toContain("col-span-2");
    expect(links.find(link => link.id === "maintenance")?.attrs).not.toContain("col-span-2");
  });

  test("renders two location tabs as one mobile row and activates history on its route", async () => {
    const html = await renderTabs(locationTabs("location-1"), "/location/location-1/history", "en");
    const links = linkTags(html);

    expect(links.map(link => link.id)).toEqual(["details", "history"]);
    expect(links.map(link => link.label)).toEqual(["Details", "History"]);
    expect(links.find(link => link.id === "history")?.attrs).toContain('aria-current="page"');
    expect(links.some(link => link.attrs.includes("col-span-2"))).toBe(false);
    expect(html).toContain('aria-label="Card sections"');
  });
});
