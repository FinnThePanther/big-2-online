// @vitest-environment jsdom
import { StrictMode } from "react";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../../frontend/src/app/App";
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import type { AppearanceController } from "../../frontend/src/appearance/controller";
import { cardLabel } from "../../frontend/src/cards/cards";
import type { WebSocketLike } from "../../frontend/src/net/client";
import type {
  GameState,
  Member,
  RoomState,
} from "../../frontend/src/protocol/types";
import { SessionStorageKey } from "../../frontend/src/session/session";

// App, Shell, picker, controller, room, hand and client stay real. These doubles
// replace only the HTTP/WebSocket network and absent jsdom native dialog APIs.
const sockets: Socket[] = [];
class Socket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Record<string, unknown>[] = [];
  closed = false;
  constructor() {
    sockets.push(this);
  }
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {
    this.closed = true;
    this.onclose?.({ code: 1000 });
  }
  receive(frame: unknown) {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
}
const controllers: AppearanceController[] = [];
const nativeDialogMethods = Object.fromEntries(
  ["showModal", "close"].map((method) => [
    method,
    Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, method),
  ]),
);
const json = (body: unknown) =>
  new Response(JSON.stringify(body), {
    headers: { "Content-Type": "application/json" },
  });
const button = (name: string) =>
  screen.getByRole("button", { name }) as HTMLButtonElement;
const click = (name: string) => act(() => button(name).click());
const applied = () => ({
  palette: document.documentElement.dataset.palette,
  appearance: document.documentElement.dataset.appearance,
  resolvedAppearance: document.documentElement.dataset.resolvedAppearance,
});
function controller() {
  const appearance = createAppearanceController();
  controllers.push(appearance);
  return appearance;
}
function choose(palette: string, appearance: string) {
  act(() =>
    within(screen.getByRole("banner"))
      .getByRole("button", { name: "Appearance" })
      .click(),
  );
  const dialog = screen.getByRole("dialog", { name: "Appearance" });
  fireEvent.change(within(dialog).getByRole("combobox", { name: "Palette" }), {
    target: { value: palette },
  });
  fireEvent.change(
    within(dialog).getByRole("combobox", { name: "Appearance" }),
    { target: { value: appearance } },
  );
  expect(applied()).toEqual({
    palette,
    appearance,
    resolvedAppearance: appearance,
  });
  click("Close");
  expect(screen.queryByRole("dialog", { name: "Appearance" })).toBeNull();
}

beforeEach(() => {
  sockets.length = 0;
  window.localStorage.clear();
  window.history.replaceState(null, "", "/");
  for (const attribute of [
    "data-palette",
    "data-appearance",
    "data-resolved-appearance",
  ])
    document.documentElement.removeAttribute(attribute);
  vi.stubGlobal("WebSocket", Socket);
  vi.stubGlobal("matchMedia", (query: string) => ({
    media: query,
    matches: false,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string | URL | Request) => {
      expect(String(url)).toBe("/api/health");
      return Promise.resolve(json({ status: "ok" }));
    }),
  );
  // Does not implement a focus trap or Escape. Those remain native-browser QA.
  // The opener is NOT restored here: the production close handler must do it.
  Object.defineProperty(HTMLDialogElement.prototype, "showModal", {
    configurable: true,
    value: vi.fn(function (this: HTMLDialogElement) {
      this.setAttribute("open", "");
      this.querySelector<HTMLElement>("select, button")?.focus();
    }),
  });
  Object.defineProperty(HTMLDialogElement.prototype, "close", {
    configurable: true,
    value: vi.fn(function (this: HTMLDialogElement) {
      if (!this.open) return;
      this.removeAttribute("open");
      this.dispatchEvent(new Event("close"));
    }),
  });
});
afterEach(() => {
  cleanup();
  for (const appearance of controllers.splice(0)) appearance.stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  for (const [method, descriptor] of Object.entries(nativeDialogMethods)) {
    if (descriptor)
      Object.defineProperty(HTMLDialogElement.prototype, method, descriptor);
    else Reflect.deleteProperty(HTMLDialogElement.prototype, method);
  }
  window.localStorage.clear();
  for (const attribute of [
    "data-palette",
    "data-appearance",
    "data-resolved-appearance",
  ])
    document.documentElement.removeAttribute(attribute);
});

describe("Appearance through the real app", () => {
  it("offers independent immediate choices in a modal, restores focus, keeps entry input and resets a new app", async () => {
    const appearance = controller();
    const view = render(
      <StrictMode>
        <App appearance={appearance} />
      </StrictMode>,
    );
    // AppShell must start before paint, including StrictMode stop/start.
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "light",
    });
    expect(screen.queryByRole("dialog", { name: "Appearance" })).toBeNull();
    const name = screen.getByLabelText("Display name") as HTMLInputElement;
    const roomCode = screen.getByLabelText(/Room code/) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Ada" } });
    fireEvent.change(roomCode, { target: { value: "ABCDEF" } });
    const opener = within(screen.getByRole("banner")).getByRole("button", {
      name: "Appearance",
    });
    expect(screen.getAllByRole("button", { name: "Appearance" })).toHaveLength(
      1,
    );
    await userEvent.click(opener);
    const dialog = screen.getByRole("dialog", {
      name: "Appearance",
    }) as HTMLDialogElement;
    expect(dialog.open).toBe(true);
    expect(HTMLDialogElement.prototype.showModal).toHaveBeenCalled();
    const palette = within(dialog).getByRole("combobox", {
      name: "Palette",
    }) as HTMLSelectElement;
    const mode = within(dialog).getByRole("combobox", {
      name: "Appearance",
    }) as HTMLSelectElement;
    expect([...palette.options].map((option) => option.textContent)).toEqual([
      "Green",
      "Blue",
      "Purple",
      "Red",
      "Orange",
      "Monochrome",
    ]);
    expect([...mode.options].map((option) => option.textContent)).toEqual([
      "Light",
      "Dark",
      "System",
    ]);
    expect(palette.value).toBe("monochrome");
    expect(mode.value).toBe("system");
    await userEvent.selectOptions(palette, "green");
    expect(applied()).toEqual({
      palette: "green",
      appearance: "system",
      resolvedAppearance: "light",
    });
    await userEvent.selectOptions(palette, "monochrome");
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "light",
    });
    await userEvent.selectOptions(palette, "blue");
    expect(applied()).toEqual({
      palette: "blue",
      appearance: "system",
      resolvedAppearance: "light",
    });
    await userEvent.selectOptions(mode, "dark");
    expect(applied()).toEqual({
      palette: "blue",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    await userEvent.selectOptions(palette, "monochrome");
    expect(mode.value).toBe("dark");
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Close" }),
    );
    expect(document.activeElement).toBe(opener);
    expect(screen.queryByRole("dialog", { name: "Appearance" })).toBeNull();
    expect(screen.getByLabelText("Display name")).toBe(name);
    expect(name.value).toBe("Ada");
    expect((screen.getByLabelText(/Room code/) as HTMLInputElement).value).toBe(
      "ABCDEF",
    );
    await userEvent.click(opener);
    const reopened = screen.getByRole("dialog", { name: "Appearance" });
    expect(
      (
        within(reopened).getByRole("combobox", {
          name: "Palette",
        }) as HTMLSelectElement
      ).value,
    ).toBe("monochrome");
    expect(
      (
        within(reopened).getByRole("combobox", {
          name: "Appearance",
        }) as HTMLSelectElement
      ).value,
    ).toBe("dark");
    // A native dismissal emits close; focus return belongs to the app handler.
    act(() => (reopened as HTMLDialogElement).close());
    expect(document.activeElement).toBe(opener);
    expect(sockets).toHaveLength(0);
    expect(window.localStorage.length).toBe(0);
    view.unmount();
    render(<App />);
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "light",
    });
    await act(async () => {}); // settle the real App health-check Promise
  });

  it("preserves the actual room/client, selected card and pending play through theme/reconnect/screen transitions", async () => {
    vi.useFakeTimers();
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("visible");
    window.localStorage.setItem(SessionStorageKey, JSON.stringify(session));
    const appearance = controller();
    render(<App appearance={appearance} />);
    await act(async () => {});
    const socket = sockets[0];
    connect(socket, room(3, game));
    const card = screen.getByRole("button", { name: cardLabel(game.hand[0]) });
    act(() => card.click());
    expect(card.getAttribute("aria-pressed")).toBe("true");
    click("Play");
    const play = socket.sent.find((frame) => frame.type === "play")!;
    expect(play).toEqual({
      version: 2,
      type: "play",
      command_id: expect.any(String),
      game_id: "game-1",
      expected_game_revision: 9,
      cards: [{ rank: 1, suit: 1 }],
    });
    const busy = () =>
      screen
        .getByRole("button", { name: "Playing…" })
        .closest("[aria-busy]")!
        .getAttribute("aria-busy");
    expect(busy()).toBe("true");
    choose("purple", "dark");
    expect(screen.getByRole("button", { name: cardLabel(game.hand[0]) })).toBe(
      card,
    );
    expect(card.getAttribute("aria-pressed")).toBe("true");
    expect(busy()).toBe("true");
    expect(sockets).toHaveLength(1);
    expect(socket.closed).toBe(false);
    expect(socket.sent).toEqual([
      expect.objectContaining({
        type: "authenticate",
        session_token: session.session_token,
      }),
      play,
    ]);
    expect(JSON.parse(window.localStorage.getItem(SessionStorageKey)!)).toEqual(
      session,
    );

    act(() => socket.onclose?.({ code: 1006 }));
    screen.getByText("Reconnecting…");
    choose("orange", "light");
    expect(sockets).toHaveLength(1); // appearance must not reconnect the client
    expect(card.getAttribute("aria-pressed")).toBe("true");
    act(() => window.dispatchEvent(new Event("online")));
    expect(sockets).toHaveLength(2);
    const recovered = sockets[1];
    connect(recovered, room(3, game));
    expect(screen.queryByText("Reconnecting…")).toBeNull();
    expect(screen.getByRole("button", { name: cardLabel(game.hand[0]) })).toBe(
      card,
    );
    expect(recovered.sent).toEqual([
      expect.objectContaining({
        type: "authenticate",
        session_token: session.session_token,
      }),
      play,
    ]);
    expect(busy()).toBe("true"); // same command, not a cleared or new pending action
    expect(card.getAttribute("aria-pressed")).toBe("true");
    choose("blue", "dark");
    expect(sockets).toHaveLength(2);
    expect(recovered.closed).toBe(false);
    expect(recovered.sent).toHaveLength(2);
    act(() => recovered.receive(result(play.command_id, "rejected")));
    expect(button("Play").disabled).toBe(false);
    expect(card.getAttribute("aria-pressed")).toBe("true");

    act(() =>
      recovered.receive({
        version: 2,
        type: "game_completed",
        state: room(4, {
          ...game,
          game_revision: 10,
          complete: true,
          turn: -1,
          winner: 1,
        }),
      }),
    );
    button("Rematch");
    choose("monochrome", "dark");
    act(() =>
      recovered.receive({
        version: 2,
        type: "room_updated",
        state: room(5, null),
      }),
    );
    button("Mark ready");
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    expect(recovered.closed).toBe(false);
    expect(sockets).toHaveLength(2);
    click("Leave room");
    click("Leave");
    const leave = recovered.sent.find((frame) => frame.type === "leave_room")!;
    act(() => recovered.receive(result(leave.command_id)));
    screen.getByLabelText("Display name");
    expect(window.localStorage.getItem(SessionStorageKey)).toBeNull();
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
    // The shared picker remains available after membership ends.
    click("Appearance");
    const dialog = screen.getByRole("dialog", { name: "Appearance" });
    expect(
      (
        within(dialog).getByRole("combobox", {
          name: "Palette",
        }) as HTMLSelectElement
      ).value,
    ).toBe("monochrome");
    click("Close");
  });
});

const session = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-0",
};
const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map(
  (display_name, index) => ({
    player_id: `player-${index}`,
    display_name,
    ready: false,
    connected: true,
    kind: "human",
    difficulty: null,
    stand_in: false,
  }),
);
const game: GameState = {
  game_id: "game-1",
  game_revision: 9,
  seat: 0,
  hand: [
    { rank: 1, suit: 1 },
    { rank: 10, suit: 3 },
  ],
  hand_counts: [2, 5, 5, 5],
  rules: { allow_triplets: false },
  turn: 0,
  current_play: { type: 0, cards: [] },
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
};
const room = (room_revision: number, game: GameState | null): RoomState => ({
  room_code: "ABCDEF",
  host_id: "player-0",
  self_player_id: "player-0",
  members,
  rules: { allow_triplets: false },
  started: game !== null,
  room_revision,
  game,
});
function result(command_id: unknown, status = "accepted") {
  return {
    version: 2,
    type: "command_result",
    command_id,
    status,
    error:
      status === "accepted"
        ? null
        : { code: "internal_error", message: "x", reason: null },
    room_code: "ABCDEF",
    room_revision: 3,
    game_id: "game-1",
    game_revision: 9,
  };
}
function connect(socket: Socket, state: RoomState) {
  act(() => {
    socket.onopen?.({});
    socket.receive(result(socket.sent[0].command_id));
    socket.receive({ version: 2, type: "state_snapshot", state });
  });
}
