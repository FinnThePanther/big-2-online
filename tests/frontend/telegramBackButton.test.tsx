// @vitest-environment jsdom
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import AppShell from "../../frontend/src/app/AppShell";
import LobbyPanel from "../../frontend/src/app/LobbyPanel";
import type { GameClient } from "../../frontend/src/net/client";
import type {
  GameState,
  Member,
  RoomState,
  ServerEvent,
} from "../../frontend/src/protocol/types";
import GameTable from "../../frontend/src/table/GameTable";
import { createTelegramAdapter } from "../../frontend/src/telegram/adapter";
import { registerTelegramBackButton } from "../../frontend/src/telegram/backButton";

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `player-${seat}`,
  display_name: name,
  ready: false,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

const lobbyRoom: RoomState = {
  room_code: "ABCDEF",
  host_id: "player-0",
  self_player_id: "player-0",
  members,
  rules: { allow_triplets: false },
  started: false,
  room_revision: 3,
  game: null,
};

const activeGame: GameState = {
  game_id: "game-1",
  game_revision: 5,
  seat: 0,
  hand: [{ rank: 1, suit: 1 }],
  hand_counts: [1, 5, 5, 5],
  rules: { allow_triplets: false },
  turn: 0,
  current_play: { type: 0, cards: [] },
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
  placements: [],
};

function createFakeClient(room: RoomState) {
  const sent: Array<Parameters<GameClient["send"]>[0]> = [];
  const listeners = new Set<(event: ServerEvent | null) => void>();
  const client: GameClient = {
    connect() {},
    close() {},
    reconnectNow() {},
    send(command) {
      sent.push(command);
      return `cmd-${sent.length}`;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => ({ status: "ready", room, close: null }),
  };
  return { client, sent };
}

function createBackButtonTelegram() {
  let visible = false;
  const handlers = new Set<() => void>();
  const calls: string[] = [];
  const adapter = createTelegramAdapter({
    webApp: {
      initData: "user=%7B%22id%22%3A42%7D&hash=abc",
      isVersionAtLeast: () => true,
      BackButton: {
        get isVisible() {
          return visible;
        },
        show: () => {
          visible = true;
          calls.push("show");
        },
        hide: () => {
          visible = false;
          calls.push("hide");
        },
        onClick: (cb) => {
          handlers.add(cb);
          calls.push("onClick");
        },
        offClick: (cb) => {
          handlers.delete(cb);
          calls.push("offClick");
        },
      },
    },
  });
  return {
    adapter,
    calls,
    isVisible: () => visible,
    listenerCount: () => handlers.size,
    pressBack() {
      act(() => {
        for (const handler of [...handlers]) {
          handler();
        }
      });
    },
  };
}

const nativeDialogMethods = Object.fromEntries(
  ["showModal", "close"].map((method) => [
    method,
    Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, method),
  ]),
);

beforeEach(() => {
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    configurable: true,
    value: function (this: HTMLDialogElement) {
      this.setAttribute("open", "");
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
  for (const [method, descriptor] of Object.entries(nativeDialogMethods)) {
    if (descriptor) {
      Object.defineProperty(HTMLDialogElement.prototype, method, descriptor);
    } else {
      Reflect.deleteProperty(HTMLDialogElement.prototype, method);
    }
  }
});

describe("registerTelegramBackButton LIFO stack (TG-07)", () => {
  it("dismisses topmost entry first, preserves visibility on out-of-order removal, and cleans up idempotently", () => {
    const tg = createBackButtonTelegram();
    const order: string[] = [];
    const removeBottom = registerTelegramBackButton(tg.adapter, () =>
      order.push("bottom"),
    );
    const removeTop = registerTelegramBackButton(tg.adapter, () =>
      order.push("top"),
    );

    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    tg.pressBack();
    expect(order).toEqual(["top"]);

    // Removing the bottom entry while top stays open keeps BackButton active.
    removeBottom();
    removeBottom();
    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    removeTop();
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);
  });

  it("is a no-op outside Telegram", () => {
    const web = createTelegramAdapter({ webApp: null });
    const cleanup = registerTelegramBackButton(web, vi.fn());
    expect(() => cleanup()).not.toThrow();
  });
});

describe("Telegram BackButton overlay integration (TG-07)", () => {
  it("keeps BackButton hidden on root screens and wires Settings dialog open, BackButton, Close, Escape, and unmount", () => {
    const tg = createBackButtonTelegram();
    const view = render(
      <AppShell status="" telegram={tg.adapter}>
        <p>Root content</p>
      </AppShell>,
    );

    expect(tg.calls).toEqual([]);
    expect(tg.isVisible()).toBe(false);

    // Open Settings -> BackButton shows and in-dialog Close stays visible.
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    const dialog = screen.getByRole("dialog", { name: "Settings" });
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeTruthy();
    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    // Pressing Telegram BackButton closes Settings and hides BackButton.
    tg.pressBack();
    expect(screen.queryByRole("dialog", { name: "Settings" })).toBeNull();
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);

    // Reopen and close via native dialog close (such as Escape) -> cleans up.
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(tg.isVisible()).toBe(true);
    act(() => {
      (
        screen.getByRole("dialog", { name: "Settings" }) as HTMLDialogElement
      ).close();
    });
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);

    // Reopen and unmount while open -> cleans up BackButton.
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(tg.isVisible()).toBe(true);
    view.unmount();
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);
  });

  it("wires LobbyPanel Leave room dialog to BackButton and cleans up on unmount", () => {
    const tg = createBackButtonTelegram();
    const fake = createFakeClient(lobbyRoom);
    const view = render(
      <AppShell status="" telegram={tg.adapter}>
        <LobbyPanel
          client={fake.client}
          room={lobbyRoom}
          connected
          telegram={tg.adapter}
        />
      </AppShell>,
    );

    expect(tg.isVisible()).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "Leave room" }));
    const dialog = screen.getByRole("dialog", { name: "Leave room ABCDEF?" });
    expect(within(dialog).getByRole("button", { name: "Stay" })).toBeTruthy();
    expect(tg.isVisible()).toBe(true);

    // BackButton dismisses Leave room without sending leave_room.
    tg.pressBack();
    expect(
      screen.queryByRole("dialog", { name: "Leave room ABCDEF?" }),
    ).toBeNull();
    expect(fake.sent).toEqual([]);
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);

    // Reopen and unmount (e.g. game starts while dialog is open) -> hides BackButton.
    fireEvent.click(screen.getByRole("button", { name: "Leave room" }));
    expect(tg.isVisible()).toBe(true);
    view.unmount();
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);
  });

  it("stacks Settings over in-game Leave confirmation and dismisses them in LIFO order", () => {
    const tg = createBackButtonTelegram();
    const startedRoom: RoomState = {
      ...lobbyRoom,
      started: true,
      game: activeGame,
    };
    const fake = createFakeClient(startedRoom);

    render(
      <AppShell status="" telegram={tg.adapter}>
        <GameTable
          game={activeGame}
          members={members}
          client={fake.client}
          connected
          telegram={tg.adapter}
        />
      </AppShell>,
    );

    expect(tg.isVisible()).toBe(false);

    // Open in-game inline Leave confirmation.
    fireEvent.click(
      within(screen.getByRole("banner")).getByRole("button", {
        name: "Leave room ABCDEF",
      }),
    );
    expect(
      screen.getByText("Leave room ABCDEF? A bot will take your seat."),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Stay" })).toBeTruthy();
    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    // Open Settings on top of inline Leave confirmation.
    fireEvent.click(screen.getByRole("button", { name: "Settings" }));
    expect(screen.getByRole("dialog", { name: "Settings" })).toBeTruthy();
    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    // First BackButton press closes Settings and keeps BackButton shown for Leave.
    tg.pressBack();
    expect(screen.queryByRole("dialog", { name: "Settings" })).toBeNull();
    expect(
      screen.getByText("Leave room ABCDEF? A bot will take your seat."),
    ).toBeTruthy();
    expect(tg.isVisible()).toBe(true);
    expect(tg.listenerCount()).toBe(1);

    // Second BackButton press dismisses inline Leave and hides BackButton.
    tg.pressBack();
    expect(
      screen.queryByText("Leave room ABCDEF? A bot will take your seat."),
    ).toBeNull();
    expect(fake.sent).toEqual([]);
    expect(tg.isVisible()).toBe(false);
    expect(tg.listenerCount()).toBe(0);
  });

  it("works cleanly in standalone web mode without Telegram", () => {
    const fake = createFakeClient(lobbyRoom);
    render(
      <AppShell status="">
        <LobbyPanel client={fake.client} room={lobbyRoom} connected />
      </AppShell>,
    );

    expect(() => {
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      fireEvent.click(screen.getByRole("button", { name: "Close" }));
      fireEvent.click(screen.getByRole("button", { name: "Leave room" }));
      fireEvent.click(screen.getByRole("button", { name: "Stay" }));
    }).not.toThrow();
  });
});
