import type { Page } from "@playwright/test";
import { encode } from "uqr";

export async function installFakeAr(page: Page, qrValue: string): Promise<void> {
  await page.addInitScript(value => {
    let stored: string | null;
    try {
      stored = window.sessionStorage.getItem("__fakeQrValue");
    } catch {
      stored = null;
    }
    const state = window as unknown as {
      __fakeQrValue: string;
      __fakeArScan?: { rawValue: string | null; deliveries: number };
    };
    state.__fakeQrValue = stored ?? value;
    state.__fakeArScan = { rawValue: null, deliveries: 0 };
    class FakeWorker {
      onmessage: ((event: { data: unknown }) => void) | null = null;
      onerror: ((event: unknown) => void) | null = null;
      constructor() {
        setTimeout(() => {
          this.onmessage?.({ data: { type: "ready" } });
        }, 0);
      }
      postMessage(message: { type?: string; id?: number; frame?: { close?: () => void } }) {
        if (message.type !== "detect") return;
        const rawValue = (window as unknown as { __fakeQrValue?: string }).__fakeQrValue;
        const barcodes = rawValue
          ? [
              {
                rawValue,
                format: "qr_code",
                boundingBox: { x: 100, y: 100, width: 100, height: 100 },
                cornerPoints: [
                  { x: 100, y: 100 },
                  { x: 200, y: 100 },
                  { x: 200, y: 200 },
                  { x: 100, y: 200 },
                ],
              },
            ]
          : [];
        message.frame?.close?.();
        setTimeout(() => {
          const scan = state.__fakeArScan;
          if (scan) {
            const scannedValue = rawValue ?? null;
            scan.deliveries = scan.rawValue === scannedValue ? scan.deliveries + 1 : 1;
            scan.rawValue = scannedValue;
          }
          this.onmessage?.({ data: { type: "result", id: message.id, barcodes } });
        }, 0);
      }
      terminate() {}
    }
    Object.defineProperty(window, "Worker", { configurable: true, writable: true, value: FakeWorker });
    const stream = new MediaStream();
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: {
        getUserMedia: async () => stream,
        enumerateDevices: async () => [{ kind: "videoinput", deviceId: "fake-camera", label: "Fake camera" }],
      },
    });
    Object.defineProperty(HTMLMediaElement.prototype, "readyState", { configurable: true, get: () => 4 });
    HTMLMediaElement.prototype.play = () => Promise.resolve();
    (window as unknown as { createImageBitmap: () => Promise<{ close: () => void }> }).createImageBitmap =
      async () => ({ close() {} });
  }, qrValue);
}

export async function setFakeArValue(page: Page, qrValue: string): Promise<void> {
  await page.evaluate(value => {
    window.sessionStorage.setItem("__fakeQrValue", value);
    (window as unknown as { __fakeQrValue: string }).__fakeQrValue = value;
  }, qrValue);
}

export async function waitForFakeArScan(page: Page, rawValue: string, deliveries = 3): Promise<void> {
  await page.waitForFunction(
    ({ rawValue, deliveries }) => {
      const scan = (
        window as unknown as {
          __fakeArScan?: { rawValue: string | null; deliveries: number };
        }
      ).__fakeArScan;
      return scan?.rawValue === rawValue && scan.deliveries >= deliveries;
    },
    { rawValue, deliveries },
    { timeout: 15_000 }
  );
}

export async function installFakeQrCamera(page: Page, matrix: boolean[][]): Promise<void> {
  await page.addInitScript(initialMatrix => {
    const state = window as unknown as { __qrMatrix: boolean[][] };
    state.__qrMatrix = initialMatrix;

    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: {
        getUserMedia: async () => {
          const canvas = document.createElement("canvas");
          canvas.width = 360;
          canvas.height = 360;
          const context = canvas.getContext("2d");
          if (!context) {
            return new MediaStream();
          }
          const paint = () => {
            const data = state.__qrMatrix;
            const size = data.length;
            const scale = Math.max(1, Math.floor(320 / size));
            const offset = Math.floor((360 - size * scale) / 2);
            context.fillStyle = "#ffffff";
            context.fillRect(0, 0, canvas.width, canvas.height);
            context.fillStyle = "#000000";
            for (let y = 0; y < size; y += 1) {
              for (let x = 0; x < size; x += 1) {
                if (data[y]?.[x]) {
                  context.fillRect(offset + x * scale, offset + y * scale, scale, scale);
                }
              }
            }
          };
          paint();
          const stream = canvas.captureStream(15);
          const timer = setInterval(paint, 100);
          stream.getTracks().forEach(track => {
            const stop = track.stop.bind(track);
            track.stop = () => {
              clearInterval(timer);
              stop();
            };
          });
          return stream;
        },
        enumerateDevices: async () => [{ kind: "videoinput", deviceId: "fake-camera", label: "Fake camera" }],
      },
    });
  }, matrix);
}

export async function setQrMatrix(page: Page, value: string): Promise<void> {
  const matrix = encode(value, { border: 4, ecc: "M" }).data;
  await page.evaluate(data => {
    (window as unknown as { __qrMatrix: boolean[][] }).__qrMatrix = data;
  }, matrix);
}
