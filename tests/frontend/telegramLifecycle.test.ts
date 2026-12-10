// @vitest-environment jsdom
import {
  createGameClient,
  type LifecycleTrigger,
  type PageLifecycle,
  type WebSocketLike,
} from "../../frontend/src/net/client";
import {
  createTelegramAdapter,
  type TelegramEventName,
  type TelegramWebApp,
} from "../../frontend/src/telegram/adapter";
import { createTelegramPageLifecycle } from "../../frontend/src/telegram/lifecycle";
import { TypeSyncState } from "../../frontend/src/protocol/types";
import fixtures from "../protocol/fixtures.json";

class FakeSocket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Array<Record<string, unknown>> = [];

  send(data: string): void {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }
  close(): void {}
  open(): void {
    this.onopen?.({});
  }
  receive(frame: unknown): void {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
  serverClose(code: number): void {
    this.onclose?.({ code });
  }
}

function createFakeTelegram(
  options: { isActive?: boolean; version?: string } = {},
) {
  const listeners: Record<TelegramEventName, Set<(event?: unknown) => void>> = {
    activated: new Set(),
    deactivated: new Set(),
    shareMessageSent: new Set(),
    shareMessageFailed: new Set(),
  };
  const webApp: TelegramWebApp = {
    initData: "user=%7B%22id%22%3A1%7D&hash=abc",
    isActive: options.isActive,
    isVersionAtLeast: () => (options.version ?? "8.0") === "8.0",
    onEvent: (eventType, handler) => {
      listeners[eventType].add(handler);
    },
    offEvent: (eventType, handler) => {
      listeners[eventType].delete(handler);
    },
  };
  return {
    webApp,
    listeners,
    emit(eventType: TelegramEventName) {
      for (const handler of [...listeners[eventType]]) handler();
    },
  };
}

function makeBaseLifecycle(initialVisible = true) {
  let isVisible = initialVisible;
  const listeners = new Set<(trigger: LifecycleTrigger) => void>();
  const base: PageLifecycle = {
    visible: () => isVisible,
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  return {
    base,
    setVisible(next: boolean) {
      isVisible = next;
    },
    fire(trigger: LifecycleTrigger) {
      for (const listener of [...listeners]) listener(trigger);
    },
    listenerCount: () => listeners.size,
  };
}

function authenticateSocket(socket: FakeSocket) {
  socket.open();
  const auth = socket.sent[0];
  socket.receive({
    ...fixtures.events.accepted_lobby,
    command_id: auth.command_id,
  });
  socket.receive(fixtures.events.lobby);
}

describe("createTelegramPageLifecycle", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("returns the base lifecycle untouched when outside Telegram", () => {
    const adapter = createTelegramAdapter({ webApp: null });
    const { base } = makeBaseLifecycle(true);

    const lifecycle = createTelegramPageLifecycle(adapter, base);

    expect(lifecycle).toBe(base);
  });

  it("combines base visibility with WebApp.isActive and defaults active to true when omitted", () => {
    const omitted = createFakeTelegram({ isActive: undefined });
    const base1 = makeBaseLifecycle(true);
    const lc1 = createTelegramPageLifecycle(
      createTelegramAdapter({ webApp: omitted.webApp }),
      base1.base,
    );
    expect(lc1.visible()).toBe(true);
    base1.setVisible(false);
    expect(lc1.visible()).toBe(false);

    const inactive = createFakeTelegram({ isActive: false });
    const base2 = makeBaseLifecycle(true);
    const lc2 = createTelegramPageLifecycle(
      createTelegramAdapter({ webApp: inactive.webApp }),
      base2.base,
    );
    expect(lc2.visible()).toBe(false);
  });

  it("emits activated, tracks deactivated, and cleans up both Telegram and base listeners", () => {
    const tg = createFakeTelegram({ isActive: true });
    const adapter = createTelegramAdapter({ webApp: tg.webApp });
    const base = makeBaseLifecycle(true);
    const lifecycle = createTelegramPageLifecycle(adapter, base.base);

    const triggers: LifecycleTrigger[] = [];
    const unsubscribe = lifecycle.subscribe((trigger) =>
      triggers.push(trigger),
    );

    expect(tg.listeners.activated.size).toBe(1);
    expect(tg.listeners.deactivated.size).toBe(1);
    expect(base.listenerCount()).toBe(1);

    tg.emit("deactivated");
    expect(lifecycle.visible()).toBe(false);
    expect(triggers).toEqual([]);

    tg.emit("activated");
    expect(lifecycle.visible()).toBe(true);
    expect(triggers).toEqual(["activated"]);

    base.fire("online");
    expect(triggers).toEqual(["activated", "online"]);

    unsubscribe();
    expect(tg.listeners.activated.size).toBe(0);
    expect(tg.listeners.deactivated.size).toBe(0);
    expect(base.listenerCount()).toBe(0);
  });

  it("pauses GameClient retries while deactivated and triggers immediate reconnect on activated", () => {
    vi.useFakeTimers();
    const tg = createFakeTelegram({ isActive: true });
    const adapter = createTelegramAdapter({ webApp: tg.webApp });
    const base = makeBaseLifecycle(true);
    const lifecycle = createTelegramPageLifecycle(adapter, base.base);
    const sockets: FakeSocket[] = [];

    const client = createGameClient({
      sessionToken: "token-1",
      url: "wss://game.example/api/ws",
      createSocket: () => {
        const socket = new FakeSocket();
        sockets.push(socket);
        return socket;
      },
      lifecycle,
      random: () => 0.5,
    });

    client.connect();
    authenticateSocket(sockets[0]);
    expect(client.getSnapshot().status).toBe("ready");

    // Returning while ready immediately sends a sync_state probe.
    tg.emit("activated");
    expect(sockets[0].sent.map((m) => m.type)).toContain(TypeSyncState);

    // Deactivated while document stays visible pauses reconnect retries.
    tg.emit("deactivated");
    sockets[0].serverClose(1006);
    expect(client.getSnapshot().status).toBe("reconnecting");
    expect(sockets).toHaveLength(1);

    vi.advanceTimersByTime(15000);
    expect(sockets).toHaveLength(1);

    // Activated immediately starts a reconnect attempt.
    tg.emit("activated");
    expect(sockets).toHaveLength(2);

    client.close();
    expect(tg.listeners.activated.size).toBe(0);
    expect(tg.listeners.deactivated.size).toBe(0);
  });
});
