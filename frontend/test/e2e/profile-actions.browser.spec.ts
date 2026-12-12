import { expect, test, type Page } from "@playwright/test";

const cabinetURL = "https://cabinet.example.test/account/password";

type Deployment = "self-hosted" | "hosted";
type Language = "en" | "ru";

const labels: Record<Language, { password: string; logout: string; duplicate: string; cancel: string }> = {
  en: {
    password: "Change Password",
    logout: "Log Out of All Devices",
    duplicate: "Duplicate Settings",
    cancel: "Cancel",
  },
  ru: {
    password: "Изменить пароль",
    logout: "Выйти на всех устройствах",
    duplicate: "Настройки дублирования",
    cancel: "Отмена",
  },
};

const narrowViewports = [320, 390, 430];

const baseStatus = {
  health: true,
  versions: [],
  title: "ThingAtlas",
  message: "",
  build: { version: "test", commit: "test", buildTime: "" },
  latest: { version: "test", date: "" },
  demo: false,
  allowRegistration: false,
  labelPrinting: false,
  oidc: { enabled: false, allowLocal: true, autoRedirect: false },
  telemetry: { enabled: false },
  personalDataConsent: false,
};

async function mockApp(page: Page, deployment: Deployment, language: Language) {
  await page.route("**/api/v1/**", async route => {
    const path = new URL(route.request().url()).pathname;
    const cloud = deployment === "hosted";

    if (path === "/api/v1/status") {
      return route.fulfill({
        json: {
          ...baseStatus,
          cloud,
          cabinet: cloud ? { homeUrl: "https://cabinet.example.test/account", passwordUrl: cabinetURL } : undefined,
        },
      });
    }
    if (path === "/api/v1/users/self") {
      return route.fulfill({
        json: {
          item: {
            id: "00000000-0000-4000-8000-000000000001",
            name: "Demo",
            email: "demo@example.com",
            defaultGroupId: "00000000-0000-4000-8000-000000000002",
          },
        },
      });
    }
    if (path === "/api/v1/users/self/settings") {
      return route.fulfill({ json: { item: { language } } });
    }
    if (path === "/api/v1/users/self/commercial-usage") {
      return route.fulfill({ json: { item: [] } });
    }
    if (path === "/api/v1/groups/all") {
      return route.fulfill({ json: [] });
    }

    return route.fulfill({ json: [] });
  });
}

async function openProfile(page: Page, baseURL: string | undefined, deployment: Deployment, language: Language) {
  await page.context().addCookies([{ url: baseURL!, name: "hb.auth.session", value: "true" }]);
  await mockApp(page, deployment, language);
  await page.goto("/profile");

  const actions = page.getByTestId("profile-actions");
  await expect(actions).toBeVisible({ timeout: 15_000 });
  return actions;
}

async function expectActionButtons(page: Page) {
  const actions = page.getByTestId("profile-actions");
  const buttons = actions.locator("[data-button]");
  await expect(buttons).toHaveCount(3);
  return buttons;
}

async function expectButtonsInsideCardAndViewport(page: Page) {
  const actions = page.getByTestId("profile-actions");
  await actions.scrollIntoViewIfNeeded();

  const buttons = await expectActionButtons(page);
  const card = actions.locator("xpath=ancestor::*[@data-card][1]");
  const cardBox = await card.boundingBox();
  const viewport = page.viewportSize();
  expect(cardBox, "the actions must sit inside a card").not.toBeNull();
  expect(viewport).not.toBeNull();

  for (let index = 0; index < 3; index += 1) {
    const button = buttons.nth(index);
    const box = await button.boundingBox();
    expect(box, `button ${index} must have a box`).not.toBeNull();

    // The whole control, not just its label, stays inside the card that
    // clips overflow and inside the screen the user can see.
    expect(box!.x, `button ${index} must not start left of its card`).toBeGreaterThanOrEqual(cardBox!.x - 0.5);
    expect(box!.x + box!.width, `button ${index} must not cross the card edge`).toBeLessThanOrEqual(
      cardBox!.x + cardBox!.width + 0.5
    );
    expect(box!.x, `button ${index} must not start off-screen`).toBeGreaterThanOrEqual(0);
    expect(box!.x + box!.width, `button ${index} must not cross the screen edge`).toBeLessThanOrEqual(
      viewport!.width + 0.5
    );
  }

  const noHorizontalOverflow = await page.evaluate(
    () => document.documentElement.scrollWidth <= document.documentElement.clientWidth
  );
  expect(noHorizontalOverflow, "the profile page must not scroll sideways").toBe(true);
}

async function expectDesktopRow(page: Page) {
  await page.setViewportSize({ width: 1280, height: 800 });
  const buttons = await expectActionButtons(page);
  const boxes = await buttons.evaluateAll(elements =>
    elements.map(element => {
      const box = element.getBoundingClientRect();
      return { left: box.left, top: box.top };
    })
  );
  const tops = boxes.map(box => Math.round(box.top));
  expect(new Set(tops).size, "desktop keeps every action on one row").toBe(1);
  const lefts = boxes.map(box => box.left);
  expect(lefts).toEqual([...lefts].sort((a, b) => a - b));
}

async function expectDuplicateDialog(page: Page, language: Language) {
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText(labels[language].duplicate, { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
}

async function cancelLogout(page: Page, language: Language) {
  const confirmation = page.getByRole("alertdialog");
  await expect(confirmation).toBeVisible();
  await confirmation.getByRole("button", { name: labels[language].cancel }).tap();
  await expect(confirmation).toBeHidden();
  await expect(page).toHaveURL(/\/profile$/);
}

async function expectKeyboardAndTouchAccess(page: Page, language: Language) {
  const actions = page.getByTestId("profile-actions");
  await expect(actions.getByTestId("profile-logout-all")).toHaveText(labels[language].logout);
  await expect(actions.getByTestId("profile-duplicate-settings")).toHaveText(labels[language].duplicate);

  const duplicate = actions.getByTestId("profile-duplicate-settings");
  const logout = actions.getByTestId("profile-logout-all");

  // Keyboard: focus each action and activate it with Enter.
  await duplicate.focus();
  await expect(duplicate).toBeFocused();
  await page.keyboard.press("Enter");
  await expectDuplicateDialog(page, language);

  await logout.focus();
  await expect(logout).toBeFocused();
  await page.keyboard.press("Enter");
  await cancelLogout(page, language);

  // Touch: the same controls must accept a tap.
  await duplicate.tap();
  await expectDuplicateDialog(page, language);
  await logout.tap();
  await cancelLogout(page, language);
}

test.describe("profile actions on a narrow screen", () => {
  // The production build registers a PWA service worker. WebKit routes
  // requests from it past page.route, which would let mocked API calls reach
  // the real backend.
  test.use({ serviceWorkers: "block", hasTouch: true });

  for (const language of ["ru", "en"] as const) {
    test(`self-hosted actions fit at 320, 390 and 430 px in ${language}`, async ({ page, baseURL }) => {
      const actions = await openProfile(page, baseURL, "self-hosted", language);

      await expect(actions.getByTestId("local-password-change")).toHaveText(labels[language].password);
      for (const width of narrowViewports) {
        await page.setViewportSize({ width, height: 844 });
        await expectButtonsInsideCardAndViewport(page);
      }

      await expectKeyboardAndTouchAccess(page, language);

      await page.setViewportSize({ width: 320, height: 844 });
      await actions.getByTestId("local-password-change").tap();
      await expect(page.locator("#current-password")).toBeVisible();
      await expect(page.locator("#new-password")).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(page.locator("#current-password")).toBeHidden();

      // Narrow geometry still holds after every dialog round trip.
      await expectButtonsInsideCardAndViewport(page);

      await expectDesktopRow(page);
    });

    test(`hosted actions fit at 320, 390 and 430 px in ${language}`, async ({ page, baseURL }) => {
      const actions = await openProfile(page, baseURL, "hosted", language);

      const passwordLink = actions.getByTestId("cabinet-password-link");
      await expect(passwordLink).toHaveText(labels[language].password);
      await expect(passwordLink).toHaveAttribute("href", cabinetURL);

      for (const width of narrowViewports) {
        await page.setViewportSize({ width, height: 844 });
        await expectButtonsInsideCardAndViewport(page);
      }

      await expectKeyboardAndTouchAccess(page, language);

      await page.setViewportSize({ width: 320, height: 844 });
      await expectButtonsInsideCardAndViewport(page);
      await expectDesktopRow(page);

      await page.setViewportSize({ width: 320, height: 844 });
      await page.route("https://cabinet.example.test/**", route =>
        route.fulfill({
          contentType: "text/html",
          body: "<div data-testid='cabinet-password'>Cabinet password screen</div>",
        })
      );
      await passwordLink.tap();
      await page.waitForURL(cabinetURL);
      await expect(page.getByTestId("cabinet-password")).toBeVisible();
    });
  }
});
