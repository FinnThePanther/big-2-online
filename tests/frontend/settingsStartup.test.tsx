// @vitest-environment jsdom
import type { AppearanceController } from "../../frontend/src/appearance/controller";
import { installSettingsHarness } from "./settingsHarness";

const bootstrap = vi.hoisted(() => ({ capture: null as (() => void) | null }));
vi.mock("react-dom/client", async (original) => {
  const real = await original<{
    createRoot: (...args: unknown[]) => {
      render: (node: unknown) => void;
      unmount: () => void;
    };
  }>();
  return {
    ...real,
    createRoot: (...args: Parameters<typeof real.createRoot>) => {
      if (!bootstrap.capture) return real.createRoot(...args);
      return { render: () => bootstrap.capture!(), unmount() {} };
    },
  };
});
vi.mock("virtual:pwa-register", () => ({ registerSW: vi.fn() }));

const h = installSettingsHarness();

async function observeBootstrap() {
  vi.resetModules();
  for (const attribute of [
    "data-palette",
    "data-appearance",
    "data-resolved-appearance",
  ])
    document.documentElement.removeAttribute(attribute);
  const appearanceModule =
    await import("../../frontend/src/appearance/controller");
  const created: AppearanceController[] = [];
  const original = appearanceModule.createAppearanceController;
  vi.spyOn(appearanceModule, "createAppearanceController").mockImplementation(
    (options) => {
      const controller = original(options);
      created.push(controller);
      return controller;
    },
  );
  const observations: unknown[] = [];
  bootstrap.capture = () =>
    observations.push({
      palette: document.documentElement.dataset.palette,
      appearance: document.documentElement.dataset.appearance,
      resolvedAppearance: document.documentElement.dataset.resolvedAppearance,
      snapshot: created[0]?.getSnapshot(),
    });
  const root = document.createElement("div");
  root.id = "root";
  document.body.append(root);
  try {
    await import("../../frontend/src/main");
    return observations;
  } finally {
    bootstrap.capture = null;
    for (const controller of created) controller.stop();
    root.remove();
  }
}

it("calibrates the actual entry-point/render boundary with default appearance", async () => {
  h.env.device.color.change(true);
  expect(await observeBootstrap()).toEqual([
    {
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "dark",
      snapshot: expect.objectContaining({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance: "dark",
      }),
    },
  ]);
});

it("applies restored choices in the actual main entry point before its first React render call (AC-02/06)", async () => {
  h.produceRecord();
  expect(await observeBootstrap()).toEqual([
    {
      palette: "purple",
      appearance: "dark",
      resolvedAppearance: "dark",
      snapshot: expect.objectContaining({
        palette: "purple",
        appearance: "dark",
        motion: "reduce",
        resolvedMotion: "reduce",
      }),
    },
  ]);
});
