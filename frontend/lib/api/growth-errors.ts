/**
 * Stable codes the backend attaches to commercial 403 responses. The matching
 * message keys live under `api.errors.commercial` in every shipped locale, so
 * each screen can reuse one explanation instead of inventing its own.
 */
export const COMMERCIAL_GROWTH_CODE_KEYS = {
  itemLimitReached: "api.errors.commercial.itemLimitReached",
  attachmentLimitReached: "api.errors.commercial.attachmentLimitReached",
  collectionSlotLimitReached: "api.errors.commercial.collectionSlotLimitReached",
  guestLimitReached: "api.errors.commercial.guestLimitReached",
  collectionUnavailable: "api.errors.commercial.collectionUnavailable",
} as const;

export type CommercialGrowthCode = keyof typeof COMMERCIAL_GROWTH_CODE_KEYS;

function isCommercialGrowthCode(value: unknown): value is CommercialGrowthCode {
  return typeof value === "string" && Object.prototype.hasOwnProperty.call(COMMERCIAL_GROWTH_CODE_KEYS, value);
}

/**
 * Returns the translation key for a commercial rejection, or null when the
 * request was not a 403 or the code is unknown. Callers fall back to their
 * existing generic message in the null case, which keeps older self-hosted
 * servers and future codes working.
 */
export function commercialErrorMessageKey(status: number, data: unknown): string | null {
  if (status !== 403 || typeof data !== "object" || data === null) {
    return null;
  }

  const code = (data as { code?: unknown }).code;
  return isCommercialGrowthCode(code) ? COMMERCIAL_GROWTH_CODE_KEYS[code] : null;
}

export type SequencedPhotoUpload<TPhoto> = {
  /** Photos that still need uploading after a commercial limit was reached. */
  remaining: TPhoto[];
  /** Per-photo failures that were not a commercial limit, in upload order. */
  failures: { photo: TPhoto; status: number; data: unknown }[];
  /** The translation key when the limit stopped the sequence. */
  limitMessageKey: string | null;
};

/**
 * Uploads photos one at a time and stops at the first commercial limit. The
 * photo that hit the limit and every photo after it stay in `remaining`, so a
 * retry against the same item never re-sends photos that were already stored.
 */
export async function uploadPhotosUntilCommercialLimit<TPhoto>(
  photos: TPhoto[],
  upload: (photo: TPhoto) => Promise<{ error: boolean; status: number; data: unknown }>
): Promise<SequencedPhotoUpload<TPhoto>> {
  const failures: SequencedPhotoUpload<TPhoto>["failures"] = [];

  for (let index = 0; index < photos.length; index++) {
    const photo = photos[index]!;
    const { error, status, data } = await upload(photo);
    if (!error) {
      continue;
    }

    const limitMessageKey = commercialErrorMessageKey(status, data);
    if (limitMessageKey) {
      return { remaining: photos.slice(index), failures, limitMessageKey };
    }

    failures.push({ photo, status, data });
  }

  return { remaining: [], failures, limitMessageKey: null };
}
