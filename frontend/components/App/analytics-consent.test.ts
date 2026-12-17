import { describe, expect, test } from "vitest";
import { createSSRApp, defineComponent, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { createI18n } from "vue-i18n";
import AnalyticsBanner from "./AnalyticsBanner.vue";
import AnalyticsNotice from "./AnalyticsNotice.vue";
import AnalyticsSettingsLink from "./AnalyticsSettingsLink.vue";
import russianOverrides from "../../localization/ru.json";
import englishOverrides from "../../localization/en.json";

const revision = {
  revisionId: "11111111-1111-4111-8111-111111111111",
  revision: 3,
  publishedAt: "2027-01-01T00:00:00.000Z",
  legalRevisionPath: "/legal/analytics-consent/11111111-1111-4111-8111-111111111111/",
};

async function render(component: object, props: Record<string, unknown>, locale = "ru"): Promise<string> {
  const app = createSSRApp(
    defineComponent({
      render: () => h(component, props),
    })
  );
  app.use(
    createI18n({
      legacy: false,
      locale,
      fallbackLocale: "en",
      messages: { ru: russianOverrides, en: englishOverrides } as never,
    })
  );
  return renderToString(app);
}

describe("hosted analytics consent components", () => {
  test("renders the non-blocking banner with equal actions, exact revision and central form", async () => {
    const html = await render(AnalyticsBanner, {
      revision,
      returnTo: "https://core.example.test/home?plan=pro",
      landingUrl: "https://landing.example.test",
      settingsUrl:
        "https://landing.example.test/analytics/?returnTo=https%3A%2F%2Fcore.example.test%2Fhome%3Fplan%3Dpro",
    });
    expect(html).toContain('data-analytics-banner="shown"');
    expect(html).toContain("Аналитика помогает улучшать сайт");
    expect(html).toContain("Разрешить нам аналитику посещений?");
    expect(html).toContain("Согласие на аналитику, редакция 3");
    expect(html).toContain(`/legal/analytics-consent/${revision.revisionId}/`);
    expect(html).toContain('action="https://landing.example.test/analytics/consent"');
    expect(html).toContain(`name="revisionId" value="${revision.revisionId}"`);
    expect(html).toContain('name="returnTo" value="https://core.example.test/home?plan=pro"');
    expect(html).toContain("Принять");
    expect(html).toContain("Отказаться");
    expect(html).toContain("Скрыть");
    expect(html).toContain('aria-label="Скрыть предложение"');
    expect(html).toContain("Настройки аналитики");
    expect(html).toContain(
      'href="https://landing.example.test/analytics/?returnTo=https%3A%2F%2Fcore.example.test%2Fhome%3Fplan%3Dpro"'
    );
    expect(html.match(/name="decision"/g)).toHaveLength(2);
    expect(html).not.toContain("mc.yandex.ru");
    expect(html).not.toContain("tag.js");
  });

  test("renders every shared Russian notice message", async () => {
    const expected: Record<string, string> = {
      saved: "Выбор сохранён.",
      changed: "Редакция согласия изменилась. Прочитайте новую редакцию и сделайте выбор ещё раз.",
      unavailable: "Согласие на аналитику временно недоступно, поэтому аналитика не загружается.",
      writeFailed: "Не удалось сохранить выбор, поэтому аналитика не загружается. Попробуйте ещё раз.",
      invalid: "Не удалось прочитать выбор. Обновите страницу и попробуйте ещё раз.",
    };
    for (const [notice, message] of Object.entries(expected)) {
      const html = await render(AnalyticsNotice, { notice });
      expect(html).toContain('role="status"');
      expect(html).toContain(message);
    }
    expect(await render(AnalyticsNotice, { notice: null })).not.toContain('role="status"');
  });

  test("renders the analytics settings link as a profile action rather than a global floating link", async () => {
    const html = await render(AnalyticsSettingsLink, {
      href: "https://landing.example.test/analytics/?returnTo=https%3A%2F%2Fcore.example.test%2Fprofile",
    });
    expect(html).toContain(
      'href="https://landing.example.test/analytics/?returnTo=https%3A%2F%2Fcore.example.test%2Fprofile"'
    );
    expect(html).toContain("Настройки аналитики");
    expect(html).not.toContain("fixed");
    expect(html).not.toContain("bottom-2");
  });
});
