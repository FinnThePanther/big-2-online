import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import AppearancePicker from "../../frontend/src/appearance/AppearancePicker";
import {
  createAppearanceController,
  type AppearanceController,
} from "../../frontend/src/appearance/controller";
import { SessionStorageKey } from "../../frontend/src/session/session";
import { MemoryStorage } from "./fakeStorage";

// Only device/storage/native-dialog boundaries are doubled. No preference codec,
// controller, component, motion module, session store or game client is mocked.
export function devicePreferences(dark = false, reduce = false) {
  function media(initial: boolean, query: string) {
    let matches = initial;
    const listeners = new Set<(event: MediaQueryListEvent) => void>();
    const value = {
      media: query,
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
      addListener(listener: (event: MediaQueryListEvent) => void) {
        listeners.add(listener);
      },
      removeListener(listener: (event: MediaQueryListEvent) => void) {
        listeners.delete(listener);
      },
    } as unknown as MediaQueryList;
    return {
      value,
      listeners,
      change(next: boolean) {
        matches = next;
        for (const listener of [...listeners])
          listener({ matches, media: query } as MediaQueryListEvent);
      },
    };
  }
  const color = media(dark, "(prefers-color-scheme: dark)");
  const motion = media(reduce, "(prefers-reduced-motion: reduce)");
  return {
    color,
    motion,
    matchMedia: vi.fn((query: string) => {
      if (query === "(prefers-color-scheme: dark)") return color.value;
      if (/^\(prefers-reduced-motion(?:: reduce)?\)$/.test(query))
        return motion.value;
      throw new Error(`Unexpected media query: ${query}`);
    }),
  };
}

export const defaults = {
  palette: "Monochrome",
  appearance: "System",
  motion: "System",
};
export const savedChoices = {
  palette: "Purple",
  appearance: "Dark",
  motion: "Reduce",
};
export const unrelatedKey = "unrelated.application.data";
export const protectedSession = JSON.stringify({
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-0",
});

export function settingsDialog() {
  return screen.getByRole("dialog", { name: "Settings" });
}
export function openSettings() {
  fireEvent.click(
    within(screen.getByRole("banner")).getByRole("button", {
      name: "Settings",
    }),
  );
  return settingsDialog();
}
export function selectSetting(
  name: string,
  label: string,
  dialog = settingsDialog(),
) {
  const control = within(dialog).getByRole("combobox", {
    name,
  }) as HTMLSelectElement;
  const option = [...control.options].find(
    (item) => item.textContent === label,
  );
  expect(option, `${name} offers ${label}`).toBeDefined();
  fireEvent.change(control, { target: { value: option!.value } });
}
export function expectChoices(
  choices: typeof defaults,
  dialog = settingsDialog(),
) {
  for (const [name, label] of [
    ["Palette", choices.palette],
    ["Appearance", choices.appearance],
    ["Reduced motion", choices.motion],
  ]) {
    const control = within(dialog).getByRole("combobox", {
      name,
    }) as HTMLSelectElement;
    expect(control.selectedOptions[0]?.textContent).toBe(label);
  }
}

export function installSettingsHarness() {
  const originalStorage = Object.getOwnPropertyDescriptor(
    window,
    "localStorage",
  )!;
  const dialogMethods = ["showModal", "close"].map(
    (name) =>
      [
        name,
        Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, name),
      ] as const,
  );
  const controllers: AppearanceController[] = [];
  const env = { storage: new MemoryStorage(), device: devicePreferences() };
  beforeEach(() => {
    env.storage = new MemoryStorage();
    env.device = devicePreferences();
    Object.defineProperty(window, "localStorage", {
      configurable: true,
      get: () => env.storage,
    });
    vi.stubGlobal("matchMedia", env.device.matchMedia);
    window.history.replaceState(null, "", "/");
    for (const attribute of [...document.documentElement.attributes])
      if (attribute.name.startsWith("data-"))
        document.documentElement.removeAttribute(attribute.name);
    Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
      configurable: true,
      value: function (this: HTMLDialogElement) {
        this.setAttribute("open", "");
        this.querySelector<HTMLElement>("select, button")?.focus();
      },
    });
    Object.defineProperty(HTMLDialogElement.prototype, "close", {
      configurable: true,
      value: function (this: HTMLDialogElement) {
        if (!this.open) return;
        this.removeAttribute("open");
        this.dispatchEvent(new Event("close"));
      },
    });
  });
  afterEach(() => {
    cleanup();
    for (const controller of controllers.splice(0)) controller.stop();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    Object.defineProperty(window, "localStorage", originalStorage);
    for (const [name, descriptor] of dialogMethods) {
      if (descriptor)
        Object.defineProperty(HTMLDialogElement.prototype, name, descriptor);
      else Reflect.deleteProperty(HTMLDialogElement.prototype, name);
    }
  });
  function controller(root: HTMLElement = document.documentElement) {
    const value = createAppearanceController({ root });
    controllers.push(value);
    return value;
  }
  function mount() {
    const appearance = controller();
    appearance.start();
    const view = render(
      <header>
        <AppearancePicker controller={appearance} />
      </header>,
    );
    const dialog = openSettings();
    return {
      appearance,
      dialog,
      dispose() {
        view.unmount();
        appearance.stop();
      },
    };
  }
  function protect() {
    env.storage.setItem(SessionStorageKey, protectedSession);
    env.storage.setItem(unrelatedKey, "keep byte-for-byte");
  }
  function expectProtected() {
    expect(env.storage.values.get(SessionStorageKey)).toBe(protectedSession);
    expect(env.storage.values.get(unrelatedKey)).toBe("keep byte-for-byte");
  }
  function produceRecord() {
    const app = mount();
    selectSetting("Palette", savedChoices.palette);
    selectSetting("Appearance", savedChoices.appearance);
    selectSetting("Reduced motion", savedChoices.motion);
    app.dispose();
    const entries = [...env.storage.values].filter(
      ([key]) => ![SessionStorageKey, unrelatedKey].includes(key),
    );
    // Test-schema convention: one versioned JSON record; no key/field names or
    // version number are prescribed. The record comes from real UI writes.
    expect(
      entries,
      "UI changes produce one independent settings record",
    ).toHaveLength(1);
    const [key, raw] = entries[0];
    const record = JSON.parse(raw) as Record<string, unknown>;
    expect(record).toBeTypeOf("object");
    expect(record).not.toBeNull();
    expect(Array.isArray(record)).toBe(false);
    return { key, raw, record };
  }
  return { env, controller, mount, protect, expectProtected, produceRecord };
}

// Find serialized preference leaves by their public enum values, not private
// field names. The immutable UI-produced record is copied before corruption.
export function pathsTo(
  record: Record<string, unknown>,
  value: unknown,
): string[][] {
  const paths: string[][] = [];
  function walk(current: Record<string, unknown>, path: string[]) {
    for (const [key, child] of Object.entries(current)) {
      if (child === value) paths.push([...path, key]);
      else if (child && typeof child === "object" && !Array.isArray(child))
        walk(child as Record<string, unknown>, [...path, key]);
    }
  }
  walk(record, []);
  return paths;
}
export function corrupt(
  record: Record<string, unknown>,
  path: string[],
  value: unknown,
  remove = false,
) {
  const result = JSON.parse(JSON.stringify(record)) as Record<string, unknown>;
  let parent = result;
  for (const key of path.slice(0, -1))
    parent = parent[key] as Record<string, unknown>;
  if (remove) delete parent[path[path.length - 1]];
  else parent[path[path.length - 1]] = value;
  return result;
}

// Additive public test seam for deterministic policy, not rendered timing:
// AppearanceSnapshot adds motion=system/reduce/allow and resolvedMotion=reduce/allow.
export function expectMotion(
  controller: AppearanceController,
  motion: string,
  resolvedMotion: "reduce" | "allow",
) {
  expect(controller.getSnapshot()).toMatchObject({ motion, resolvedMotion });
}
