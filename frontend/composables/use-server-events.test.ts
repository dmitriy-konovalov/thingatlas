import { afterEach, describe, expect, test, vi } from "vitest";
import { createEventThrottle, ServerEvent } from "./use-server-events";

vi.mock("./use-preferences", () => ({
  useViewPreferences: () => ({ value: {} }),
}));

afterEach(() => {
  vi.useRealTimers();
});

describe("server event throttle", () => {
  test.each([ServerEvent.ImportMutation, ServerEvent.ExportMutation])(
    "delivers the trailing %s event after the throttle window",
    event => {
      vi.useFakeTimers();
      const received: ServerEvent[] = [];
      const throttle = createEventThrottle(message => received.push(message.event));
      const handler = throttle.get(event);

      handler?.({ event });
      handler?.({ event });
      expect(received).toEqual([event]);

      vi.advanceTimersByTime(500);
      expect(received).toEqual([event, event]);
    }
  );
});
