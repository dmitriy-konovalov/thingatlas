import { expect, type Page } from "@playwright/test";

/**
 * The Corresponding Source offer is the last block of the profile container: it
 * must be visible after the destructive account action and share the block
 * container with it. The offer lives in ordinary navigation, independent of the
 * selected collection, role or subscription.
 */
export async function expectCorrespondingSourceLast(page: Page): Promise<void> {
  const offer = page.getByTestId("corresponding-source");
  await expect(offer, "Profile must show the Corresponding Source offer").toBeVisible();

  const deletion = page.getByTestId("delete-profile");
  await expect(deletion, "the profile must keep the account deletion action").toBeVisible();

  const placement = await offer.evaluate(element => {
    const action = element.ownerDocument.querySelector('[data-testid="delete-profile"]');
    // BaseContainer renders the profile's `.container`; the deletion card is
    // one of its blocks.
    const container = action?.closest(".container") ?? null;
    const following = action ? action.compareDocumentPosition(element) & Node.DOCUMENT_POSITION_FOLLOWING : 0;
    return {
      afterDeletion: following !== 0,
      blockOfContainer: Boolean(container && element.parentElement === container),
      lastBlock: Boolean(container && container.lastElementChild === element),
    };
  });

  expect(placement.afterDeletion, "the offer must follow the profile deletion block").toBe(true);
  expect(placement.blockOfContainer, "the offer must be a block of the profile container").toBe(true);
  expect(placement.lastBlock, "the offer must be the last block on Profile").toBe(true);
}
