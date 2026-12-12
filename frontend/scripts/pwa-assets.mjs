/**
 * Small helpers shared by the build-output check, the unit test and the
 * browser test so each layer reads the PNG header and manifest fields the
 * same way.
 */

export const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);

/**
 * Read the IHDR fields the install checks need. Returns null when the file is
 * not a PNG, so callers can report the asset they received.
 *
 * @param {Buffer} data
 * @returns {{ width: number, height: number, colorType: number } | null}
 */
export function readPngHeader(data) {
  if (data.length < 26 || !data.subarray(0, pngSignature.length).equals(pngSignature)) {
    return null;
  }

  return {
    width: data.readUInt32BE(16),
    height: data.readUInt32BE(20),
    colorType: data[25],
  };
}

/**
 * @param {{ purpose?: string }} icon
 * @returns {string[]}
 */
export function iconPurposes(icon) {
  return String(icon.purpose ?? "any")
    .split(/\s+/)
    .filter(Boolean);
}

/**
 * @param {{ sizes?: string }} icon
 * @returns {string[]}
 */
export function iconSizes(icon) {
  return String(icon.sizes ?? "")
    .split(/\s+/)
    .filter(Boolean);
}
