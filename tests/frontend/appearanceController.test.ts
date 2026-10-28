// @vitest-environment jsdom
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import type { AppearanceController } from "../../frontend/src/appearance/controller";

// Only the browser/device preference boundary is replaced. Root and controller
// are real; changing the preference dispatches to the actual subscribed listener.
function devicePreference(initial: boolean) {
  let matches = initial;
  const listeners = new Set<(event: MediaQueryListEvent) => void>();
  const media = {
    media: "(prefers-color-scheme: dark)",
    get matches() {
      return matches;
    },
    addEventListener(
      _type: string,
      listener: (event: MediaQueryListEvent) => void,
    ) {
      listeners.add(listener);
    },
    removeEventListener(
      _type: string,
      listener: (event: MediaQueryListEvent) => void,
    ) {
      listeners.delete(listener);
    },
  } as unknown as MediaQueryList;
  const matchMedia = vi.fn((query: string) => {
    if (/^\(prefers-reduced-motion(?:: reduce)?\)$/.test(query))
      return {
        matches: false,
        addEventListener() {},
        removeEventListener() {},
      } as unknown as MediaQueryList;
    expect(query).toBe("(prefers-color-scheme: dark)");
    return media;
  });
  return {
    matchMedia,
    listeners,
    change(dark: boolean) {
      matches = dark;
      for (const listener of [...listeners])
        listener({ matches, media: media.media } as MediaQueryListEvent);
    },
  };
}
const controllers: AppearanceController[] = [];
beforeEach(() => window.localStorage.clear());
function create(options: Parameters<typeof createAppearanceController>[0]) {
  const controller = createAppearanceController(options);
  controllers.push(controller);
  return controller;
}
afterEach(() => {
  for (const controller of controllers.splice(0)) controller.stop();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.localStorage.clear();
});
const applied = (root: HTMLElement) => ({
  palette: root.dataset.palette,
  appearance: root.dataset.appearance,
  resolvedAppearance: root.dataset.resolvedAppearance,
});

describe("appearance browser boundary", () => {
  it.each([
    ["dark device", true, "dark"],
    ["light device", false, "light"],
    ["unavailable detection", null, "light"],
    ["throwing detection", "throws", "light"],
  ] as const)(
    "starts Monochrome + System with %s synchronously",
    (_case, preference, resolvedAppearance) => {
      const root = document.createElement("div");
      const device = devicePreference(preference === true);
      vi.stubGlobal(
        "matchMedia",
        preference === null
          ? undefined
          : preference === "throws"
            ? () => {
                throw new Error("unavailable");
              }
            : device.matchMedia,
      );
      const controller = create({ root });
      // Reading initial preference must not install live listeners or mutate DOM.
      expect(device.listeners.size).toBe(0);
      expect(root.hasAttribute("data-palette")).toBe(false);
      controller.start();
      expect(controller.getSnapshot()).toMatchObject({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance,
      });
      expect(applied(root)).toEqual({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance,
      });
    },
  );

  it("keeps palette independent, follows System live, ignores device changes under explicit overrides, and restores a new app", () => {
    const root = document.createElement("div");
    const device = devicePreference(true);
    const controller = create({ root, matchMedia: device.matchMedia });
    controller.start();
    controller.setPalette("purple");
    expect(applied(root)).toEqual({
      palette: "purple",
      appearance: "system",
      resolvedAppearance: "dark",
    });
    device.change(false);
    expect(applied(root)).toEqual({
      palette: "purple",
      appearance: "system",
      resolvedAppearance: "light",
    });
    controller.setAppearance("dark");
    const explicit = controller.getSnapshot();
    device.change(true);
    device.change(false);
    expect(controller.getSnapshot()).toBe(explicit);
    expect(applied(root)).toEqual({
      palette: "purple",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    controller.setAppearance("light");
    device.change(true);
    expect(applied(root)).toEqual({
      palette: "purple",
      appearance: "light",
      resolvedAppearance: "light",
    });
    controller.setPalette("monochrome");
    controller.setAppearance("system");
    expect(applied(root)).toEqual({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "dark",
    });
    controller.setPalette("purple");
    controller.setAppearance("light");
    const reload = create({
      root: document.createElement("div"),
      matchMedia: device.matchMedia,
    });
    reload.start();
    expect(reload.getSnapshot()).toMatchObject({
      palette: "purple",
      appearance: "light",
      resolvedAppearance: "light",
    });
    expect(window.localStorage.length).toBeGreaterThan(0);
  });

  it("keeps stable snapshots, cleans up observers and can stop/start without duplicate listeners", () => {
    const root = document.createElement("div");
    const device = devicePreference(false);
    const controller = create({ root, matchMedia: device.matchMedia });
    const notify = vi.fn();
    const unsubscribe = controller.subscribe(notify);
    controller.start();
    controller.start();
    expect(device.listeners.size).toBe(1);
    const initial = controller.getSnapshot();
    controller.setPalette("monochrome");
    controller.setAppearance("system");
    device.change(false);
    expect(controller.getSnapshot()).toBe(initial);
    expect(notify).not.toHaveBeenCalled();
    device.change(true);
    expect(controller.getSnapshot()).not.toBe(initial);
    expect(notify).toHaveBeenCalledTimes(1);
    unsubscribe();
    device.change(false);
    expect(applied(root).resolvedAppearance).toBe("light");
    expect(notify).toHaveBeenCalledTimes(1);
    controller.stop();
    controller.stop();
    expect(device.listeners.size).toBe(0);
    device.change(true);
    expect(applied(root).resolvedAppearance).toBe("light");
    controller.start();
    expect(device.listeners.size).toBe(1);
    expect(applied(root).resolvedAppearance).toBe("dark");
  });
});
