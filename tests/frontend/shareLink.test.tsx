// @vitest-environment jsdom
import { act, render, screen } from "@testing-library/react";
import AppShell from "../../frontend/src/app/AppShell";
import RoomScreen from "../../frontend/src/app/RoomScreen";
import { createGameClient } from "../../frontend/src/net/client";
import type { WebSocketLike } from "../../frontend/src/net/client";
import type { Member, RoomState } from "../../frontend/src/protocol/types";

// The real client and RoomScreen run; only the transport is replaced, so the
// share link the lobby renders is the real one. Same boundary as
// leave.test.tsx and lobbyBots.test.tsx.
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
const members: Member[] = ["Ann", "Bob"].map((name, i) => ({
  player_id: `player-${i}`,
  display_name: name,
  ready: false,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));
const lobby = (): RoomState => ({
  room_code: "ABCDEF",
  host_id: "player-0",
  self_player_id: "player-0",
  members,
  rules: { allow_triplets: false },
  started: false,
  room_revision: 3,
  game: null,
});

// Mounts RoomScreen and drives it into the lobby, where the share link lives.
function mount() {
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
  act(() => {
    socket().onopen?.({});
  });
  deliver({
    type: "command_result",
    command_id: socket().sent[0].command_id,
    status: "accepted",
    error: null,
    room_code: "ABCDEF",
    room_revision: 4,
    game_id: null,
    game_revision: null,
  });
  deliver({ type: "state_snapshot", state: lobby() });
}

// navigator.clipboard is not writable through vi.stubGlobal; swap the
// property directly and restore it after each test.
const clipboardDescriptor = Object.getOwnPropertyDescriptor(
  navigator,
  "clipboard",
);
const stubClipboard = (clipboard: unknown) =>
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: clipboard,
  });

const linkField = () => screen.getByLabelText("Share link") as HTMLInputElement;
// copy() is async, so the click must flush its continuation.
const clickCopy = () =>
  act(async () => {
    screen.getByRole("button", { name: "Copy link" }).click();
  });

beforeEach(() => {
  sockets.length = 0;
});
afterEach(() => {
  if (clipboardDescriptor !== undefined) {
    Object.defineProperty(navigator, "clipboard", clipboardDescriptor);
  } else {
    Reflect.deleteProperty(navigator, "clipboard");
  }
  vi.mocked(createGameClient).mockClear();
});

describe("the lobby invite link", () => {
  it("carries only the public room code — no session token, player id, or game data (AC6)", () => {
    mount();

    const url = new URL(linkField().value);
    expect(url.origin).toBe(window.location.origin);
    expect(url.pathname).toBe("/");
    expect([...url.searchParams.keys()]).toEqual(["room"]);
    expect(url.searchParams.get("room")).toBe("ABCDEF");
    expect(url.hash).toBe("");
    expect(linkField().value).not.toContain(session.session_token);
    expect(linkField().value).not.toContain(session.player_id);
    screen.getByRole("button", { name: "Copy link" });
  });

  it("confirms once the clipboard write succeeds (AC7)", async () => {
    mount();
    const writeText = vi
      .fn<(text: string) => Promise<void>>()
      .mockResolvedValue(undefined);
    stubClipboard({ writeText });

    await clickCopy();

    expect(writeText).toHaveBeenCalledExactlyOnceWith(linkField().value);
    const note = screen.getByText("Link copied.").closest('[role="status"]');
    expect(note).not.toBeNull();
  });

  it.each([
    [
      "rejects the write",
      { writeText: () => Promise.reject(new Error("denied")) },
    ],
    ["is unavailable", undefined],
  ])(
    "selects the link for manual copying when the clipboard %s (AC7)",
    async (_case, clipboard) => {
      mount();
      stubClipboard(clipboard);
      const field = linkField();

      await clickCopy();

      screen.getByText("Copy the link above.");
      expect(field.selectionStart).toBe(0);
      expect(field.selectionEnd).toBe(field.value.length);
    },
  );
});
