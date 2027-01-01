import { IntlMessageFormat } from "intl-messageformat";
import { createI18n } from "vue-i18n";
import { describe, expect, test } from "vitest";
import { defaultEntityTypeIds, entityTypeName } from "../lib/entity-type-name";
import en from "../locales/en.json";
import ru from "../locales/ru.json";
import { mergeCatalogs } from "../test/support/locale-catalogs";
import englishOverrides from "./en.json";
import russianOverrides from "./ru.json";

function strings(catalog: object, prefix = ""): Array<[string, string]> {
  return Object.entries(catalog).flatMap(([key, value]) => {
    const path = `${prefix}${key}`;
    return typeof value === "string" ? [[path, value]] : strings(value, `${path}.`);
  });
}

const english = mergeCatalogs(en, englishOverrides);

type TestI18n = {
  global: {
    t: (key: string) => string;
    getLocaleMessage: (locale: string) => object;
  };
};

function createApp(russian: object, locale = "ru"): TestI18n {
  const app = createI18n({
    legacy: false,
    locale,
    fallbackLocale: "en",
    flatJson: true,
    messages: { en: english, ru: russian } as never,
  });
  app.global.mergeLocaleMessage("en", englishOverrides);
  app.global.mergeLocaleMessage("ru", russianOverrides);
  return app as unknown as TestI18n;
}

const i18n = createApp(ru);
const russianMessages = new Map(strings(i18n.global.getLocaleMessage("ru")));
const englishMessages = new Map(strings(i18n.global.getLocaleMessage("en")));

function format(key: string, values: Record<string, string | number | boolean>): string {
  return String(new IntlMessageFormat(russianMessages.get(key)!, "ru").format(values));
}

function formatEnglish(key: string, values: Record<string, string | number | boolean>): string {
  return String(new IntlMessageFormat(englishMessages.get(key)!, "en").format(values));
}

describe("Russian ThingAtlas locale", () => {
  test("covers every English key and compiles all Russian ICU messages", () => {
    const englishKeys = new Set(strings(english).map(([key]) => key));
    expect([...englishKeys].filter(key => !russianMessages.get(key)?.trim())).toEqual([]);
    expect(strings(russianOverrides).filter(([key]) => !englishKeys.has(key))).toEqual([]);
    expect(strings(englishOverrides).filter(([key]) => !russianMessages.get(key)?.trim())).toEqual([]);
    for (const [key, message] of russianMessages) {
      expect(() => new IntlMessageFormat(message, "ru"), key).not.toThrow();
    }
  });

  test("labels the application history source in both languages", () => {
    expect(russianMessages.get("history.source.app")).toBe("Приложение");
    expect(englishMessages.get("history.source.app")).toBe("App");
    expect(russianMessages.has("history.source.offline")).toBe(false);
    expect(englishMessages.has("history.source.offline")).toBe(false);
  });

  test("keeps the item screen details copy distinct from the global label", () => {
    expect(russianMessages.get("items.details")).toBe("Подробности");
    expect(russianMessages.get("global.details")).toBe("Подробнее");
  });

  test("uses the agreed terminology in both entity-type dialogs and collection notices", () => {
    expect(russianMessages.get("components.entityTypes.create_dialog.is_container_location_type_label")).toBe(
      "Является местом хранения"
    );
    expect(russianMessages.get("components.entityTypes.update_dialog.is_container_location_type_label")).toBe(
      "Является местом хранения"
    );
    expect(russianMessages.get("collection.availability.closing_body")).toBe(
      "Доступ уже закрыт. Владелец может скачать данные до окончания срока."
    );
    expect(russianMessages.get("collection.availability.inactive_body")).toBe(
      "Коллекция временно не работает. Владелец может управлять ею и скачать данные."
    );
    expect(russianMessages.get("collection.availability.unconfirmed")).toBe("Коллекция пока недоступна");
    expect(russianMessages.get("collection.availability.unconfirmed_body")).toBe(
      "Коллекция откроется, когда доступ подтвердят. Попробуйте позже."
    );
    expect(russianMessages.get("collection.availability.closed")).toBe("Коллекция закрыта");
    expect(russianMessages.get("collection.availability.closed_body")).toBe(
      "Срок скачивания истёк. Данные коллекции больше недоступны."
    );
    for (const key of [
      "collection.availability.unconfirmed",
      "collection.availability.unconfirmed_body",
      "collection.availability.inactive",
      "collection.availability.inactive_body",
      "collection.availability.closing",
      "collection.availability.closing_body",
      "collection.availability.closed",
      "collection.availability.closed_body",
      "collection.availability.manage",
      "collection.availability.download",
    ]) {
      expect(russianMessages.get(key), key).toBeTruthy();
      expect(englishMessages.get(key), key).toBeTruthy();
      expect(russianMessages.get(key)!, key).not.toMatch(/активац|коммерч|снимок|подписк/i);
      expect(englishMessages.get(key)!, key).not.toMatch(/commercial|snapshot|subscription|scope/i);
    }
    expect(format("collection.lifecycle.deadline", { date: "10 декабря" })).toContain("10 декабря");
  });

  test("names the maintenance section and its item tab «Обслуживание»", () => {
    expect(i18n.global.t("menu.maintenance")).toBe("Обслуживание");
    expect(i18n.global.t("global.maintenance")).toBe("Обслуживание");

    const english = createApp({}, "en");
    expect(english.global.t("menu.maintenance")).toBe("Maintenance");
    expect(english.global.t("global.maintenance")).toBe("Maintenance");
  });

  test("labels the shared card tab panel in both overlay locales", () => {
    expect(i18n.global.t("entity.tabs.label")).toBe("Разделы карточки");

    const english = createApp({}, "en");
    expect(english.global.t("entity.tabs.label")).toBe("Card sections");
  });

  test.each([
    [0, "Нет фотографий для загрузки"],
    [1, "Загружается 1 фотография…"],
    [2, "Загружаются 2 фотографии…"],
    [5, "Загружается 5 фотографий…"],
    [21, "Загружается 21 фотография…"],
    [22, "Загружаются 22 фотографии…"],
  ])("renders the photo count %s", (count, text) => {
    expect(format("components.entity.create_modal.toast.uploading_photos", { count })).toBe(text);
  });

  test("renders searches, archive states, and both photo actions", () => {
    expect(format("items.results", { total: 1 })).toBe("Найдено: 1");
    expect(format("tools.export_status.pending", {})).toBe("В очереди");
    expect(format("scanner_ar.children", { count: 2 })).toBe("вложенных места хранения");
    expect(format("components.entity.create_modal.set_as_primary_photo", { isPrimary: true })).toBe(
      "Снять отметку «Основное фото»"
    );
    expect(format("components.entity.create_modal.set_as_primary_photo", { isPrimary: false })).toBe(
      "Сделать основным фото"
    );
  });

  test("uses the Russian product name in every Russian sentence that names it", () => {
    expect(strings(russianOverrides).filter(([, value]) => value.includes("ThingAtlas"))).toEqual([]);
    expect(strings(englishOverrides).filter(([, value]) => value.includes("ThingAtlas"))).toEqual([]);

    const values = { product: "Атлас вещей" };
    expect(format("profile.delete_hosted_profile", values)).toBe("Удалить профиль в сервисе «Атлас вещей»");
    expect(format("profile.delete_account_hosted_confirm", values)).toBe(
      "Удалить профиль в сервисе «Атлас вещей»? Это действие нельзя отменить."
    );
    expect(format("profile.logout_all_confirm", values)).toBe(
      "Выйти из сервиса «Атлас вещей» на всех устройствах, включая это? Чтобы продолжить работу, войдите снова."
    );
    expect(format("profile.toast.hosted_profile_deleted", values)).toBe("Ваш профиль в сервисе «Атлас вещей» удалён.");
    expect(format("global.corresponding_source.body", { ...values, version: "v1", commit: "abc" })).toContain(
      "«Атлас вещей» — свободное ПО."
    );

    const englishValues = { product: "ThingAtlas" };
    expect(formatEnglish("index.hosted_login", englishValues)).toBe("Sign in with your ThingAtlas account");
    expect(formatEnglish("profile.delete_hosted_profile", englishValues)).toBe("Delete ThingAtlas profile");
    expect(formatEnglish("profile.delete_account_hosted_confirm", englishValues)).toBe(
      "Delete your ThingAtlas profile? This action cannot be undone."
    );
    expect(formatEnglish("profile.toast.hosted_profile_deleted", englishValues)).toBe(
      "Your ThingAtlas profile was deleted."
    );
  });

  test("SaaS overlays win after an upstream dictionary update", () => {
    const updated = createApp({
      collection: {
        status: { closing_body: "Обновление из upstream" },
        no_collections: { hosted_empty: "Обновление из upstream" },
      },
    });

    expect(updated.global.t("collection.status.closing_body")).toBe(
      russianMessages.get("collection.status.closing_body")
    );
    expect(updated.global.t("collection.no_collections.hosted_empty")).toBe(
      "Создайте коллекцию, если подписка это позволяет, или попросите владельца коллекции прислать вам приглашение."
    );
    expect(updated.global.t("tools.hosted_exports.csv_title")).toBe("Импорт и экспорт CSV");

    expect(createApp({}, "en").global.t("tools.hosted_exports.csv_title")).toBe("CSV import and export");
  });

  test("describes opt-in preserved IDs, upload progress and restore errors", () => {
    expect(russianMessages.get("tools.backups_set.preserve_ids")).toBe("Сохранять исходные идентификаторы");
    expect(russianMessages.get("tools.backups_set.preserve_ids_hint")).toContain("UUID");
    expect(russianMessages.get("tools.backups_set.preserve_ids_hint")).toContain("отменены");
    expect(englishMessages.get("tools.backups_set.preserve_ids")).toBe("Preserve original identifiers");
    expect(englishMessages.get("tools.backups_set.preserve_ids_hint")).toContain("UUID");
    expect(englishMessages.get("tools.backups_set.preserve_ids_hint")).toContain("rolled back");
    expect(russianMessages.get("tools.backups_set.restore_uploading")).toBe("Загрузка архива…");
    expect(russianMessages.get("tools.backups_set.restore_processing")).toBe("Обработка загрузки…");
    expect(russianMessages.get("tools.backups_set.restore_choose_file")).toBe("Выбрать ZIP-архив");
    expect(russianMessages.get("tools.backups_set.restore_confirm")).toBe("Восстановить коллекцию");
    expect(russianMessages.get("tools.backups_set.restore_job_completed")).toBe("Восстановление завершено");
    expect(russianMessages.get("tools.backups_set.restore_job_failed_hint")).toContain("отменены");
    expect(englishMessages.get("tools.backups_set.restore_uploading")).toBe("Uploading archive…");
    expect(englishMessages.get("tools.backups_set.restore_choose_file")).toBe("Choose ZIP archive");
    expect(englishMessages.get("tools.backups_set.restore_confirm")).toBe("Restore collection");
    expect(englishMessages.get("tools.backups_set.restore_job_completed")).toBe("Restore completed");
    expect(englishMessages.get("tools.backups_set.restore_job_failed_hint")).toContain("rolled back");
    expect(russianMessages.get("tools.toast.restore_started")).toContain("прогрессом");
    expect(russianMessages.get("tools.toast.restore_too_large")).toContain("лимит импорта");
    expect(englishMessages.get("tools.toast.restore_too_large")).toContain("import size limit");
    expect(russianMessages.get("tools.toast.restore_network")).toContain("подключение к сети");
    expect(englishMessages.get("tools.toast.restore_network")).toContain("network connection");
  });

  test("resolves nested and formerly dotted locale keys", () => {
    expect(i18n.global.t("languages.el-GR")).toBe("Греческий");
    expect(i18n.global.t("languages.en@pirate")).toBe("Английский (Пиратский)");
  });

  test("translates default types without changing custom names", () => {
    const systemItem = { id: "item", name: "Item", isLocation: false, createdAt: "2025-01-01" };
    const systemPlace = { id: "place", name: "Location", isLocation: true, createdAt: "2025-01-01" };
    const customItem = { ...systemItem, id: "custom-item", createdAt: "2025-02-01" };
    const customPlace = { ...systemPlace, id: "custom-place", name: "global.location", createdAt: "2025-02-01" };
    const ids = defaultEntityTypeIds([customItem, customPlace, systemItem, systemPlace]);

    expect(entityTypeName(systemPlace, ids, i18n.global.t)).toBe("Место хранения");
    expect(entityTypeName(systemItem, ids, i18n.global.t)).toBe("Предмет");
    expect(entityTypeName(customItem, ids, i18n.global.t)).toBe("Item");
    expect(entityTypeName(customPlace, ids, i18n.global.t)).toBe("global.location");
  });

  test("localizes legacy and imported HomeBox default entity type names", () => {
    const importedItem = { id: "imported-item", name: "global.item", isLocation: false, createdAt: "2025-01-01" };
    const importedPlace = {
      id: "imported-place",
      name: "global.location",
      isLocation: true,
      createdAt: "2025-01-01",
    };
    const customItem = { id: "custom-item", name: "Item", isLocation: false, createdAt: "2025-02-01" };
    const customPlace = {
      id: "custom-place",
      name: "global.location",
      isLocation: true,
      createdAt: "2025-02-01",
    };
    const ids = defaultEntityTypeIds([importedItem, importedPlace, customItem, customPlace]);

    expect(entityTypeName(importedPlace, ids, i18n.global.t)).toBe("Место хранения");
    expect(entityTypeName(importedItem, ids, i18n.global.t)).toBe("Предмет");
    expect(entityTypeName(customItem, ids, i18n.global.t)).toBe("Item");
    expect(entityTypeName(customPlace, ids, i18n.global.t)).toBe("global.location");

    const english = createApp({}, "en");
    expect(entityTypeName(importedPlace, ids, english.global.t)).toBe("Location");
    expect(entityTypeName(importedItem, ids, english.global.t)).toBe("Item");
  });
});
