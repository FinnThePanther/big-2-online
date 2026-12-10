// @vitest-environment jsdom
import {
  TelegramInitParamsStorageKey,
  TelegramScriptTimeoutMs,
  TelegramScriptUrl,
  hasTelegramLaunchHint,
  loadTelegramScript,
  needsTelegramScript,
  type TelegramWindowLike,
} from "../../frontend/src/telegram/loader";
import { FaultyStorage, MemoryStorage } from "./fakeStorage";

function makeWindow(
  overrides: Partial<TelegramWindowLike> = {},
): TelegramWindowLike {
  return {
    location: { hash: "", search: "" },
    sessionStorage: new MemoryStorage(),
    ...overrides,
  };
}

describe("Telegram launch hint detection", () => {
  it("returns false for a standalone web browser without Telegram hints", () => {
    const win = makeWindow({
      location: { hash: "#section", search: "?room=ABCD12" },
    });

    expect(hasTelegramLaunchHint(win)).toBe(false);
    expect(needsTelegramScript(win)).toBe(false);
  });

  it("ignores query or hash values that only mention tgWebAppData as a parameter value", () => {
    const win = makeWindow({
      location: { hash: "#note=tgWebAppData", search: "?ref=tgWebAppPlatform" },
    });

    expect(hasTelegramLaunchHint(win)).toBe(false);
  });

  it.each([
    [
      "tgWebAppData in hash",
      { location: { hash: "#tgWebAppData=user%3D1", search: "" } },
    ],
    [
      "tgWebAppVersion in hash",
      { location: { hash: "#foo=1&tgWebAppVersion=8.0", search: "" } },
    ],
    [
      "tgWebAppPlatform in search",
      { location: { hash: "", search: "?tgWebAppPlatform=ios" } },
    ],
    [
      "tgWebAppData in search",
      { location: { hash: "", search: "?room=ABCD12&tgWebAppData=abc" } },
    ],
    ["TelegramWebviewProxy global", { TelegramWebviewProxy: {} }],
  ] as const)(
    "detects %s and requires script when WebApp is not yet loaded",
    (_label, patch) => {
      const win = makeWindow(patch);

      expect(hasTelegramLaunchHint(win)).toBe(true);
      expect(needsTelegramScript(win)).toBe(true);
    },
  );

  it("detects non-empty sessionStorage __telegram__initParams on reload", () => {
    const storage = new MemoryStorage();
    storage.setItem(
      TelegramInitParamsStorageKey,
      JSON.stringify({ tgWebAppData: "user=1" }),
    );
    const win = makeWindow({ sessionStorage: storage });

    expect(hasTelegramLaunchHint(win)).toBe(true);
    expect(needsTelegramScript(win)).toBe(true);
  });

  it("handles sessionStorage access errors without throwing", () => {
    const win = makeWindow({ sessionStorage: new FaultyStorage(["getItem"]) });

    expect(hasTelegramLaunchHint(win)).toBe(false);
    expect(needsTelegramScript(win)).toBe(false);
  });

  it("detects already-loaded window.Telegram.WebApp.initData without needing another script", () => {
    const win = makeWindow({
      Telegram: { WebApp: { initData: "query_id=1&hash=abc" } },
    });

    expect(hasTelegramLaunchHint(win)).toBe(true);
    expect(needsTelegramScript(win)).toBe(false);
  });

  it("does not need script injection when a hint exists and window.Telegram.WebApp is already defined", () => {
    const win = makeWindow({
      location: { hash: "#tgWebAppData=abc", search: "" },
      Telegram: { WebApp: {} },
    });

    expect(hasTelegramLaunchHint(win)).toBe(true);
    expect(needsTelegramScript(win)).toBe(false);
  });
});

describe("loadTelegramScript", () => {
  beforeEach(() => {
    document.head.innerHTML = "";
  });

  afterEach(() => {
    vi.useRealTimers();
    document.head.innerHTML = "";
  });

  it("injects the official Telegram script and resolves true on load", async () => {
    const win = makeWindow({
      location: { hash: "#tgWebAppData=abc", search: "" },
    });

    const pending = loadTelegramScript({ win, doc: document });
    const scripts = document.head.querySelectorAll("script");
    expect(scripts).toHaveLength(1);
    expect(scripts[0].src).toBe(TelegramScriptUrl);

    scripts[0].dispatchEvent(new Event("load"));
    await expect(pending).resolves.toBe(true);
  });

  it("resolves false without throwing when script loading errors", async () => {
    const win = makeWindow({
      location: { hash: "#tgWebAppData=abc", search: "" },
    });

    const pending = loadTelegramScript({ win, doc: document });
    const script = document.head.querySelector("script")!;
    script.dispatchEvent(new Event("error"));

    await expect(pending).resolves.toBe(false);
  });

  it("resolves false after the 3-second default timeout when the script stalls", async () => {
    vi.useFakeTimers();
    const win = makeWindow({
      location: { hash: "#tgWebAppData=abc", search: "" },
    });

    expect(TelegramScriptTimeoutMs).toBe(3000);
    const pending = loadTelegramScript({ win, doc: document });

    await vi.advanceTimersByTimeAsync(2999);
    let settled = false;
    void pending.then(() => {
      settled = true;
    });
    await Promise.resolve();
    expect(settled).toBe(false);

    await vi.advanceTimersByTimeAsync(1);
    await expect(pending).resolves.toBe(false);
  });

  it("returns false and injects zero scripts when no Telegram hint is present", async () => {
    const win = makeWindow();

    await expect(loadTelegramScript({ win, doc: document })).resolves.toBe(
      false,
    );
    expect(document.head.querySelectorAll("script")).toHaveLength(0);
  });

  it("returns true and injects zero scripts when WebApp is already loaded", async () => {
    const win = makeWindow({
      location: { hash: "#tgWebAppData=abc", search: "" },
      Telegram: { WebApp: { initData: "abc" } },
    });

    await expect(loadTelegramScript({ win, doc: document })).resolves.toBe(
      true,
    );
    expect(document.head.querySelectorAll("script")).toHaveLength(0);
  });

  it("treats tgWebAppStartParam in query search as a Telegram launch hint", () => {
    const win = makeWindow({
      location: { hash: "", search: "?tgWebAppStartParam=room_ABC234" },
    });
    expect(hasTelegramLaunchHint(win)).toBe(true);
    expect(needsTelegramScript(win)).toBe(true);
  });
});
