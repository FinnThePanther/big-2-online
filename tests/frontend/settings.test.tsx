// @vitest-environment jsdom
import { act, fireEvent, within } from "@testing-library/react";
import { SessionStorageKey } from "../../frontend/src/session/session";
import {
  corrupt,
  defaults,
  expectChoices,
  expectMotion,
  installSettingsHarness,
  pathsTo,
  savedChoices,
  selectSetting,
  unrelatedKey,
} from "./settingsHarness";

const h = installSettingsHarness();

function versionPath(record: Record<string, unknown>) {
  const paths: string[][] = [];
  function find(value: Record<string, unknown>, path: string[]) {
    for (const [key, child] of Object.entries(value)) {
      if (/^(version|schema_?version|v)$/i.test(key))
        paths.push([...path, key]);
      else if (child && typeof child === "object" && !Array.isArray(child))
        find(child as Record<string, unknown>, [...path, key]);
    }
  }
  find(record, []);
  expect(
    paths,
    "versioned settings record exposes one discriminator",
  ).toHaveLength(1);
  return paths[0];
}

describe("DEV-158 preference restoration and validation (AC-02/03/06/07)", () => {
  it("restores all three UI-produced choices synchronously and never modifies session or unrelated data", () => {
    h.protect();
    h.produceRecord();
    h.env.device.color.change(false);
    h.env.device.motion.change(false);
    const appearance = h.controller();
    const root = document.documentElement;
    appearance.start();
    expect(appearance.getSnapshot()).toMatchObject({
      palette: "purple",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    expectMotion(appearance, "reduce", "reduce");
    expect(root.dataset.palette).toBe("purple");
    expect(root.dataset.resolvedAppearance).toBe("dark");
    appearance.stop();
    const reload = h.mount();
    expectChoices(savedChoices);
    expectMotion(reload.appearance, "reduce", "reduce");
    h.expectProtected();
  });

  it("restores selected System modes and recomputes both OS values after reload", () => {
    const first = h.mount();
    selectSetting("Palette", "Orange");
    expectChoices({
      palette: "Orange",
      appearance: "System",
      motion: "System",
    });
    expectMotion(first.appearance, "system", "allow");
    first.dispose();
    h.env.device.color.change(true);
    h.env.device.motion.change(true);
    const reload = h.mount();
    expectChoices({
      palette: "Orange",
      appearance: "System",
      motion: "System",
    });
    expect(reload.appearance.getSnapshot()).toMatchObject({
      palette: "orange",
      appearance: "system",
      resolvedAppearance: "dark",
    });
    expectMotion(reload.appearance, "system", "reduce");
  });

  it.each([
    ["missing", null],
    ["empty", ""],
    ["malformed", "{not-json"],
    ["null", "null"],
    ["array", "[]"],
    ["string", '"purple"'],
    ["number", "42"],
    ["boolean", "true"],
    ["empty record", "{}"],
  ])(
    "uses complete defaults for %s settings, with current OS resolution (N-01)",
    (_label, raw) => {
      h.protect();
      const saved = h.produceRecord();
      if (raw === null) h.env.storage.removeItem(saved.key);
      else h.env.storage.setItem(saved.key, raw);
      h.env.device.color.change(true);
      h.env.device.motion.change(true);
      const reload = h.mount();
      expectChoices(defaults);
      expect(reload.appearance.getSnapshot()).toMatchObject({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance: "dark",
      });
      expectMotion(reload.appearance, "system", "reduce");
      h.expectProtected();
    },
  );

  const fields = [
    ["palette", "purple"],
    ["appearance", "dark"],
    ["motion", "reduce"],
  ] as const;
  it.each(fields)(
    "defaults the entire record when required %s is missing (N-02)",
    (_field, value) => {
      h.protect();
      const saved = h.produceRecord();
      const paths = pathsTo(saved.record, value);
      expect(paths, `UI record has one ${value} preference leaf`).toHaveLength(
        1,
      );
      h.env.storage.setItem(
        saved.key,
        JSON.stringify(corrupt(saved.record, paths[0], undefined, true)),
      );
      const reload = h.mount();
      expectChoices(defaults);
      expect(reload.appearance.getSnapshot()).toMatchObject({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance: "light",
      });
      expectMotion(reload.appearance, "system", "allow");
      h.expectProtected();
    },
  );

  it.each(
    fields.flatMap(([field, value]) =>
      [null, 7, true, [], {}, "unknown", '<img src=x onerror="alert(1)">'].map(
        (invalid) => ({ field, value, invalid }),
      ),
    ),
  )(
    "rejects invalid $field=$invalid without partial restoration or injection (N-02)",
    ({ value, invalid }) => {
      h.protect();
      const saved = h.produceRecord();
      const paths = pathsTo(saved.record, value);
      expect(paths).toHaveLength(1);
      h.env.storage.setItem(
        saved.key,
        JSON.stringify(corrupt(saved.record, paths[0], invalid)),
      );
      const reload = h.mount();
      expectChoices(defaults);
      expect(reload.appearance.getSnapshot()).toMatchObject({
        palette: "monochrome",
        appearance: "system",
        resolvedAppearance: "light",
      });
      expectMotion(reload.appearance, "system", "allow");
      expect(document.querySelector("img[onerror]")).toBeNull();
      expect(document.documentElement.getAttribute("style")).toBeNull();
      h.expectProtected();
    },
  );

  it.each(["DEV-158-incompatible-version", -1, null, [], {}, true, undefined])(
    "rejects an incompatible/missing UI-record version %s rather than migrating (N-02)",
    (invalid) => {
      h.protect();
      const saved = h.produceRecord();
      const version = versionPath(saved.record);
      h.env.storage.setItem(
        saved.key,
        JSON.stringify(
          corrupt(saved.record, version, invalid, invalid === undefined),
        ),
      );
      const reload = h.mount();
      expectChoices(defaults);
      expectMotion(reload.appearance, "system", "allow");
      h.expectProtected();
    },
  );

  it("rejects a same-type future version from the UI-produced schema, including positive numeric versions (N-02)", () => {
    h.protect();
    const saved = h.produceRecord();
    const path = versionPath(saved.record);
    const supported = path.reduce<unknown>(
      (value, key) => (value as Record<string, unknown>)[key],
      saved.record,
    );
    let future: unknown;
    if (typeof supported === "number") {
      future = Math.max(0, supported) + 1;
      expect(Number.isFinite(future)).toBe(true);
      expect(future).toBeGreaterThan(supported);
      expect(future).toBeGreaterThan(0);
    } else {
      expect(typeof supported).toBe("string");
      // Preserve a numeric/version-string format (1, v1, 1.0.0), when present.
      const text = String(supported);
      const incremented = text.replace(/\d+(?!.*\d)/, (digits) =>
        String(Number(digits) + 1).padStart(digits.length, "0"),
      );
      future = incremented === text ? `${text}-future` : incremented;
    }
    expect(typeof future).toBe(typeof supported);
    expect(future).not.toEqual(supported);
    h.env.storage.setItem(
      saved.key,
      JSON.stringify(corrupt(saved.record, path, future)),
    );
    const reload = h.mount();
    expectChoices(defaults);
    expect(reload.appearance.getSnapshot()).toMatchObject({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "light",
    });
    expectMotion(reload.appearance, "system", "allow");
    h.expectProtected();
  });

  it("ignores harmless extra properties while restoring all valid preferences", () => {
    h.protect();
    const saved = h.produceRecord();
    h.env.storage.setItem(
      saved.key,
      JSON.stringify({
        ...saved.record,
        harmlessFutureSetting: { nested: ["unknown", 17] },
      }),
    );
    h.mount();
    expectChoices(savedChoices);
    h.expectProtected();
  });
});

describe("DEV-158 storage failures (AC-08; N-03)", () => {
  it.each(["unavailable", "getter", "getItem"])(
    "uses defaults when %s throws and still permits live settings",
    (failure) => {
      h.protect();
      const old = h.produceRecord();
      if (failure === "unavailable")
        vi.spyOn(window, "localStorage", "get").mockReturnValue(
          undefined as unknown as Storage,
        );
      else if (failure === "getter")
        vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
          throw new DOMException("blocked", "SecurityError");
        });
      else
        vi.spyOn(h.env.storage, "getItem").mockImplementation(() => {
          throw new Error("read denied");
        });
      const app = h.mount();
      expectChoices(defaults);
      selectSetting("Palette", "Blue");
      selectSetting("Appearance", "Light");
      selectSetting("Reduced motion", "Allow");
      expectChoices({ palette: "Blue", appearance: "Light", motion: "Allow" });
      expect(app.appearance.getSnapshot()).toMatchObject({
        palette: "blue",
        appearance: "light",
        resolvedAppearance: "light",
      });
      expectMotion(app.appearance, "allow", "allow");
      if (failure === "getter" || failure === "unavailable")
        expect(h.env.storage.values.get(old.key)).toBe(old.raw);
      h.expectProtected();
    },
  );

  it.each(["blocked", "quota"])(
    "keeps all current selections after a %s write and reopening the dialog",
    (failure) => {
      h.protect();
      const old = h.produceRecord();
      vi.spyOn(h.env.storage, "setItem").mockImplementation(() => {
        throw failure === "quota"
          ? new DOMException("full", "QuotaExceededError")
          : new DOMException("blocked", "SecurityError");
      });
      const app = h.mount();
      expectChoices(savedChoices);
      selectSetting("Palette", "Orange");
      selectSetting("Appearance", "Light");
      selectSetting("Reduced motion", "Allow");
      const next = { palette: "Orange", appearance: "Light", motion: "Allow" };
      expectChoices(next);
      expectMotion(app.appearance, "allow", "allow");
      fireEvent.click(
        within(app.dialog).getByRole("button", { name: "Close" }),
      );
      fireEvent.click(
        within(document.body).getByRole("button", { name: "Settings" }),
      );
      expectChoices(next);
      expect(h.env.storage.values.get(old.key)).toBe(old.raw);
      h.expectProtected();
    },
  );

  it("does not clear/rewrite session or unrelated storage even if corrupt-settings recovery cannot remove data", () => {
    h.protect();
    const saved = h.produceRecord();
    h.env.storage.setItem(saved.key, "{");
    const remove = vi
      .spyOn(h.env.storage, "removeItem")
      .mockImplementation(() => {
        throw new Error("remove blocked");
      });
    const clear = vi.spyOn(h.env.storage, "clear");
    const write = vi.spyOn(h.env.storage, "setItem");
    h.mount();
    expectChoices(defaults);
    selectSetting("Palette", "Red");
    expectChoices({ ...defaults, palette: "Red" });
    expect(clear).not.toHaveBeenCalled();
    expect(
      remove.mock.calls.every(
        ([key]) => ![SessionStorageKey, unrelatedKey].includes(key),
      ),
    ).toBe(true);
    expect(
      write.mock.calls.every(
        ([key]) => ![SessionStorageKey, unrelatedKey].includes(key),
      ),
    ).toBe(true);
    h.expectProtected();
  });
});

describe("DEV-158 public motion policy (AC-03; deterministic policy, NOT animation timing)", () => {
  it("starts System/Allow synchronously, follows OS live without changing controls, and cleans up subscriptions", () => {
    const appearance = h.controller();
    const notify = vi.fn();
    const unsubscribe = appearance.subscribe(notify);
    appearance.start();
    appearance.start();
    expectMotion(appearance, "system", "allow");
    act(() => h.env.device.motion.change(true));
    expectMotion(appearance, "system", "reduce");
    expect(notify).toHaveBeenCalled();
    expect(h.env.device.motion.listeners.size).toBe(1);
    appearance.stop();
    expect(h.env.device.motion.listeners.size).toBe(0);
    const notifications = notify.mock.calls.length;
    act(() => h.env.device.motion.change(false));
    expect(notify).toHaveBeenCalledTimes(notifications);
    appearance.start();
    expectMotion(appearance, "system", "allow");
    expect(h.env.device.motion.listeners.size).toBe(1);
    unsubscribe();
  });

  it("Reduce overrides a normal OS; Allow overrides a reducing OS; System immediately resumes current OS (N-04)", () => {
    const app = h.mount();
    selectSetting("Reduced motion", "Reduce");
    expectMotion(app.appearance, "reduce", "reduce");
    act(() => h.env.device.motion.change(true));
    act(() => h.env.device.motion.change(false));
    expectMotion(app.appearance, "reduce", "reduce");
    act(() => h.env.device.motion.change(true));
    selectSetting("Reduced motion", "Allow");
    expectMotion(app.appearance, "allow", "allow");
    act(() => h.env.device.motion.change(false));
    act(() => h.env.device.motion.change(true));
    expectMotion(app.appearance, "allow", "allow");
    selectSetting("Reduced motion", "System");
    expectMotion(app.appearance, "system", "reduce");
    act(() => h.env.device.motion.change(false));
    expectMotion(app.appearance, "system", "allow");
    expectChoices(defaults);
  });

  it.each(["absent", "throwing"])(
    "uses Light/normal System fallback when OS detection is %s (N-05)",
    (failure) => {
      vi.stubGlobal(
        "matchMedia",
        failure === "absent"
          ? undefined
          : () => {
              throw new Error("unsupported");
            },
      );
      const app = h.mount();
      expectChoices(defaults);
      expect(app.appearance.getSnapshot()).toMatchObject({
        appearance: "system",
        resolvedAppearance: "light",
      });
      expectMotion(app.appearance, "system", "allow");
      selectSetting("Reduced motion", "Reduce");
      expectMotion(app.appearance, "reduce", "reduce");
      selectSetting("Reduced motion", "Allow");
      expectMotion(app.appearance, "allow", "allow");
      selectSetting("Reduced motion", "System");
      expectMotion(app.appearance, "system", "allow");
    },
  );

  it.each(["color", "motion"])(
    "keeps %s detection failure independent from the other preference",
    (failure) => {
      h.env.device.motion.change(true);
      h.env.device.color.change(true);
      vi.stubGlobal("matchMedia", (query: string) => {
        if (
          query.includes(
            failure === "color" ? "color-scheme" : "reduced-motion",
          )
        )
          throw new Error("query unavailable");
        return h.env.device.matchMedia(query);
      });
      const app = h.mount();
      expect(app.appearance.getSnapshot()).toMatchObject({
        resolvedAppearance: failure === "color" ? "light" : "dark",
      });
      expectMotion(
        app.appearance,
        "system",
        failure === "color" ? "reduce" : "allow",
      );
    },
  );
});
