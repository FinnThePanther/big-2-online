import {
  commandReducer,
  departureNotice,
  initialCommandState,
  lobbyErrorMessage,
  lobbyView,
} from "../../frontend/src/app/lobby";
import type { CommandState } from "../../frontend/src/app/lobby";
import type {
  CommandResult,
  ErrorCode,
  GameState,
  Member,
  RoomState,
} from "../../frontend/src/protocol/types";

// Fixture shape follows events.lobby in tests/protocol/fixtures.json.
function member(index: number, overrides: Partial<Member> = {}): Member {
  return {
    player_id: `player-${index}`,
    display_name: "Åda 🐾",
    ready: false,
    connected: true,
    kind: "human",
    difficulty: null,
    stand_in: false,
    ...overrides,
  };
}

function room(
  members: readonly Member[],
  overrides: Partial<RoomState> = {},
): RoomState {
  return {
    room_code: "ABCDEF",
    host_id: "player-0",
    self_player_id: "player-0",
    members,
    rules: { allow_triplets: false },
    started: false,
    room_revision: 2,
    game: null,
    ...overrides,
  };
}

describe("lobbyView rows", () => {
  it.each([1, 2, 3, 4])(
    "%d members keep order, pad to four, and fill the heading",
    (count) => {
      // Member 2 is a bot: always ready and never connected, as the server
      // reports them.
      const members = Array.from({ length: count }, (_, i) =>
        member(i, {
          ready: i % 2 === 0,
          connected: i !== 1 && i !== 2,
          ...(i === 2 ? { kind: "bot", difficulty: "easy" } : {}),
        }),
      );
      const view = lobbyView(room(members));
      expect(view.heading).toBe(`Players (${count}/4)`);
      expect(view.rows).toHaveLength(4);
      expect(view.rows).toEqual([
        ...members.map((m, i) => ({
          kind: "member",
          playerId: m.player_id,
          displayName: m.display_name,
          isSelf: i === 0,
          isHost: i === 0,
          ready: m.ready,
          connected: m.connected,
          bot: m.difficulty,
        })),
        ...Array.from({ length: 4 - count }, () => ({ kind: "empty" })),
      ]);
    },
  );

  it("marks self and host by player id, not display name", () => {
    // All three share a display name; only ids can tell them apart.
    const members = [member(0), member(1), member(2)];
    const view = lobbyView(
      room(members, { host_id: "player-1", self_player_id: "player-2" }),
    );
    const flags = view.rows.map((row) =>
      row.kind === "member" ? [row.isSelf, row.isHost] : null,
    );
    expect(flags).toEqual([[false, false], [false, true], [true, false], null]);
    expect(view.isHost).toBe(false);
  });
});

describe("lobbyView self and rules", () => {
  // Member 0 is ready and member 1 is not, so reading the wrong member fails.
  it.each([
    ["self ready", "player-0", true],
    ["self not ready while another member is", "player-1", false],
    ["self absent from members", "player-9", false],
  ])("selfReady: %s", (_name, self, expected) => {
    const members = [member(0, { ready: true }), member(1, { ready: false })];
    const view = lobbyView(room(members, { self_player_id: self }));
    expect(view.selfReady).toBe(expected);
  });

  it.each([
    [true, "Standalone triplets: Allowed"],
    [false, "Standalone triplets: Not allowed"],
  ])("allow_triplets %j reads %j", (allow, text) => {
    const view = lobbyView(
      room([member(0)], { rules: { allow_triplets: allow } }),
    );
    expect(view.allowTriplets).toBe(allow);
    expect(view.rulesText).toBe(text);
  });
});

describe("lobbyView start gating", () => {
  const ready = { ready: true };
  const unready = { ready: false };
  const away = { ready: true, connected: false };

  it.each<[string, boolean, Partial<Member>[], boolean, string | null]>([
    ["host, four ready", true, [ready, ready, ready, ready], true, null],
    [
      "host, four members, one unready",
      true,
      [ready, ready, ready, unready],
      false,
      "Waiting for everyone to be ready",
    ],
    [
      "host, four ready, one disconnected (presence ignored)",
      true,
      [ready, away, ready, ready],
      true,
      null,
    ],
    [
      "host, three ready (one missing)",
      true,
      [ready, ready, ready],
      false,
      "Add bots or wait for 1 more player",
    ],
    [
      "host, three with an unready (member count wins)",
      true,
      [ready, unready, ready],
      false,
      "Add bots or wait for 1 more player",
    ],
    [
      "host, two members",
      true,
      [ready, ready],
      false,
      "Add bots or wait for 2 more players",
    ],
    [
      "host, alone",
      true,
      [unready],
      false,
      "Add bots or wait for 3 more players",
    ],
    [
      "non-host, four ready",
      false,
      [ready, ready, ready, ready],
      false,
      "Waiting for the host to start",
    ],
    [
      "non-host, four ready, one disconnected",
      false,
      [ready, away, ready, ready],
      false,
      "Waiting for the host to start",
    ],
    [
      "non-host, four with one unready",
      false,
      [ready, ready, ready, unready],
      false,
      null,
    ],
    ["non-host, three ready", false, [ready, ready, ready], false, null],
  ])("%s", (_name, asHost, overrides, canStart, startNote) => {
    const members = overrides.map((o, i) => member(i, o));
    // Host is always player-0; a non-host views the room as player-1.
    const view = lobbyView(
      room(members, { self_player_id: asHost ? "player-0" : "player-1" }),
    );
    expect(view.isHost).toBe(asHost);
    expect(view.canStart).toBe(canStart);
    expect(view.startNote).toBe(startNote);
  });
});

describe("lobbyView canAddBot", () => {
  it.each([
    ["host, one member", "player-0", 1, true],
    ["host, three members", "player-0", 3, true],
    ["host, four members", "player-0", 4, false],
    ["non-host, two members", "player-1", 2, false],
  ])("%s", (_name, self, count, expected) => {
    const members = Array.from({ length: count }, (_, i) => member(i));
    expect(lobbyView(room(members, { self_player_id: self })).canAddBot).toBe(
      expected,
    );
  });
});

describe("lobbyErrorMessage", () => {
  it.each<[ErrorCode, string]>([
    [
      "stale_room_revision",
      "The room changed before that went through. Check and try again.",
    ],
    ["room_not_ready", "Everyone must be ready before starting."],
    ["forbidden", "Only the host can do that."],
    ["room_started", "The game has already started."],
    ["room_full", "The room is full."],
    ["invalid_play", "Something went wrong. Try again."],
  ])("%s", (code, text) => {
    expect(lobbyErrorMessage(code)).toBe(text);
  });
});

describe("commandReducer", () => {
  const base = { version: 3, type: "command_result" } as const;
  const context = {
    room_code: "ABCDEF",
    room_revision: 3,
    game_id: null,
    game_revision: null,
  } as const;
  const accepted = (commandId: string): CommandResult => ({
    ...base,
    ...context,
    command_id: commandId,
    status: "accepted",
    error: null,
  });
  const rejected = (
    commandId: string | null,
    code: ErrorCode,
  ): CommandResult => ({
    ...base,
    ...context,
    command_id: commandId,
    status: "rejected",
    error: { code, message: "server text", reason: null },
  });

  it("starts with nothing pending and no error", () => {
    expect(initialCommandState).toEqual({ pending: null, error: null });
  });

  it("sent records the command and clears the previous error", () => {
    const state: CommandState = { pending: null, error: "old alert" };
    expect(commandReducer(state, { kind: "sent", commandId: "c1" })).toEqual({
      pending: "c1",
      error: null,
    });
  });

  it.each<[string, CommandResult, CommandState]>([
    ["accepted", accepted("c1"), { pending: null, error: null }],
    [
      "rejected maps the code to inline copy",
      rejected("c1", "room_not_ready"),
      { pending: null, error: lobbyErrorMessage("room_not_ready") },
    ],
  ])("matching result: %s", (_name, result, expected) => {
    const state: CommandState = { pending: "c1", error: null };
    expect(commandReducer(state, { kind: "result", result })).toEqual(expected);
  });

  it.each<[string, CommandState, CommandResult]>([
    [
      "different command id",
      { pending: "c1", error: "keep" },
      rejected("c2", "forbidden"),
    ],
    [
      "id differing only by case",
      { pending: "c1", error: null },
      accepted("C1"),
    ],
    [
      "rejection with null command id",
      { pending: "c1", error: null },
      rejected(null, "invalid_message"),
    ],
    [
      "nothing pending",
      { pending: null, error: "keep" },
      rejected("c1", "forbidden"),
    ],
  ])("ignores a result: %s", (_name, state, result) => {
    expect(commandReducer(state, { kind: "result", result })).toEqual(state);
  });

  it("closed clears pending but keeps the error", () => {
    expect(
      commandReducer({ pending: "c1", error: "alert" }, { kind: "closed" }),
    ).toEqual({ pending: null, error: "alert" });
  });

  it("interact clears the error but keeps pending", () => {
    expect(
      commandReducer({ pending: "c1", error: "alert" }, { kind: "interact" }),
    ).toEqual({ pending: "c1", error: null });
  });
});

describe("departureNotice", () => {
  const game = (complete: boolean): GameState => ({
    game_id: "game-1",
    game_revision: 5,
    seat: 0,
    hand: [],
    hand_counts: [0, 0, 0, 0],
    rules: { allow_triplets: false },
    turn: complete ? -1 : 0,
    current_play: { type: 0, cards: [] },
    last_player: -1,
    opening: false,
    passed: [false, false, false, false],
    pass_count: 0,
    complete,
    winner: complete ? 0 : -1,
    placements: complete ? [0, 1, 2, 3] : [],
  });
  // Names are deliberately not alphabetical, and Ann is not unique: players are
  // matched by id, and names come out in the previous member order.
  const names = ["Zed", "Bob", "Ann", "Ann"];
  const everyone = names.map((name, i) => member(i, { display_name: name }));
  const started = (complete: boolean) =>
    room(everyone, { started: true, game: game(complete) });
  const lobbyWithout = (...gone: number[]) =>
    room(
      everyone.filter((_, i) => !gone.includes(i)),
      { room_revision: 3 },
    );
  const duringPlay =
    " left, so the game ended. Share the link to fill the seat.";
  // Zed (player-0) hosts; the viewer is whoever the state says it is.
  const viewedBy = (index: number, state: RoomState): RoomState => ({
    ...state,
    self_player_id: `player-${index}`,
  });

  it.each([
    ["before a game started", room(everyone), lobbyWithout(1), null],
    ["the next state is still a game", started(false), started(false), null],
    [
      "one name, game in progress",
      started(false),
      lobbyWithout(1),
      `Bob${duringPlay}`,
    ],
    [
      "one name, game complete",
      started(true),
      lobbyWithout(1),
      "Bob left the room.",
    ],
    [
      "a duplicate display name",
      started(false),
      lobbyWithout(3),
      `Ann${duringPlay}`,
    ],
    [
      "two names in previous order",
      started(false),
      lobbyWithout(0, 2),
      `Zed and Ann${duringPlay}`,
    ],
    [
      "three names in previous order",
      started(true),
      lobbyWithout(0, 1, 3),
      "Zed, Bob and Ann left the room.",
    ],
    [
      "the host sent everyone back, seen by a guest",
      viewedBy(1, started(true)),
      viewedBy(1, lobbyWithout()),
      "Zed sent everyone back to the lobby.",
    ],
    [
      "the host sent everyone back, seen by the host",
      viewedBy(0, started(true)),
      viewedBy(0, lobbyWithout()),
      null,
    ],
    [
      "back in the lobby with nobody missing, but the game was unfinished",
      viewedBy(1, started(false)),
      viewedBy(1, lobbyWithout()),
      null,
    ],
  ])("%s", (_case, previous, next, expected) => {
    expect(departureNotice(previous, next)).toBe(expected);
  });
});
