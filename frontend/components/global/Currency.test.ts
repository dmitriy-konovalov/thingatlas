import { createSSRApp, defineComponent, h } from "vue";
import { renderToString } from "vue/server-renderer";
import { afterEach, describe, expect, test, vi } from "vitest";
import { resetCurrency, setCurrency } from "~/composables/use-formatters";
import Currency from "./Currency.vue";

vi.stubGlobal("useNuxtApp", () => ({ $i18nGlobal: { locale: { value: "ru-RU" } } }));
vi.stubGlobal("useViewPreferences", () => ({ value: { overrideFormatLocale: null } }));

async function render(amount: string | number): Promise<string> {
  const app = createSSRApp(
    defineComponent({
      render: () => h(Currency, { amount }),
    })
  );
  return renderToString(app);
}

function normalize(value: string) {
  return value
    .replace(/<!--.*?-->/g, "")
    .replace(/\u00a0|\u202f/g, " ")
    .trim();
}

afterEach(() => {
  resetCurrency();
});

describe("Currency", () => {
  test("formats synchronously from the reactive currency cache", async () => {
    setCurrency("RUB");
    const rub = normalize(await render(1234.5));
    expect(rub).toMatch(/1 234,50\s*₽/u);
    expect(rub).not.toContain("Загрузка");

    setCurrency("USD");
    const usd = normalize(await render(1234.5));
    expect(usd).toMatch(/1 234,50\s*\$/u);
    expect(usd).not.toContain("Загрузка");
  });

  test("renders zero amount values immediately without a fallback frame", async () => {
    setCurrency("RUB");
    const html = normalize(await render("0"));
    expect(html).toMatch(/0,00\s*₽/u);
    expect(html).not.toContain("Загрузка");
  });
});
