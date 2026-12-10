// @vitest-environment jsdom
import indexHtml from "../../frontend/index.html?raw";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import App from "../../frontend/src/app/App";
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import type { WebSocketLike } from "../../frontend/src/net/client";
import { TypeSyncState } from "../../frontend/src/protocol/types";
import { SessionStorageKey } from "../../frontend/src/session/session";
import {
  createTelegramAdapter,
  type TelegramEventName,
  type TelegramWebApp,
} from "../../frontend/src/telegram/adapter";
import { TelegramScriptUrl } from "../../frontend/src/telegram/loader";
import { startAppRuntime } from "../../frontend/src/telegram/startup";
import type { RegisterUpdates } from "../../frontend/src/updates/controller";
import fixtures from "../protocol/fixtures.json";
import { MemoryStorage } from "./fakeStorage";
import { installSettingsHarness } from "./settingsHarness";

const sockets: FakeSocket[] = [];

class FakeSocket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Array<Record<string, unknown>> = [];

  constructor() {
    sockets.push(this);
  }
  send(data: string) {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }
  close() {
    this.onclose?.({ code: 1000 });
  }
  open() {
    this.onopen?.({});
  }
  receive(frame: unknown) {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
  serverClose(code: number) {
    this.onclose?.({ code });
  }
}

function createFakeTelegram(options: { version?: string } = {}) {
  const calls: Array<{ method: string; args: unknown[] }> = [];
  const listeners: Record<TelegramEventName, Set<(event?: unknown) => void>> = {
    activated: new Set(),
    deactivated: new Set(),
    shareMessageSent: new Set(),
    shareMessageFailed: new Set(),
  };
  const webApp: TelegramWebApp = {
    initData: "user=%7B%22id%22%3A42%7D&hash=deadbeef",
    isActive: true,
    isVersionAtLeast: () => (options.version ?? "8.0") === "8.0",
    ready: () => calls.push({ method: "ready", args: [] }),
    expand: () => calls.push({ method: "expand", args: [] }),
    disableVerticalSwipes: () =>
      calls.push({ method: "disableVerticalSwipes", args: [] }),
    setHeaderColor: (c) => calls.push({ method: "setHeaderColor", args: [c] }),
    setBackgroundColor: (c) =>
      calls.push({ method: "setBackgroundColor", args: [c] }),
    setBottomBarColor: (c) =>
      calls.push({ method: "setBottomBarColor", args: [c] }),
    enableClosingConfirmation: () =>
      calls.push({ method: "enableClosingConfirmation", args: [] }),
    disableClosingConfirmation: () =>
      calls.push({ method: "disableClosingConfirmation", args: [] }),
    onEvent: (eventType, handler) => {
      listeners[eventType].add(handler);
    },
    offEvent: (eventType, handler) => {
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

const session = {
  session_token: fixtures.registration_responses.create_room.session_token,
  room_code: fixtures.registration_responses.create_room.room_code,
  player_id: fixtures.registration_responses.create_room.player_id,
};

function authenticate(socket: FakeSocket, roomEvent: unknown) {
  act(() => {
    socket.open();
    const auth = socket.sent[0];
    socket.receive({
      ...fixtures.events.accepted_lobby,
      command_id: auth.command_id,
    });
    socket.receive(roomEvent);
  });
}

describe("frontend/index.html", () => {
  it("contains no blocking or inline Telegram script", () => {
    expect(indexHtml).not.toContain("telegram-web-app.js");
    const scriptTags = [...indexHtml.matchAll(/<script\b[^>]*>/gi)].map(
      (match) => match[0],
    );
    expect(scriptTags).toHaveLength(1);
    expect(scriptTags[0]).toContain('src="/src/main.tsx"');
  });
});

describe("startAppRuntime (AC1, AC3, AC4)", () => {
  const h = installSettingsHarness();
  const originalServiceWorker = Object.getOwnPropertyDescriptor(
    navigator,
    "serviceWorker",
  );

  afterEach(() => {
    document.head.innerHTML = "";
    delete (window as { Telegram?: unknown }).Telegram;
    if (originalServiceWorker) {
      Object.defineProperty(navigator, "serviceWorker", originalServiceWorker);
    } else {
      delete (navigator as { serviceWorker?: unknown }).serviceWorker;
    }
    vi.useRealTimers();
    void h;
  });

  it("mounts synchronously and registers Service Worker in standalone production mode", () => {
    const registerSW = vi.fn<RegisterUpdates>(() => async () => undefined);
    const rendered: Array<{ hasUpdates: boolean; isTelegram: boolean }> = [];

    startAppRuntime({
      isProd: true,
      registerSW,
      win: {
        location: { hash: "", search: "" },
        sessionStorage: new MemoryStorage(),
      },
      doc: document,
      render: ({ updates, telegram }) => {
        rendered.push({
          hasUpdates: updates !== null,
          isTelegram: telegram.isTelegram(),
        });
        updates?.stop();
      },
    });

    expect(rendered).toEqual([{ hasUpdates: true, isTelegram: false }]);
    expect(document.head.querySelectorAll("script")).toHaveLength(0);
    expect(registerSW).toHaveBeenCalledTimes(1);
  });

  it("waits for Telegram script load, runs Telegram startup, skips createAppUpdates, and never touches navigator.serviceWorker", async () => {
    const registerSW = vi.fn<RegisterUpdates>(() => async () => undefined);
    const swAccessed = vi.fn();
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      get() {
        swAccessed();
        return undefined;
      },
    });

    const fake = createFakeTelegram();
    const win: {
      Telegram?: { WebApp?: TelegramWebApp };
      location: { hash: string; search: string };
      sessionStorage: Storage;
    } = {
      location: { hash: "#tgWebAppData=user%3D42", search: "" },
      sessionStorage: new MemoryStorage(),
    };
    const rendered: Array<{ hasUpdates: boolean; isTelegram: boolean }> = [];

    startAppRuntime({
      isProd: true,
      registerSW,
      win,
      doc: document,
      getWebApp: () => win.Telegram?.WebApp,
      render: ({ updates, telegram }) => {
        rendered.push({
          hasUpdates: updates !== null,
          isTelegram: telegram.isTelegram(),
        });
      },
    });

    // Must not render before script finishes loading.
    expect(rendered).toEqual([]);
    const script = document.head.querySelector("script");
    expect(script?.src).toBe(TelegramScriptUrl);

    // Simulate Telegram SDK populating window.Telegram.WebApp on load.
    win.Telegram = { WebApp: fake.webApp };
    script!.dispatchEvent(new Event("load"));
    await Promise.resolve();
    await Promise.resolve();

    expect(rendered).toEqual([{ hasUpdates: false, isTelegram: true }]);
    expect(registerSW).not.toHaveBeenCalled();
    expect(swAccessed).not.toHaveBeenCalled();
    expect(fake.calls.map((c) => c.method)).toEqual([
      "ready",
      "expand",
      "disableVerticalSwipes",
    ]);
  });

  it("falls back to standalone mode when Telegram script fails or times out", async () => {
    vi.useFakeTimers();
    const registerSW = vi.fn<RegisterUpdates>(() => async () => undefined);
    const win = {
      location: { hash: "#tgWebAppData=user%3D42", search: "" },
      sessionStorage: new MemoryStorage(),
    };
    const rendered: Array<{ hasUpdates: boolean; isTelegram: boolean }> = [];

    startAppRuntime({
      isProd: true,
      registerSW,
      win,
      doc: document,
      getWebApp: () => undefined,
      render: ({ updates, telegram }) => {
        rendered.push({
          hasUpdates: updates !== null,
          isTelegram: telegram.isTelegram(),
        });
        updates?.stop();
      },
    });

    const script = document.head.querySelector("script")!;
    script.dispatchEvent(new Event("error"));
    await Promise.resolve();
    await Promise.resolve();

    expect(rendered).toEqual([{ hasUpdates: true, isTelegram: false }]);
    expect(registerSW).toHaveBeenCalledTimes(1);

    document.head.innerHTML = "";
    startAppRuntime({
      isProd: true,
      registerSW,
      win,
      doc: document,
      getWebApp: () => undefined,
      render: ({ updates, telegram }) => {
        rendered.push({
          hasUpdates: updates !== null,
          isTelegram: telegram.isTelegram(),
        });
        updates?.stop();
      },
    });

    await vi.advanceTimersByTimeAsync(3000);
    expect(rendered).toEqual([
      { hasUpdates: true, isTelegram: false },
      { hasUpdates: true, isTelegram: false },
    ]);
    expect(registerSW).toHaveBeenCalledTimes(2);
  });
});

describe("App Telegram integration (AC5, AC6, AC7)", () => {
  const h = installSettingsHarness();
  const originalStorage = Object.getOwnPropertyDescriptor(
    window,
    "localStorage",
  )!;
  const originalShowModal = Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    "showModal",
  );
  const originalClose = Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    "close",
  );

  beforeEach(() => {
    sockets.length = 0;
    vi.stubGlobal("WebSocket", FakeSocket);
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request, init?: RequestInit) => {
        if (String(url) === "/api/telegram/session") {
          const body = JSON.parse(String(init?.body ?? "{}")) as {
            command_id?: string;
          };
          const raw = window.localStorage.getItem(SessionStorageKey);
          const stored = raw ? (JSON.parse(raw) as typeof session) : null;
          const response =
            stored !== null
              ? {
                  ...fixtures.telegram_responses.telegram_session_active,
                  command_id: body.command_id,
                  ...stored,
                }
              : {
                  ...fixtures.telegram_responses.telegram_session_empty,
                  command_id: body.command_id,
                };
          return Promise.resolve(
            new Response(JSON.stringify(response), {
              status: 200,
              headers: { "Content-Type": "application/json" },
            }),
          );
        }
        return Promise.resolve(
          new Response(JSON.stringify({ status: "ok" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
        );
      }),
    );
    Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
      configurable: true,
      value: function showModal(this: HTMLDialogElement) {
        this.setAttribute("open", "");
      },
    });
    Object.defineProperty(HTMLDialogElement.prototype, "close", {
      configurable: true,
      value: function close(this: HTMLDialogElement) {
        this.removeAttribute("open");
        this.dispatchEvent(new Event("close"));
      },
    });
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
    Object.defineProperty(window, "localStorage", originalStorage);
    if (originalShowModal) {
      Object.defineProperty(
        HTMLDialogElement.prototype,
        "showModal",
        originalShowModal,
      );
    }
    if (originalClose) {
      Object.defineProperty(
        HTMLDialogElement.prototype,
        "close",
        originalClose,
      );
    }
    void h;
  });

  it("syncs Telegram header/background/bottom bar colors when palette or appearance changes in Settings", async () => {
    const storage = new MemoryStorage();
    Object.defineProperty(window, "localStorage", {
      configurable: true,
      value: storage,
    });
    const fake = createFakeTelegram();
    const telegram = createTelegramAdapter({ webApp: fake.webApp });
    const appearance = createAppearanceController();
    appearance.start();

    const colors: Record<string, string> = {
      "monochrome:light": "#f5f5f5",
      "green:light": "#f4f6f1",
      "green:dark": "#101917",
    };
    const styleSpy = vi
      .spyOn(window, "getComputedStyle")
      .mockImplementation((el: Element) => {
        const root = el as HTMLElement;
        const key = `${root.dataset.palette}:${root.dataset.resolvedAppearance}`;
        return {
          getPropertyValue: (prop: string) =>
            prop === "--color-page-bg" ? (colors[key] ?? "") : "",
        } as CSSStyleDeclaration;
      });

    render(<App appearance={appearance} telegram={telegram} />);
    await screen.findByText("Backend: Connected");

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
    act(() => {
      within(screen.getByRole("banner"))
        .getByRole("button", { name: "Settings" })
        .click();
    });
    const dialog = screen.getByRole("dialog", { name: "Settings" });
    fireEvent.change(
      within(dialog).getByRole("combobox", { name: "Palette" }),
      {
        target: { value: "green" },
      },
    );

    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#f4f6f1"] },
      { method: "setBackgroundColor", args: ["#f4f6f1"] },
      { method: "setBottomBarColor", args: ["#f4f6f1"] },
    ]);

    fake.calls.length = 0;
    fireEvent.change(
      within(dialog).getByRole("combobox", { name: "Appearance" }),
      { target: { value: "dark" } },
    );

    expect(colorCalls()).toEqual([
      { method: "setHeaderColor", args: ["#101917"] },
      { method: "setBackgroundColor", args: ["#101917"] },
      { method: "setBottomBarColor", args: ["#101917"] },
    ]);

    styleSpy.mockRestore();
    appearance.stop();
  });

  it("toggles closing confirmation across lobby, active game, mid-game reconnect, completed game, closed screen, and unmount", async () => {
    const storage = new MemoryStorage();
    storage.setItem(SessionStorageKey, JSON.stringify(session));
    Object.defineProperty(window, "localStorage", {
      configurable: true,
      value: storage,
    });
    const fake = createFakeTelegram();
    const telegram = createTelegramAdapter({ webApp: fake.webApp });
    const appearance = createAppearanceController();
    appearance.start();

    const confirmCalls = () =>
      fake.calls
        .filter((c) =>
          ["enableClosingConfirmation", "disableClosingConfirmation"].includes(
            c.method,
          ),
        )
        .map((c) => c.method);

    const { unmount } = render(
      <App appearance={appearance} telegram={telegram} />,
    );
    await screen.findByText("Backend: Connected");
    await screen.findByText(/Connecting to room ABCDEF/);
    await act(async () => {});

    // Connecting: disabled.
    expect(confirmCalls()).toEqual(["disableClosingConfirmation"]);

    // Unstarted lobby: remains disabled without duplicate calls.
    authenticate(sockets[0], fixtures.events.lobby);
    expect(confirmCalls()).toEqual(["disableClosingConfirmation"]);

    // Active started game: enables once.
    act(() => {
      sockets[0].receive(fixtures.events.game_started);
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
    ]);

    // Subsequent game state update: deduplicated (no second enable call).
    act(() => {
      sockets[0].receive(fixtures.events.move);
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
    ]);

    // Brief mid-game reconnect: stays enabled, then resumes on a new socket.
    act(() => {
      sockets[0].serverClose(1006);
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
    ]);

    act(() => {
      fake.emit("activated");
    });
    expect(sockets).toHaveLength(2);
    authenticate(sockets[1], fixtures.events.game_started);
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
    ]);

    // Game completes: disables once.
    act(() => {
      sockets[1].receive(fixtures.events.game_completed);
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
      "disableClosingConfirmation",
    ]);

    // Rematch starts a new incomplete game: enables again.
    act(() => {
      sockets[1].receive({
        ...fixtures.events.game_started,
        state: {
          ...fixtures.events.game_started.state,
          room_revision: fixtures.events.game_completed.state.room_revision + 1,
          game: {
            ...fixtures.events.game_started.state.game,
            game_id: "game-opaque-b",
          },
        },
      });
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
      "disableClosingConfirmation",
      "enableClosingConfirmation",
    ]);

    // Terminal closed (replaced): disables.
    act(() => {
      sockets[1].serverClose(4001);
    });
    expect(confirmCalls()).toEqual([
      "disableClosingConfirmation",
      "enableClosingConfirmation",
      "disableClosingConfirmation",
      "enableClosingConfirmation",
      "disableClosingConfirmation",
    ]);

    unmount();

    // Unmounting mid-game also disables closing confirmation.
    fake.calls.length = 0;
    const second = render(<App appearance={appearance} telegram={telegram} />);
    await screen.findByText("Backend: Connected");
    await screen.findByText(/Connecting to room ABCDEF/);
    await act(async () => {});
    authenticate(sockets[sockets.length - 1], fixtures.events.game_started);
    expect(confirmCalls()).toEqual(["enableClosingConfirmation"]);
    second.unmount();
    expect(confirmCalls()).toEqual([
      "enableClosingConfirmation",
      "disableClosingConfirmation",
    ]);
    appearance.stop();
  });

  it("bridges Telegram activated/deactivated events through RoomScreen into GameClient and cleans up on unmount", async () => {
    vi.useFakeTimers();
    const storage = new MemoryStorage();
    storage.setItem(SessionStorageKey, JSON.stringify(session));
    Object.defineProperty(window, "localStorage", {
      configurable: true,
      value: storage,
    });
    const fake = createFakeTelegram();
    const telegram = createTelegramAdapter({ webApp: fake.webApp });
    const appearance = createAppearanceController();
    appearance.start();

    const { unmount } = render(
      <App appearance={appearance} telegram={telegram} />,
    );
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    authenticate(sockets[0], fixtures.events.lobby);
    expect(fake.listeners.activated.size).toBe(1);
    expect(fake.listeners.deactivated.size).toBe(1);

    // Returning from chat while ready sends a sync_state probe.
    act(() => {
      fake.emit("activated");
    });
    expect(sockets[0].sent.map((m) => m.type)).toContain(TypeSyncState);

    // Deactivating pauses reconnect retries; activating triggers immediate reconnect.
    act(() => {
      fake.emit("deactivated");
      sockets[0].serverClose(1006);
    });
    act(() => {
      vi.advanceTimersByTime(15000);
    });
    expect(sockets).toHaveLength(1);

    act(() => {
      fake.emit("activated");
    });
    expect(sockets).toHaveLength(2);

    unmount();
    expect(fake.listeners.activated.size).toBe(0);
    expect(fake.listeners.deactivated.size).toBe(0);
    appearance.stop();
  });
});
