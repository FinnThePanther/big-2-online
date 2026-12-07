// @vitest-environment jsdom
import { act, render, screen } from "@testing-library/react";
import RoomScreen from "../../frontend/src/app/RoomScreen";
import { cardLabel } from "../../frontend/src/cards/cards";
import { classifyClose, createGameClient } from "../../frontend/src/net/client";
import type {
  ClientSnapshot,
  GameClient,
  WebSocketLike,
} from "../../frontend/src/net/client";
import type {
  Card,
  GameState,
  Member,
  Rank,
  RoomState,
  ServerEvent,
  Suit,
} from "../../frontend/src/protocol/types";
import fixtures from "../protocol/fixtures.json";

// Only the factory is replaced, so RoomScreen gets a controllable client while
// every other export stays real. Tests that want the real client leave it be.
vi.mock("../../frontend/src/net/client", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("../../frontend/src/net/client")>();
  return { ...actual, createGameClient: vi.fn(actual.createGameClient) };
});

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const session = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "00000000-0000-4000-8000-000000000001",
};

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: true,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

const hand = [c(1, 1), c(10, 3)];
const game: GameState = {
  game_id: "11111111-1111-4111-8111-111111111111",
  game_revision: 9,
  seat: 1,
  hand,
  hand_counts: [12, 2, 7, 1],
  rules: { allow_triplets: false },
  turn: 1,
  current_play: { type: 0, cards: [] },
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
  placements: [],
};
const room = (started: boolean): RoomState => ({
  room_code: "ABCDEF",
  host_id: members[1].player_id,
  self_player_id: members[1].player_id,
  members,
  rules: { allow_triplets: false },
  started,
  room_revision: 3,
  game: started ? game : null,
});
const lobbyRoom = room(false);
const gameRoom = room(true);

// Stands in for the network only: the real client's transport is the boundary.
function renderRoom(state: RoomState, initial: Partial<ClientSnapshot> = {}) {
  let snapshot: ClientSnapshot = {
    status: "ready",
    room: state,
    close: null,
    ...initial,
  };
  const listeners = new Set<(event: ServerEvent | null) => void>();
  const sent: Parameters<GameClient["send"]>[0][] = [];
  const reconnectNow = vi.fn();
  const client: GameClient = {
    connect() {},
    close() {},
    reconnectNow,
    send(command) {
      sent.push(command);
      return `cmd-${sent.length}`;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => snapshot,
  };
  vi.mocked(createGameClient).mockReturnValueOnce(client);
  const onStartOver = vi.fn();
  render(
    <RoomScreen
      session={session}
      onMembershipEnded={vi.fn()}
      onStartOver={onStartOver}
    />,
  );
  const emit = (event: ServerEvent | null) =>
    act(() => {
      for (const listener of [...listeners]) listener(event);
    });
  return {
    sent,
    reconnectNow,
    onStartOver,
    emit,
    set: (patch: Partial<ClientSnapshot>) => {
      snapshot = { ...snapshot, ...patch };
      emit(null);
    },
  };
}

const advance = (ms: number) =>
  act(() => {
    vi.advanceTimersByTime(ms);
  });
const click = (name: string) =>
  act(() => screen.getByRole("button", { name }).click());

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("reconnect status strip", () => {
  it.each<[string, RoomState, () => HTMLElement | null]>([
    [
      "game",
      gameRoom,
      () => screen.queryByRole("button", { name: cardLabel(hand[0]) }),
    ],
    [
      "lobby",
      lobbyRoom,
      () => screen.queryByRole("button", { name: "Mark not ready" }),
    ],
  ])(
    "keeps the %s visible behind a Reconnecting… strip that leaves silently on recovery",
    (name, state, stillShown) => {
      const view = renderRoom(state);
      expect(stillShown()).not.toBeNull();
      expect(screen.queryByText("Reconnecting…")).toBeNull();
      // A tapped card must survive: the board may not remount on a loss.
      if (name === "game") act(() => stillShown()!.click());

      view.set({ status: "reconnecting" });

      expect(
        screen.getByText("Reconnecting…").closest('[role="status"]'),
      ).not.toBeNull();
      expect(stillShown()).not.toBeNull();
      // The strip replaces the lobby's own connection line.
      expect(screen.queryByText("Connection: Connected")).toBeNull();

      view.set({ status: "ready" });

      expect(screen.queryByText("Reconnecting…")).toBeNull();
      expect(screen.queryByText(/reconnected/i)).toBeNull();
      expect(stillShown()).not.toBeNull();
      if (name === "game") {
        expect(stillShown()!.getAttribute("aria-pressed")).toBe("true");
      }
      expect(!!screen.queryByText("Connection: Connected")).toBe(
        name === "lobby",
      );
    },
  );

  it("escalates after 60s of continuous reconnecting to Try again and Start over, and restarts the clock on the next loss", () => {
    const view = renderRoom(gameRoom);
    view.set({ status: "reconnecting" });

    advance(59_999);
    expect(screen.getByText("Reconnecting…")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Start over" })).toBeNull();

    advance(1);
    expect(
      screen
        .getByText("Still trying to reconnect. Check your connection.")
        .closest('[role="status"]'),
    ).not.toBeNull();
    click("Try again");
    expect(view.reconnectNow).toHaveBeenCalledTimes(1);
    click("Start over");
    expect(view.onStartOver).toHaveBeenCalledTimes(1);
    // The board stays up behind the strip.
    expect(
      screen.getByRole("button", { name: cardLabel(hand[0]) }),
    ).toBeTruthy();

    view.set({ status: "ready" });
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expect(screen.queryByText(/Still trying to reconnect/)).toBeNull();

    // Time spent ready does not count toward the next loss.
    advance(30_000);
    view.set({ status: "reconnecting" });
    advance(59_000);
    expect(screen.getByText("Reconnecting…")).toBeTruthy();
    advance(1000);
    expect(screen.getByText(/Still trying to reconnect/)).toBeTruthy();
  });
});

describe("lobby while reconnecting", () => {
  it("disables every control while not ready, and a pending command survives the reconnect until its result arrives", () => {
    const view = renderRoom(lobbyRoom);
    const disabled = () =>
      [
        screen.getByRole("button", { name: "Mark not ready" }),
        screen.getByRole("button", { name: "Start game" }),
        screen.getByRole("button", { name: "Leave room" }),
        screen.getByRole("checkbox", { name: "Allow standalone triplets" }),
      ].map((control) => (control as HTMLButtonElement).disabled);
    expect(disabled()).toEqual([false, false, false, false]);

    view.set({ status: "reconnecting" });
    expect(disabled()).toEqual([true, true, true, true]);
    view.set({ status: "ready" });
    expect(disabled()).toEqual([false, false, false, false]);

    click("Mark not ready");
    expect(view.sent).toHaveLength(1);
    view.set({ status: "reconnecting" });
    view.set({ status: "ready" });
    expect(disabled()).toEqual([true, true, true, true]);

    view.emit({
      version: 3,
      type: "command_result",
      command_id: "cmd-1",
      status: "accepted",
      error: null,
      room_code: "ABCDEF",
      room_revision: 3,
      game_id: null,
      game_revision: null,
    });
    expect(disabled()).toEqual([false, false, false, false]);
  });
});

describe("terminal close panels", () => {
  it.each<[string, number, RegExp, string[], string[]]>([
    [
      "session_rejected",
      4003,
      /This game is no longer available/,
      ["Start over"],
      ["Try again"],
    ],
    [
      "incompatible",
      4002,
      /This app is out of date\. Reload to update\./,
      ["Reload"],
      [],
    ],
    [
      "replaced",
      4001,
      /Opened in another tab or device/,
      ["Use here"],
      ["Try again"],
    ],
  ])(
    "shows the %s panel with its own actions",
    (reason, code, message, buttons, absent) => {
      renderRoom(gameRoom, {
        status: "closed",
        close: { code, reason: reason as never, retryable: false },
      });

      expect(screen.getByText(message)).toBeTruthy();
      for (const name of buttons) {
        expect(screen.getByRole("button", { name })).toBeTruthy();
      }
      for (const name of absent) {
        expect(screen.queryByRole("button", { name })).toBeNull();
      }
    },
  );
});

describe("closed panel for a connection that is gone", () => {
  // Before the connection was ever ready a retryable close is a failed attempt;
  // a 1003 or 1009 close is a lost connection. Only the heading differs.
  it.each([
    [1006, "Couldn't connect to room ABCDEF"],
    [1003, "Disconnected from room ABCDEF"],
  ])("close %d reads %j and keeps both actions", (code, heading) => {
    const view = renderRoom(gameRoom, {
      status: "closed",
      close: { code, ...classifyClose(code) },
    });

    expect(screen.getByRole("heading", { name: heading })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
    click("Start over");
    expect(view.onStartOver).toHaveBeenCalledTimes(1);
  });
});

describe("default page lifecycle", () => {
  it("probes with sync_state on visibilitychange to visible, online and pageshow, but not while hidden, and stops after close()", () => {
    let visibility: DocumentVisibilityState = "hidden";
    vi.spyOn(document, "visibilityState", "get").mockImplementation(
      () => visibility,
    );
    const sent: string[] = [];
    const socket: WebSocketLike = {
      send: (data) => void sent.push(data),
      close() {},
      onopen: null,
      onmessage: null,
      onclose: null,
      onerror: null,
    };
    const client = createGameClient({
      sessionToken: session.session_token,
      url: "wss://game.example/api/ws",
      createSocket: () => socket,
    });
    const deliver = (frame: unknown) =>
      socket.onmessage?.({ data: JSON.stringify(frame) });
    const types = () => sent.map((raw) => JSON.parse(raw).type);

    client.connect();
    socket.onopen?.({});
    deliver({
      ...fixtures.events.accepted_lobby,
      command_id: JSON.parse(sent[0]).command_id,
    });
    deliver(fixtures.events.lobby);
    expect(client.getSnapshot().status).toBe("ready");

    document.dispatchEvent(new Event("visibilitychange"));
    expect(types()).toEqual(["authenticate"]);

    visibility = "visible";
    document.dispatchEvent(new Event("visibilitychange"));
    expect(types()).toEqual(["authenticate", "sync_state"]);
    deliver(fixtures.events.lobby); // any frame ends the probe
    window.dispatchEvent(new Event("online"));
    expect(types()).toEqual(["authenticate", "sync_state", "sync_state"]);
    deliver(fixtures.events.lobby);
    window.dispatchEvent(new Event("pageshow"));
    expect(types()).toHaveLength(4);

    client.close();
    socket.onclose?.({ code: 1000 });
    window.dispatchEvent(new Event("online"));
    document.dispatchEvent(new Event("visibilitychange"));
    expect(types()).toHaveLength(4);
  });
});
