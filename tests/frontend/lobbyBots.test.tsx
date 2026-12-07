// @vitest-environment jsdom
import { act, render, screen, within } from "@testing-library/react";
import AppShell from "../../frontend/src/app/AppShell";
import RoomScreen from "../../frontend/src/app/RoomScreen";
import { createGameClient } from "../../frontend/src/net/client";
import type { WebSocketLike } from "../../frontend/src/net/client";
import type { Member, RoomState } from "../../frontend/src/protocol/types";

// The real client and RoomScreen run; only the transport is replaced, so the
// revision and player id each bot command names are the real ones.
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
const human = (index: number, name: string): Member => ({
  player_id: `player-${index}`,
  display_name: name,
  ready: false,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
});
// The server reports bots as ready and never connected.
const bot: Member = {
  player_id: "bot-1",
  display_name: "Bot Ace",
  ready: true,
  connected: false,
  kind: "bot",
  difficulty: "easy",
  stand_in: false,
};
const lobby = (
  revision: number,
  members: readonly Member[],
  self = "player-0",
): RoomState => ({
  room_code: "ABCDEF",
  host_id: "player-0",
  self_player_id: self,
  members,
  rules: { allow_triplets: false },
  started: false,
  room_revision: revision,
  game: null,
});

function mount(initial: RoomState) {
  render(
    <AppShell status="">
      <RoomScreen
        session={session}
        onMembershipEnded={vi.fn()}
        onStartOver={vi.fn()}
      />
    </AppShell>,
  );
  const socket = () => sockets[sockets.length - 1] as FakeSocket;
  const deliver = (frame: Record<string, unknown>) =>
    act(() =>
      socket().onmessage?.({ data: JSON.stringify({ version: 3, ...frame }) }),
    );
  const accept = (commandId: unknown) =>
    deliver({
      type: "command_result",
      command_id: commandId,
      status: "accepted",
      error: null,
      room_code: "ABCDEF",
      room_revision: 4,
      game_id: null,
      game_revision: null,
    });
  act(() => {
    socket().onopen?.({});
  });
  accept(socket().sent[0].command_id);
  deliver({ type: "state_snapshot", state: initial });
  return {
    accept,
    update: (next: RoomState) => deliver({ type: "room_updated", state: next }),
    sent: (type: string) => socket().sent.filter((f) => f.type === type),
  };
}

const click = (element: HTMLElement) => act(() => element.click());
const row = (name: string) => screen.getByText(name).closest("li")!;

beforeEach(() => {
  sockets.length = 0;
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.mocked(createGameClient).mockClear();
});

describe("lobby bot controls", () => {
  it("lets the host add an Easy bot and remove it, naming the current revision and the bot", () => {
    const t = mount(lobby(3, [human(0, "Ann")]));

    const picker = screen.getByRole("group", { name: "Bot difficulty" });
    const easy = within(picker).getByRole("button", { name: "Easy" });
    expect(easy.getAttribute("aria-pressed")).toBe("true");
    const adds = screen.getAllByRole("button", { name: "Add bot" });
    expect(adds).toHaveLength(3);

    click(adds[0]);
    expect(t.sent("add_bot")).toEqual([
      expect.objectContaining({
        difficulty: "easy",
        expected_room_revision: 3,
      }),
    ]);
    t.accept(t.sent("add_bot")[0].command_id);

    t.update(lobby(4, [human(0, "Ann"), bot]));
    const botRow = row("Bot Ace");
    within(botRow).getByText("Bot · Easy");
    within(botRow).getByText("Ready");
    expect(botRow.textContent).not.toMatch(/connected/i);

    click(screen.getByRole("button", { name: "Remove Bot Ace" }));
    expect(t.sent("remove_bot")).toEqual([
      expect.objectContaining({
        player_id: "bot-1",
        expected_room_revision: 4,
      }),
    ]);
  });

  it("offers Easy then Hard, defaulting to Easy, and sends the chosen difficulty when adding a bot", () => {
    const t = mount(lobby(3, [human(0, "Ann")]));

    const picker = screen.getByRole("group", { name: "Bot difficulty" });
    const buttons = within(picker).getAllByRole("button");
    expect(buttons.map((b) => b.textContent)).toEqual(["Easy", "Hard"]);
    expect(buttons.map((b) => b.getAttribute("aria-pressed"))).toEqual([
      "true",
      "false",
    ]);
    click(buttons[1]);
    expect(buttons.map((b) => b.getAttribute("aria-pressed"))).toEqual([
      "false",
      "true",
    ]);

    click(screen.getAllByRole("button", { name: "Add bot" })[0]);
    expect(t.sent("add_bot")).toEqual([
      expect.objectContaining({
        difficulty: "hard",
        expected_room_revision: 3,
      }),
    ]);
  });

  it("shows a non-host the bot but no controls", () => {
    mount(lobby(4, [human(0, "Ann"), human(1, "Bob"), bot], "player-1"));

    within(row("Bot Ace")).getByText("Bot · Easy");
    screen.getByText("Waiting for player…");
    expect(screen.queryByRole("group", { name: "Bot difficulty" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Add bot" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Remove/ })).toBeNull();
  });
});
