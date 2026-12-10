// @vitest-environment jsdom
import {
  createTelegramAdapter,
  isActiveIncompleteGame,
  syncTelegramTheme,
  type TelegramEventName,
  type TelegramWebApp,
} from "../../frontend/src/telegram/adapter";
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import type { ClientSnapshot } from "../../frontend/src/net/client";
import type { RoomState } from "../../frontend/src/protocol/types";
import fixtures from "../protocol/fixtures.json";
import { installSettingsHarness } from "./settingsHarness";

function parseVersion(version: string): number[] {
  return version.split(".").map((part) => Number(part));
}

function versionAtLeast(current: string, min: string): boolean {
  const a = parseVersion(current);
  const b = parseVersion(min);
  const len = Math.max(a.length, b.length);
  for (let i = 0; i < len; i += 1) {
    const left = a[i] ?? 0;
    const right = b[i] ?? 0;
    if (left !== right) {
      return left > right;
    }
  }
  return true;
}

function createFakeWebApp(
  options: {
    initData?: unknown;
    version?: string | null;
    isActive?: boolean;
  } = {},
) {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const listeners: Record<TelegramEventName, Set<(event?: unknown) => void>> = {
    activated: new Set(),
    deactivated: new Set(),
    shareMessageSent: new Set(),
    shareMessageFailed: new Set(),
  };
  const version = options.version === undefined ? "8.0" : options.version;

  const webApp: TelegramWebApp = {
    initData:
      options.initData === undefined
        ? "user=%7B%22id%22%3A1%7D&hash=abc"
        : options.initData,
    isActive: options.isActive,
    ...(version === null
      ? {}
      : {
          isVersionAtLeast: (min: string) => {
            calls.push({ method: "isVersionAtLeast", args: [min] });
            return versionAtLeast(version, min);
          },
        }),
    ready: () => calls.push({ method: "ready", args: [] }),
    expand: () => calls.push({ method: "expand", args: [] }),
    disableVerticalSwipes: () =>
      calls.push({ method: "disableVerticalSwipes", args: [] }),
    setHeaderColor: (color: string) =>
      calls.push({ method: "setHeaderColor", args: [color] }),
    setBackgroundColor: (color: string) =>
      calls.push({ method: "setBackgroundColor", args: [color] }),
    setBottomBarColor: (color: string) =>
      calls.push({ method: "setBottomBarColor", args: [color] }),
    enableClosingConfirmation: () =>
      calls.push({ method: "enableClosingConfirmation", args: [] }),
    disableClosingConfirmation: () =>
      calls.push({ method: "disableClosingConfirmation", args: [] }),
    onEvent: (eventType, handler) => {
      calls.push({ method: "onEvent", args: [eventType] });
      listeners[eventType].add(handler);
    },
    offEvent: (eventType, handler) => {
      calls.push({ method: "offEvent", args: [eventType] });
      listeners[eventType].delete(handler);
    },
  };

  return {
    webApp,
    calls,
    listeners,
    emit(eventType: TelegramEventName) {
      for (const handler of [...listeners[eventType]]) handler();
    },
  };
}

describe("createTelegramAdapter detection and web no-ops", () => {
  it.each<[string, TelegramWebApp | null]>([
    ["null WebApp", null],
    ["missing initData", {}],
    ["empty initData", { initData: "" }],
    ["non-string initData", { initData: 12345 }],
  ])("reports non-Telegram and acts as safe no-op for %s", (_label, webApp) => {
    const ready = vi.fn();
    const adapter = createTelegramAdapter({
      webApp: webApp === null ? null : { ...webApp, ready },
    });

    expect(adapter.isTelegram()).toBe(false);
    expect(adapter.isActive()).toBe(true);
    adapter.start();
    adapter.applyThemeColor("#f4f6f1");
    adapter.setClosingConfirmation(true);
    adapter.setClosingConfirmation(false);
    const unsubscribe = adapter.subscribeActivation({
      onActivated: vi.fn(),
      onDeactivated: vi.fn(),
    });
    unsubscribe();

    expect(ready).not.toHaveBeenCalled();
  });

  it("detects Telegram when initData is a non-empty string", () => {
    const fake = createFakeWebApp();
    const adapter = createTelegramAdapter({ webApp: fake.webApp });

    expect(adapter.isTelegram()).toBe(true);
  });
});

describe("createTelegramAdapter startup, version gating, and resilience", () => {
  it("calls ready, expand, and disableVerticalSwipes on startup for Bot API 8.0", () => {
    const fake = createFakeWebApp({ version: "8.0" });
    const adapter = createTelegramAdapter({ webApp: fake.webApp });

    adapter.start();

    expect(fake.calls.filter((c) => c.method !== "isVersionAtLeast")).toEqual([
      { method: "ready", args: [] },
      { method: "expand", args: [] },
      { method: "disableVerticalSwipes", args: [] },
    ]);
  });

  it("gates version-sensitive methods according to Bot API minimums", () => {
    const fake60 = createFakeWebApp({ version: "6.0" });
    const adapter60 = createTelegramAdapter({ webApp: fake60.webApp });
    adapter60.start();
    adapter60.applyThemeColor("#101917");
    adapter60.setClosingConfirmation(true);
    const unsub60 = adapter60.subscribeActivation({
      onActivated: vi.fn(),
      onDeactivated: vi.fn(),
    });
    unsub60();

    expect(
      fake60.calls
        .filter((c) => c.method !== "isVersionAtLeast")
        .map((c) => c.method),
    ).toEqual(["ready", "expand"]);

    const fake61 = createFakeWebApp({ version: "6.1" });
    const adapter61 = createTelegramAdapter({ webApp: fake61.webApp });
    adapter61.applyThemeColor("#101917");
    adapter61.setClosingConfirmation(true);
    expect(
      fake61.calls
        .filter((c) => c.method !== "isVersionAtLeast")
        .map((c) => c.method),
    ).toEqual(["setBackgroundColor"]);

    const fake69 = createFakeWebApp({ version: "6.9" });
    const adapter69 = createTelegramAdapter({ webApp: fake69.webApp });
    adapter69.start();
    adapter69.applyThemeColor("#101917");
    adapter69.setClosingConfirmation(true);
    expect(
      fake69.calls
        .filter((c) => c.method !== "isVersionAtLeast")
        .map((c) => c.method),
    ).toEqual([
      "ready",
      "expand",
      "setHeaderColor",
      "setBackgroundColor",
      "enableClosingConfirmation",
    ]);

    const fake710 = createFakeWebApp({ version: "7.10" });
    const adapter710 = createTelegramAdapter({ webApp: fake710.webApp });
    adapter710.start();
    adapter710.applyThemeColor("#101917");
    const unsub710 = adapter710.subscribeActivation({
      onActivated: vi.fn(),
      onDeactivated: vi.fn(),
    });
    unsub710();
    expect(
      fake710.calls
        .filter((c) => c.method !== "isVersionAtLeast")
        .map((c) => c.method),
    ).toEqual([
      "ready",
      "expand",
      "disableVerticalSwipes",
      "setHeaderColor",
      "setBackgroundColor",
      "setBottomBarColor",
    ]);
  });

  it("falls back to feature detection when isVersionAtLeast is absent", () => {
    const fake = createFakeWebApp({ version: null });
    const adapter = createTelegramAdapter({ webApp: fake.webApp });

    adapter.start();
    adapter.applyThemeColor("#f4f6f1");
    adapter.setClosingConfirmation(true);
    const unsub = adapter.subscribeActivation({
      onActivated: vi.fn(),
      onDeactivated: vi.fn(),
    });
    unsub();

    expect(fake.calls.map((c) => c.method)).toEqual([
      "ready",
      "expand",
      "disableVerticalSwipes",
      "setHeaderColor",
      "setBackgroundColor",
      "setBottomBarColor",
      "enableClosingConfirmation",
      "onEvent",
      "onEvent",
      "offEvent",
      "offEvent",
    ]);
  });

  it("swallows unexpected throws from WebApp methods and isVersionAtLeast", () => {
    const throwingApp: TelegramWebApp = {
      initData: "user=1&hash=abc",
      isVersionAtLeast: () => {
        throw new Error("boom version");
      },
      ready: () => {
        throw new Error("boom ready");
      },
      expand: () => {
        throw new Error("boom expand");
      },
      disableVerticalSwipes: () => {
        throw new Error("boom swipes");
      },
      setHeaderColor: () => {
        throw new Error("boom header");
      },
      setBackgroundColor: () => {
        throw new Error("boom bg");
      },
      setBottomBarColor: () => {
        throw new Error("boom bottom");
      },
      enableClosingConfirmation: () => {
        throw new Error("boom confirm");
      },
      disableClosingConfirmation: () => {
        throw new Error("boom disable confirm");
      },
      onEvent: () => {
        throw new Error("boom onEvent");
      },
      offEvent: () => {
        throw new Error("boom offEvent");
      },
    };
    const adapter = createTelegramAdapter({ webApp: throwingApp });

    expect(() => adapter.start()).not.toThrow();
    expect(() => adapter.applyThemeColor("#101917")).not.toThrow();
    expect(() => adapter.setClosingConfirmation(true)).not.toThrow();
    expect(() => adapter.setClosingConfirmation(false)).not.toThrow();
    expect(() => {
      const unsub = adapter.subscribeActivation({
        onActivated: vi.fn(),
        onDeactivated: vi.fn(),
      });
      unsub();
    }).not.toThrow();
  });
});

describe("closing confirmation deduplication and active-game predicate", () => {
  it("deduplicates repeated setClosingConfirmation calls and toggles on change", () => {
    const fake = createFakeWebApp({ version: "8.0" });
    const adapter = createTelegramAdapter({ webApp: fake.webApp });

    adapter.setClosingConfirmation(false);
    adapter.setClosingConfirmation(false);
    adapter.setClosingConfirmation(true);
    adapter.setClosingConfirmation(true);
    adapter.setClosingConfirmation(false);
    adapter.setClosingConfirmation(false);

    expect(
      fake.calls
        .filter((c) => c.method !== "isVersionAtLeast")
        .map((c) => c.method),
    ).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
      "disableClosingConfirmation",
    ]);
  });

  it("enables closing confirmation only for started incomplete games while ready or reconnecting", () => {
    const lobbyRoom = fixtures.events.lobby.state as unknown as RoomState;
    const activeRoom = fixtures.events.game_started
      .state as unknown as RoomState;
    const completedRoom: RoomState = {
      ...activeRoom,
      game: { ...activeRoom.game!, complete: true },
    };

    const cases: Array<[string, ClientSnapshot, boolean]> = [
      ["connecting", { status: "connecting", room: null, close: null }, false],
      [
        "unstarted lobby",
        { status: "ready", room: lobbyRoom, close: null },
        false,
      ],
      [
        "started incomplete game (ready)",
        { status: "ready", room: activeRoom, close: null },
        true,
      ],
      [
        "started incomplete game (reconnecting)",
        { status: "reconnecting", room: activeRoom, close: null },
        true,
      ],
      [
        "completed game",
        { status: "ready", room: completedRoom, close: null },
        false,
      ],
      [
        "closed terminal state during game",
        {
          status: "closed",
          room: activeRoom,
          close: { code: 4001, reason: "replaced", retryable: false },
        },
        false,
      ],
    ];

    for (const [_label, snapshot, expected] of cases) {
      expect(isActiveIncompleteGame(snapshot)).toBe(expected);
    }
  });
});

describe("syncTelegramTheme", () => {
  const h = installSettingsHarness();

  it("reads --color-page-bg on startup, palette change, appearance change, and OS theme change", () => {
    const fake = createFakeWebApp({ version: "8.0" });
    const adapter = createTelegramAdapter({ webApp: fake.webApp });
    const appearance = createAppearanceController();
    appearance.start();

    const paletteColors: Record<string, string> = {
      "monochrome:light": "#f5f5f5",
      "monochrome:dark": "#171717",
      "green:light": "#f4f6f1",
      "green:dark": "#101917",
    };

    const fakeStyle = ((el: Element) => {
      const root = el as HTMLElement;
      const key = `${root.dataset.palette}:${root.dataset.resolvedAppearance}`;
      return {
        getPropertyValue: (prop: string) =>
          prop === "--color-page-bg" ? (paletteColors[key] ?? "") : "",
      } as CSSStyleDeclaration;
    }) as typeof window.getComputedStyle;

    const stopSync = syncTelegramTheme(adapter, appearance, {
      getComputedStyle: fakeStyle,
    });

    const colorCalls = () =>
      fake.calls.filter((c) =>
        ["setHeaderColor", "setBackgroundColor", "setBottomBarColor"].includes(
          c.method,
        ),
      );

    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#f5f5f5"] },
      { method: "setBackgroundColor", args: ["#f5f5f5"] },
      { method: "setBottomBarColor", args: ["#f5f5f5"] },
    ]);

    fake.calls.length = 0;
    appearance.setPalette("green");
    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#f4f6f1"] },
      { method: "setBackgroundColor", args: ["#f4f6f1"] },
      { method: "setBottomBarColor", args: ["#f4f6f1"] },
    ]);

    fake.calls.length = 0;
    h.env.device.color.change(true);
    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#101917"] },
      { method: "setBackgroundColor", args: ["#101917"] },
      { method: "setBottomBarColor", args: ["#101917"] },
    ]);

    fake.calls.length = 0;
    appearance.setAppearance("light");
    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#f4f6f1"] },
      { method: "setBackgroundColor", args: ["#f4f6f1"] },
      { method: "setBottomBarColor", args: ["#f4f6f1"] },
    ]);

    stopSync();
    fake.calls.length = 0;
    appearance.setPalette("monochrome");
    expect(colorCalls()).toEqual([]);

    appearance.stop();
  });

  it("ignores invalid or empty CSS custom property values", () => {
    const fake = createFakeWebApp({ version: "8.0" });
    const adapter = createTelegramAdapter({ webApp: fake.webApp });

    adapter.applyThemeColor("");
    adapter.applyThemeColor("rgb(245, 245, 245)");
    adapter.applyThemeColor("#fff");

    expect(fake.calls.filter((c) => c.method !== "isVersionAtLeast")).toEqual(
      [],
    );
  });
});

describe("TelegramAdapter launch payload accessors", () => {
  it("returns null outside Telegram", () => {
    const adapter = createTelegramAdapter({ webApp: null });
    expect(adapter.getInitData()).toBeNull();
    expect(adapter.getStartParam()).toBeNull();
    expect(adapter.getAuthDate()).toBeNull();
  });

  it("exposes initData, start_param, and numeric or string auth_date safely", () => {
    const adapter = createTelegramAdapter({
      webApp: {
        initData: "auth_date=1735689600&user=%7B%22id%22%3A42%7D&hash=abc",
        initDataUnsafe: {
          start_param: "room_ABC234",
          auth_date: 1735689600,
        },
      },
    });
    expect(adapter.getInitData()).toBe(
      "auth_date=1735689600&user=%7B%22id%22%3A42%7D&hash=abc",
    );
    expect(adapter.getStartParam()).toBe("room_ABC234");
    expect(adapter.getAuthDate()).toBe(1735689600);

    const withStringDate = createTelegramAdapter({
      webApp: {
        initData: "user=42&hash=abc",
        initDataUnsafe: {
          start_param: "",
          auth_date: "1735689601",
        },
      },
    });
    expect(withStringDate.getStartParam()).toBeNull();
    expect(withStringDate.getAuthDate()).toBe(1735689601);
  });

  it("returns null when initDataUnsafe fields are invalid or throw", () => {
    const throwingApp: TelegramWebApp = {
      initData: "user=42&hash=abc",
      get initDataUnsafe(): never {
        throw new Error("denied");
      },
    };
    const throwingAdapter = createTelegramAdapter({ webApp: throwingApp });
    expect(throwingAdapter.getStartParam()).toBeNull();
    expect(throwingAdapter.getAuthDate()).toBeNull();

    const badValues = createTelegramAdapter({
      webApp: {
        initData: "user=42&hash=abc",
        initDataUnsafe: {
          start_param: 123,
          auth_date: Number.NaN,
        },
      },
    });
    expect(badValues.getStartParam()).toBeNull();
    expect(badValues.getAuthDate()).toBeNull();
  });
});

describe("TelegramAdapter shareMessage and openTelegramLink", () => {
  it("gates canShareMessage on active Telegram, version 8.0+, and function availability", () => {
    expect(createTelegramAdapter({ webApp: null }).canShareMessage()).toBe(
      false,
    );

    const oldClient = createTelegramAdapter({
      webApp: {
        initData: "user=1&hash=abc",
        isVersionAtLeast: () => false,
        shareMessage: vi.fn(),
      },
    });
    expect(oldClient.canShareMessage()).toBe(false);

    const missingFn = createTelegramAdapter({
      webApp: {
        initData: "user=1&hash=abc",
        isVersionAtLeast: () => true,
      },
    });
    expect(missingFn.canShareMessage()).toBe(false);

    const supported = createTelegramAdapter({
      webApp: {
        initData: "user=1&hash=abc",
        isVersionAtLeast: (v) => v === "8.0",
        shareMessage: vi.fn(),
      },
    });
    expect(supported.canShareMessage()).toBe(true);
  });

  it("distinguishes sent, cancelled (USER_DECLINED / callback false), and failed shareMessage outcomes and cleans up listeners", async () => {
    const makeShareApp = (
      impl: (
        id: string,
        cb: ((sent?: boolean) => void) | undefined,
        emit: (event: TelegramEventName, payload?: unknown) => void,
      ) => void,
    ) => {
      const listeners: Record<
        TelegramEventName,
        Set<(event?: unknown) => void>
      > = {
        activated: new Set(),
        deactivated: new Set(),
        shareMessageSent: new Set(),
        shareMessageFailed: new Set(),
      };
      const emit = (event: TelegramEventName, payload?: unknown) => {
        for (const fn of [...listeners[event]]) fn(payload);
      };
      const adapter = createTelegramAdapter({
        webApp: {
          initData: "user=1&hash=abc",
          isVersionAtLeast: () => true,
          onEvent: (event, fn) => listeners[event].add(fn),
          offEvent: (event, fn) => listeners[event].delete(fn),
          shareMessage: (id, cb) => impl(id, cb, emit),
        },
      });
      return { adapter, listeners };
    };

    const sentViaCallback = makeShareApp((_id, cb) => cb?.(true));
    await expect(sentViaCallback.adapter.shareMessage("msg-1")).resolves.toBe(
      "sent",
    );
    expect(sentViaCallback.listeners.shareMessageSent.size).toBe(0);
    expect(sentViaCallback.listeners.shareMessageFailed.size).toBe(0);

    const sentViaEvent = makeShareApp((_id, _cb, emit) =>
      emit("shareMessageSent"),
    );
    await expect(sentViaEvent.adapter.shareMessage("msg-2")).resolves.toBe(
      "sent",
    );

    const declined = makeShareApp((_id, cb, emit) => {
      emit("shareMessageFailed", { error: "USER_DECLINED" });
      cb?.(false);
    });
    await expect(declined.adapter.shareMessage("msg-3")).resolves.toBe(
      "cancelled",
    );

    const callbackFalseOnly = makeShareApp((_id, cb) => cb?.(false));
    await expect(callbackFalseOnly.adapter.shareMessage("msg-4")).resolves.toBe(
      "cancelled",
    );

    const expiredAfterCallback = makeShareApp((_id, cb, emit) => {
      cb?.(false);
      emit("shareMessageFailed", { error: "MESSAGE_EXPIRED" });
    });
    await expect(
      expiredAfterCallback.adapter.shareMessage("msg-5"),
    ).resolves.toBe("failed");
    expect(expiredAfterCallback.listeners.shareMessageFailed.size).toBe(0);

    const throwing = makeShareApp(() => {
      throw new Error("bridge boom");
    });
    await expect(throwing.adapter.shareMessage("msg-6")).resolves.toBe(
      "failed",
    );
    expect(throwing.listeners.shareMessageFailed.size).toBe(0);

    await expect(sentViaCallback.adapter.shareMessage("")).resolves.toBe(
      "failed",
    );
  });

  it("wraps openTelegramLink safely", () => {
    expect(
      createTelegramAdapter({ webApp: null }).openTelegramLink(
        "https://t.me/share/url?url=x",
      ),
    ).toBe(false);

    const openTelegramLink = vi.fn();
    const adapter = createTelegramAdapter({
      webApp: { initData: "user=1&hash=abc", openTelegramLink },
    });
    expect(adapter.openTelegramLink("")).toBe(false);
    expect(adapter.openTelegramLink("https://t.me/share/url?url=x")).toBe(true);
    expect(openTelegramLink).toHaveBeenCalledExactlyOnceWith(
      "https://t.me/share/url?url=x",
    );

    const throwing = createTelegramAdapter({
      webApp: {
        initData: "user=1&hash=abc",
        openTelegramLink: () => {
          throw new Error("denied");
        },
      },
    });
    expect(throwing.openTelegramLink("https://t.me/share/url?url=x")).toBe(
      false,
    );
  });
});

describe("createTelegramAdapter HapticFeedback and BackButton (TG-07)", () => {
  it.each<[string, TelegramWebApp | null]>([
    ["null WebApp", null],
    ["missing initData", {}],
    ["empty initData", { initData: "" }],
  ])("acts as silent no-op outside Telegram for %s", (_label, webApp) => {
    const selectionChanged = vi.fn();
    const impactOccurred = vi.fn();
    const notificationOccurred = vi.fn();
    const show = vi.fn();
    const hide = vi.fn();
    const onClick = vi.fn();
    const offClick = vi.fn();
    const adapter = createTelegramAdapter({
      webApp:
        webApp === null
          ? null
          : {
              ...webApp,
              HapticFeedback: {
                selectionChanged,
                impactOccurred,
                notificationOccurred,
              },
              BackButton: { show, hide, onClick, offClick },
            },
    });

    const handler = vi.fn();
    adapter.hapticSelectionChanged();
    adapter.hapticImpact("medium");
    adapter.hapticNotification("success");
    adapter.showBackButton();
    adapter.hideBackButton();
    adapter.onBackButtonClick(handler);
    adapter.offBackButtonClick(handler);

    expect(selectionChanged).not.toHaveBeenCalled();
    expect(impactOccurred).not.toHaveBeenCalled();
    expect(notificationOccurred).not.toHaveBeenCalled();
    expect(show).not.toHaveBeenCalled();
    expect(hide).not.toHaveBeenCalled();
    expect(onClick).not.toHaveBeenCalled();
    expect(offClick).not.toHaveBeenCalled();
  });

  it("gates HapticFeedback and BackButton on Bot API 6.1 and forwards exact arguments", () => {
    function makeAdapter(version: string | null) {
      const selectionChanged = vi.fn();
      const impactOccurred = vi.fn();
      const notificationOccurred = vi.fn();
      const show = vi.fn();
      const hide = vi.fn();
      const onClick = vi.fn();
      const offClick = vi.fn();
      const adapter = createTelegramAdapter({
        webApp: {
          initData: "user=%7B%22id%22%3A1%7D&hash=abc",
          ...(version === null
            ? {}
            : {
                isVersionAtLeast: (min: string) => versionAtLeast(version, min),
              }),
          HapticFeedback: {
            selectionChanged,
            impactOccurred,
            notificationOccurred,
          },
          BackButton: { show, hide, onClick, offClick },
        },
      });
      return {
        adapter,
        selectionChanged,
        impactOccurred,
        notificationOccurred,
        show,
        hide,
        onClick,
        offClick,
      };
    }

    const v60 = makeAdapter("6.0");
    const handler = vi.fn();
    v60.adapter.hapticSelectionChanged();
    v60.adapter.hapticImpact("medium");
    v60.adapter.hapticNotification("error");
    v60.adapter.showBackButton();
    v60.adapter.hideBackButton();
    v60.adapter.onBackButtonClick(handler);
    v60.adapter.offBackButtonClick(handler);
    expect(v60.selectionChanged).not.toHaveBeenCalled();
    expect(v60.impactOccurred).not.toHaveBeenCalled();
    expect(v60.notificationOccurred).not.toHaveBeenCalled();
    expect(v60.show).not.toHaveBeenCalled();
    expect(v60.hide).not.toHaveBeenCalled();
    expect(v60.onClick).not.toHaveBeenCalled();
    expect(v60.offClick).not.toHaveBeenCalled();

    for (const version of ["6.1", null] as const) {
      const supported = makeAdapter(version);
      const clickHandler = vi.fn();
      supported.adapter.hapticSelectionChanged();
      supported.adapter.hapticImpact("medium");
      supported.adapter.hapticImpact("light");
      supported.adapter.hapticNotification("success");
      supported.adapter.hapticNotification("error");
      supported.adapter.showBackButton();
      supported.adapter.onBackButtonClick(clickHandler);
      supported.adapter.offBackButtonClick(clickHandler);
      supported.adapter.hideBackButton();

      expect(supported.selectionChanged).toHaveBeenCalledTimes(1);
      expect(supported.impactOccurred).toHaveBeenNthCalledWith(1, "medium");
      expect(supported.impactOccurred).toHaveBeenNthCalledWith(2, "light");
      expect(supported.notificationOccurred).toHaveBeenNthCalledWith(
        1,
        "success",
      );
      expect(supported.notificationOccurred).toHaveBeenNthCalledWith(
        2,
        "error",
      );
      expect(supported.show).toHaveBeenCalledTimes(1);
      expect(supported.hide).toHaveBeenCalledTimes(1);
      expect(supported.onClick).toHaveBeenCalledExactlyOnceWith(clickHandler);
      expect(supported.offClick).toHaveBeenCalledExactlyOnceWith(clickHandler);
    }
  });

  it("handles missing sub-objects and throwing bridge methods without throwing", () => {
    const missing = createTelegramAdapter({
      webApp: { initData: "user=1&hash=abc", isVersionAtLeast: () => true },
    });
    expect(() => {
      missing.hapticSelectionChanged();
      missing.hapticImpact("light");
      missing.hapticNotification("warning");
      missing.showBackButton();
      missing.hideBackButton();
      missing.onBackButtonClick(() => {});
      missing.offBackButtonClick(() => {});
    }).not.toThrow();

    const boom = () => {
      throw new Error("bridge error");
    };
    const throwing = createTelegramAdapter({
      webApp: {
        initData: "user=1&hash=abc",
        isVersionAtLeast: () => true,
        HapticFeedback: {
          selectionChanged: boom,
          impactOccurred: boom,
          notificationOccurred: boom,
        },
        BackButton: {
          show: boom,
          hide: boom,
          onClick: boom,
          offClick: boom,
        },
      },
    });
    expect(() => {
      throwing.hapticSelectionChanged();
      throwing.hapticImpact("medium");
      throwing.hapticNotification("error");
      throwing.showBackButton();
      throwing.hideBackButton();
      throwing.onBackButtonClick(() => {});
      throwing.offBackButtonClick(() => {});
    }).not.toThrow();
  });
});
