// @vitest-environment jsdom
import { act, render, screen, within } from "@testing-library/react";
import AppShell from "../../frontend/src/app/AppShell";
import RoomScreen from "../../frontend/src/app/RoomScreen";
import { createGameClient } from "../../frontend/src/net/client";
import type { WebSocketLike } from "../../frontend/src/net/client";
import type {
  GameState,
  Member,
  RoomState,
} from "../../frontend/src/protocol/types";

// The real client and RoomScreen run; only the transport is replaced, so the
// revision a leave names, the pending state and the membership exit are real.
const sockets = vi.hoisted(() => [] as unknown[]);
vi.mock("../../frontend/src/net/client", async (importOriginal) => {
  const actual =
    await importOriginal<typeof import("../../frontend/src/net/client")>();
  return {
    ...actual,
    createGameClient: vi.fn(
      (options: Parameters<typeof actual.createGameClient>[0]) =>
        actual.createGameClient({
          ...options,
          url: "wss://game.example/api/ws",
          createSocket: () => {
            const socket = new FakeSocket();
            sockets.push(socket);
            return socket;
          },
        }),
    ),
  };
});

class FakeSocket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Array<Record<string, unknown>> = [];
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {}
}

const session = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-0",
};
const everyone: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, i) => ({
  player_id: `player-${i}`,
  display_name: name,
  ready: false,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));
const bot = (index: number): Member => ({
  player_id: `player-${index}`,
  display_name: `Bot ${index}`,
  ready: true,
  connected: false,
  kind: "bot",
  difficulty: "easy",
  stand_in: false,
});
const practiceMembers = [everyone[0], bot(1), bot(2), bot(3)];
const gameState = (complete: boolean): GameState => ({
  game_id: "game-1",
  game_revision: 9,
  seat: 0,
  hand: [{ rank: 1, suit: 1 }],
  hand_counts: [1, 5, 5, 5],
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
// Ann is the viewer. Each call states the revision, which only ever grows.
const room = (
  revision: number,
  game: GameState | null,
  members: readonly Member[] = everyone,
): RoomState => ({
  room_code: "ABCDEF",
  host_id: "player-0",
  self_player_id: "player-0",
  members,
  rules: { allow_triplets: false },
  started: game !== null,
  room_revision: revision,
  game,
});
const without = (...names: string[]) =>
  everyone.filter((m) => !names.includes(m.display_name));

function mount(initial: RoomState) {
  const onMembershipEnded = vi.fn();
  render(
    <AppShell status="">
      <RoomScreen
        session={session}
        onMembershipEnded={onMembershipEnded}
        onStartOver={vi.fn()}
      />
    </AppShell>,
  );
  const socket = () => sockets[sockets.length - 1] as FakeSocket;
  const deliver = (frame: Record<string, unknown>) =>
    act(() =>
      socket().onmessage?.({ data: JSON.stringify({ version: 3, ...frame }) }),
    );
  const state = (type: string, next: RoomState) =>
    deliver({ type, state: next });
  const result = (
    commandId: unknown,
    outcome: Record<string, unknown> = { status: "accepted", error: null },
  ) =>
    deliver({
      type: "command_result",
      command_id: commandId,
      room_code: "ABCDEF",
      room_revision: 5,
      game_id: null,
      game_revision: null,
      ...outcome,
    });
  act(() => {
    socket().onopen?.({});
  });
  deliver({
    type: "command_result",
    command_id: socket().sent[0].command_id,
    status: "accepted",
    error: null,
    room_code: null,
    room_revision: null,
    game_id: null,
    game_revision: null,
  });
  state("state_snapshot", initial);
  const leaves = () => socket().sent.filter((f) => f.type === "leave_room");
  return { socket, state, result, leaves, onMembershipEnded };
}

const headerLeave = () =>
  within(screen.getByRole("banner")).getByRole("button", {
    name: "Leave room ABCDEF",
  }) as HTMLButtonElement;
const click = (element: HTMLElement) => act(() => element.click());
const button = (name: string) =>
  screen.getByRole("button", { name }) as HTMLButtonElement;

beforeEach(() => {
  sockets.length = 0;
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.mocked(createGameClient).mockClear();
});

describe("leaving from the game board", () => {
  it.each([
    [
      "during play",
      false,
      "state_updated",
      "Leave room ABCDEF? A bot will take your seat.",
      "Pass",
    ],
    [
      "after completion",
      true,
      "game_completed",
      "Leave room ABCDEF? The others will go back to the lobby.",
      "Rematch",
    ],
  ])(
    "%s: confirms inline, Stay sends nothing, Leave names the current revision, and the accepted leave ends membership",
    (_when, complete, laterEvent, question, hiddenAction) => {
      const t = mount(room(3, gameState(complete)));
      expect(headerLeave().textContent).toBe("Leave");

      click(headerLeave());
      screen.getByText(question);
      expect(screen.queryByRole("button", { name: hiddenAction })).toBeNull();
      click(button("Stay"));
      expect(screen.queryByText(question)).toBeNull();
      button(hiddenAction);
      expect(t.leaves()).toHaveLength(0);

      // The revision is read when Leave is pressed, not when it was offered.
      click(headerLeave());
      t.state(laterEvent, room(4, gameState(complete)));
      click(button("Leave"));
      expect(t.leaves()).toEqual([
        expect.objectContaining({ expected_room_revision: 4 }),
      ]);

      t.result(t.leaves()[0].command_id);
      act(() => t.socket().onclose?.({ code: 1000 }));
      expect(t.onMembershipEnded).toHaveBeenCalledTimes(1);
    },
  );

  it("is unavailable while reconnecting", () => {
    const t = mount(room(3, gameState(false)));
    expect(headerLeave().disabled).toBe(false);

    act(() => t.socket().onclose?.({ code: 1006 }));

    expect(headerLeave().disabled).toBe(true);
  });

  it("stays unavailable until a rejected leave is answered, then shows the server-failure text", () => {
    const t = mount(room(3, gameState(false)));
    click(headerLeave());
    click(button("Leave"));
    expect(headerLeave().disabled).toBe(true);

    t.result(t.leaves()[0].command_id, {
      status: "rejected",
      error: { code: "internal_error", message: "boom" },
      game_id: "game-1",
      game_revision: 9,
    });

    screen.getByText("The server couldn't process that. Try again.");
    expect(headerLeave().disabled).toBe(false);
    expect(t.onMembershipEnded).not.toHaveBeenCalled();
  });

  // The confirmation names what the leave does to the others, so it follows
  // who the others are: with only bots left the room is deleted, not left open,
  // and with a human left in an unfinished game a bot takes the seat.
  it.each([
    [
      "only bots remain, mid-game",
      false,
      practiceMembers,
      "Leave room ABCDEF? This ends the practice game.",
    ],
    [
      "only bots remain, at game over",
      true,
      practiceMembers,
      "Leave room ABCDEF? This closes the room.",
    ],
    [
      "a human remains beside the bots",
      false,
      [...everyone.slice(0, 2), bot(2), bot(3)],
      "Leave room ABCDEF? A bot will take your seat.",
    ],
  ])("%s", (_case, complete, members, question) => {
    mount(room(3, gameState(complete), members));

    click(headerLeave());

    screen.getByText(question);
  });
});

describe("what remaining players see when someone leaves", () => {
  const noticeLine = (text: string) =>
    screen.getByText(text).closest('[role="status"]');

  it("names the leaver in the lobby, keeps the line through lobby updates, and replaces it after the next game", () => {
    const t = mount(room(3, gameState(false)));
    expect(headerLeave()).toBeTruthy();

    t.state("room_updated", room(4, null, without("Bob")));

    const first =
      "Bob left, so the game ended. Share the link to fill the seat.";
    expect(noticeLine(first)).not.toBeNull();
    // The game Leave control belongs to the board only.
    expect(
      within(screen.getByRole("banner")).queryByRole("button", {
        name: "Leave room ABCDEF",
      }),
    ).toBeNull();

    // Eve takes the seat, the game restarts and finishes, then Cy leaves.
    const refilled = [
      ...without("Bob"),
      { ...everyone[1], display_name: "Eve" },
    ];
    t.state("room_updated", room(5, null, refilled));
    expect(noticeLine(first)).not.toBeNull();

    t.state("game_started", room(6, gameState(false), refilled));
    t.state("game_completed", room(7, gameState(true), refilled));
    t.state(
      "room_updated",
      room(
        8,
        null,
        refilled.filter((m) => m.display_name !== "Cy"),
      ),
    );

    expect(noticeLine("Cy left the room.")).not.toBeNull();
    expect(screen.queryByText(first)).toBeNull();
  });
});
