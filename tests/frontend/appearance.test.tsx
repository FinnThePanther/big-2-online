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
import { devicePreferences, selectSetting } from "./settingsHarness";
import fixtures from "../protocol/fixtures.json";
import {
  createAppUpdates,
  type AppUpdates,
  type RegisterUpdates,
} from "../../frontend/src/updates/controller";

// App, Shell, picker, controller, room, hand and client stay real. These doubles
// replace only the HTTP/WebSocket network and absent jsdom native dialog APIs.
const sockets: Socket[] = [];
let device: ReturnType<typeof devicePreferences>;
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
const updatesControllers: AppUpdates[] = [];
const nativeDialogMethods = Object.fromEntries(
  ["showModal", "close"].map((method) => [
    method,
    Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, method),
  ]),
);
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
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
function choose(palette: string, appearance: string, motion = "Reduce") {
  act(() =>
    within(screen.getByRole("banner"))
      .getByRole("button", { name: "Settings" })
      .click(),
  );
  const dialog = screen.getByRole("dialog", { name: "Settings" });
  fireEvent.change(within(dialog).getByRole("combobox", { name: "Palette" }), {
    target: { value: palette },
  });
  fireEvent.change(
    within(dialog).getByRole("combobox", { name: "Appearance" }),
    { target: { value: appearance } },
  );
  selectSetting("Reduced motion", motion, dialog);
  expect(applied()).toEqual({
    palette,
    appearance,
    resolvedAppearance: appearance,
  });
  click("Close");
  expect(screen.queryByRole("dialog", { name: "Settings" })).toBeNull();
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
  device = devicePreferences();
  vi.stubGlobal("matchMedia", device.matchMedia);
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
  for (const updates of updatesControllers.splice(0)) updates.stop();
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

describe("Settings through the real app", () => {
  it("offers independent immediate choices in one modal, restores focus, keeps entry input and restores a new app", async () => {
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
    expect(screen.queryByRole("dialog", { name: "Settings" })).toBeNull();
    const name = screen.getByLabelText("Display name") as HTMLInputElement;
    const roomCode = screen.getByLabelText(/Room code/) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Ada" } });
    fireEvent.change(roomCode, { target: { value: "ABCDEF" } });
    const opener = within(screen.getByRole("banner")).getByRole("button", {
      name: "Settings",
    });
    expect(screen.getAllByRole("button", { name: "Settings" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "Appearance" })).toBeNull();
    await userEvent.click(opener);
    const dialog = screen.getByRole("dialog", {
      name: "Settings",
    }) as HTMLDialogElement;
    expect(dialog.open).toBe(true);
    expect(HTMLDialogElement.prototype.showModal).toHaveBeenCalled();
    const palette = within(dialog).getByRole("combobox", {
      name: "Palette",
    }) as HTMLSelectElement;
    const mode = within(dialog).getByRole("combobox", {
      name: "Appearance",
    }) as HTMLSelectElement;
    const motion = within(dialog).getByRole("combobox", {
      name: "Reduced motion",
    }) as HTMLSelectElement;
    expect([...motion.options].map((option) => option.textContent)).toEqual([
      "System",
      "Reduce",
      "Allow",
    ]);
    expect(motion.selectedOptions[0].textContent).toBe("System");
    act(() => {
      device.color.change(true);
      device.motion.change(true);
    });
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "system",
      resolvedAppearance: "dark",
    });
    expect(name.value).toBe("Ada");
    expect(roomCode.value).toBe("ABCDEF");
    expect(screen.getByLabelText("Display name")).toBe(name);
    act(() => {
      device.color.change(false);
      device.motion.change(false);
    });
    await userEvent.selectOptions(
      motion,
      within(motion).getByRole("option", { name: "Reduce" }),
    );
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
    expect(screen.queryByRole("dialog", { name: "Settings" })).toBeNull();
    expect(screen.getByLabelText("Display name")).toBe(name);
    expect(screen.getByLabelText(/Room code/)).toBe(roomCode);
    expect(name.value).toBe("Ada");
    expect((screen.getByLabelText(/Room code/) as HTMLInputElement).value).toBe(
      "ABCDEF",
    );
    await userEvent.click(opener);
    const reopened = screen.getByRole("dialog", { name: "Settings" });
    expect(
      (
        within(reopened).getByRole("combobox", {
          name: "Reduced motion",
        }) as HTMLSelectElement
      ).selectedOptions[0].textContent,
    ).toBe("Reduce");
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
    expect(window.localStorage.getItem(SessionStorageKey)).toBeNull();
    expect(
      vi
        .mocked(fetch)
        .mock.calls.every(([url]) => String(url) === "/api/health"),
    ).toBe(true);
    view.unmount();
    render(<App />);
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "dark",
      resolvedAppearance: "dark",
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
      version: 3,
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
    choose("orange", "light", "Allow");
    choose("orange", "light", "System");
    act(() => {
      device.color.change(true);
      device.motion.change(true);
    });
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
    choose("blue", "dark", "System");
    expect(sockets).toHaveLength(2);
    expect(recovered.closed).toBe(false);
    expect(recovered.sent).toHaveLength(2);
    act(() => recovered.receive(result(play.command_id, "rejected")));
    expect(button("Play").disabled).toBe(false);
    expect(card.getAttribute("aria-pressed")).toBe("true");

    act(() =>
      recovered.receive({
        version: 3,
        type: "game_completed",
        state: room(4, {
          ...game,
          game_revision: 10,
          complete: true,
          turn: -1,
          winner: 1,
          placements: [1, 2, 3, 0],
        }),
      }),
    );
    button("Rematch");
    choose("monochrome", "dark");
    act(() =>
      recovered.receive({
        version: 3,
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
    click("Settings");
    const dialog = screen.getByRole("dialog", { name: "Settings" });
    expect(
      (
        within(dialog).getByRole("combobox", {
          name: "Palette",
        }) as HTMLSelectElement
      ).value,
    ).toBe("monochrome");
    click("Close");

    // A fresh membership is a screen/lifecycle change, not a preference reset.
    const nextSession = {
      ...session,
      room_code: "UVWXYZ",
      session_token: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
    };
    vi.mocked(fetch).mockImplementation((url, init) => {
      expect(String(url)).toBe("/api/rooms");
      return Promise.resolve(
        json(
          {
            ...fixtures.registration_responses.create_room,
            ...nextSession,
            command_id: JSON.parse(String(init?.body)).command_id,
          },
          201,
        ),
      );
    });
    fireEvent.change(screen.getByLabelText("Display name"), {
      target: { value: "Ada" },
    });
    click("Create room");
    await act(async () => {});
    expect(sockets).toHaveLength(3);
    connect(sockets[2], { ...room(1, null), room_code: "UVWXYZ" });
    button("Mark ready");
    expect(sockets[2].sent[0]).toMatchObject({
      type: "authenticate",
      session_token: nextSession.session_token,
    });
    click("Settings");
    const nextDialog = screen.getByRole("dialog", { name: "Settings" });
    expect(
      (
        within(nextDialog).getByRole("combobox", {
          name: "Appearance",
        }) as HTMLSelectElement
      ).value,
    ).toBe("dark");
    expect(
      (
        within(nextDialog).getByRole("combobox", {
          name: "Reduced motion",
        }) as HTMLSelectElement
      ).selectedOptions[0].textContent,
    ).toBe("Reduce");
    expect(applied()).toEqual({
      palette: "monochrome",
      appearance: "dark",
      resolvedAppearance: "dark",
    });
  });

  it.each([
    ["play", false],
    ["pass", false],
    ["play", true],
    ["pass", true],
  ] as const)(
    "keeps selected cards and pending %s through all settings/OS changes, including result while open (quota=%s)",
    async (action, quota) => {
      window.localStorage.setItem(SessionStorageKey, JSON.stringify(session));
      const readSession = window.localStorage.getItem(SessionStorageKey);
      const appearance = controller();
      render(<App appearance={appearance} />);
      await act(async () => {});
      const current: GameState =
        action === "pass"
          ? {
              ...game,
              current_play: { type: 1, cards: [{ rank: 6, suit: 2 }] },
              last_player: 1,
            }
          : game;
      const socket = sockets[0];
      connect(socket, room(3, current));
      if (quota)
        vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
          throw new DOMException("full", "QuotaExceededError");
        });
      const card = button(cardLabel(game.hand[0]));
      act(() => card.click());
      click(action === "play" ? "Play" : "Pass");
      const mutation = socket.sent.find((frame) => frame.type === action)!;
      expect(mutation).toBeDefined();
      const pendingLabel = action === "play" ? "Playing…" : "Passing…";
      const pendingButton = button(pendingLabel);
      const board = document.querySelector(".game-table");
      click("Settings");
      const dialog = screen.getByRole("dialog", { name: "Settings" });
      for (const choice of ["Reduce", "Allow", "System"]) {
        selectSetting("Reduced motion", choice, dialog);
        selectSetting("Palette", "Blue", dialog);
        selectSetting("Appearance", "System", dialog);
        act(() => {
          device.color.change(true);
          device.motion.change(true);
          device.color.change(false);
          device.motion.change(false);
        });
        expect(button(pendingLabel)).toBe(pendingButton);
        expect(document.querySelector(".game-table")).toBe(board);
        expect(button(cardLabel(game.hand[0]))).toBe(card);
        expect(card.getAttribute("aria-pressed")).toBe("true");
        expect(socket.closed).toBe(false);
        expect(sockets).toHaveLength(1);
        expect(socket.sent).toHaveLength(2);
        expect(socket.sent[1]).toBe(mutation);
        expect(window.localStorage.getItem(SessionStorageKey)).toBe(
          readSession,
        );
      }
      act(() => {
        socket.receive(result(mutation.command_id));
        socket.receive({
          version: 3,
          type: "state_updated",
          state: room(4, {
            ...current,
            game_revision: 10,
            turn: 1,
            hand: action === "play" ? game.hand.slice(1) : game.hand,
            hand_counts: action === "play" ? [1, 5, 5, 5] : game.hand_counts,
            current_play:
              action === "play"
                ? { type: 1, cards: [game.hand[0]] }
                : current.current_play,
            last_player: action === "play" ? 0 : 1,
            passed:
              action === "pass" ? [true, false, false, false] : game.passed,
            pass_count: action === "pass" ? 1 : 0,
          }),
        });
      });
      expect(screen.getByRole("dialog", { name: "Settings" })).toBe(dialog);
      expect(screen.queryByRole("button", { name: pendingLabel })).toBeNull();
      expect(document.querySelector(".game-table")).toBe(board);
      const hand = screen.getByRole("group", { name: "Your hand" });
      if (action === "pass") {
        expect(
          within(hand).getByRole("button", { name: cardLabel(game.hand[0]) }),
        ).toBe(card);
        expect(card.getAttribute("aria-pressed")).toBe("true");
      } else {
        expect(
          within(hand).queryByRole("button", { name: cardLabel(game.hand[0]) }),
        ).toBeNull();
        expect(within(hand).getAllByRole("button")).toHaveLength(1);
      }
      click("Close");
      expect(sockets).toHaveLength(1);
      expect(socket.sent).toHaveLength(2);
      expect(vi.mocked(fetch).mock.calls).toHaveLength(1);
    },
  );

  it.each([null, 4001, 4002, 4003, 1006])(
    "keeps one shared Settings interface on connecting/recovery screen %s without retrying it",
    async (code) => {
      window.localStorage.setItem(SessionStorageKey, JSON.stringify(session));
      render(<App appearance={controller()} />);
      await act(async () => {});
      const socket = sockets[0];
      if (code !== null) act(() => socket.onclose?.({ code }));
      expect(screen.getAllByRole("button", { name: "Settings" })).toHaveLength(
        1,
      );
      expect(screen.queryByRole("button", { name: "Appearance" })).toBeNull();
      choose("green", "light", "Allow");
      expect(sockets).toHaveLength(1);
      expect(socket.sent).toHaveLength(0);
      expect(window.localStorage.getItem(SessionStorageKey)).toBe(
        JSON.stringify(session),
      );
    },
  );

  it("keeps the rendered hand selectable under Reduce without dispatching a game action (semantic state only)", async () => {
    window.localStorage.setItem(SessionStorageKey, JSON.stringify(session));
    const appearance = controller();
    render(<App appearance={appearance} />);
    await act(async () => {});
    choose("purple", "dark", "Reduce");
    connect(sockets[0], room(1, { ...game, game_revision: 1 }));
    const hand = screen.getByRole("group", { name: "Your hand" });
    const cards = within(hand).getAllByRole("button");
    expect(cards).toHaveLength(game.hand.length);
    expect(appearance.getSnapshot()).toMatchObject({
      motion: "reduce",
      resolvedMotion: "reduce",
    });
    for (const card of game.hand)
      expect(
        within(hand)
          .getByRole("button", { name: cardLabel(card) })
          .getAttribute("aria-pressed"),
      ).toBe("false");
    expect(button("Play").disabled).toBe(true);
    const selected = within(hand).getByRole("button", {
      name: cardLabel(game.hand[0]),
    });
    act(() => selected.click());
    expect(
      within(hand).getByRole("button", { name: cardLabel(game.hand[0]) }),
    ).toBe(selected);
    expect(selected.getAttribute("aria-pressed")).toBe("true");
    expect(button("Play").disabled).toBe(false);
    expect(sockets[0].sent).toHaveLength(1);
    // Spatial/static visual cues and temporal settling need real-browser
    // evidence (AC-04/05, N-07); jsdom proves policy/control state only.
  });

  it("preserves opt-in update/pending guards through settings changes (mocked worker boundary only)", async () => {
    window.localStorage.setItem(SessionStorageKey, JSON.stringify(session));
    let callbacks!: Parameters<RegisterUpdates>[0];
    const apply = vi.fn(async () => {});
    const reload = vi.fn();
    const updates = createAppUpdates({
      register: (options) => {
        callbacks = options;
        return apply;
      },
      reload,
      lifecycle: {
        visible: () => true,
        online: () => true,
        subscribe: () => () => {},
      },
    });
    updatesControllers.push(updates);
    updates.start();
    render(<App appearance={controller()} updates={updates} />);
    await act(async () => {});
    connect(sockets[0], room(3, game));
    act(() => callbacks.onNeedRefresh());
    choose("blue", "dark", "Reduce");
    expect(apply).not.toHaveBeenCalled();
    expect(reload).not.toHaveBeenCalled();
    act(() => button(cardLabel(game.hand[0])).click());
    click("Play");
    const mutation = sockets[0].sent[1];
    choose("purple", "light", "Allow");
    expect(button("Reload to update").disabled).toBe(true);
    click("Reload to update");
    expect(apply).not.toHaveBeenCalled();
    expect(reload).not.toHaveBeenCalled();
    act(() => sockets[0].receive(result(mutation.command_id, "rejected")));
    expect(button("Reload to update").disabled).toBe(false);
    choose("orange", "dark", "System");
    expect(apply).not.toHaveBeenCalled();
    click("Reload to update");
    expect(apply).toHaveBeenCalledExactlyOnceWith(false);
    expect(reload).not.toHaveBeenCalled();
    act(() => callbacks.onNeedReload());
    await act(async () => {});
    expect(reload).toHaveBeenCalledTimes(1);
    expect(sockets).toHaveLength(1);
    expect(sockets[0].sent).toHaveLength(2);
    expect(window.localStorage.getItem(SessionStorageKey)).toBe(
      JSON.stringify(session),
    );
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
  placements: [],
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
    version: 3,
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
    socket.receive({
      ...result(socket.sent[0].command_id),
      room_code: state.room_code,
      room_revision: state.room_revision,
      game_id: state.game?.game_id ?? null,
      game_revision: state.game?.game_revision ?? null,
    });
    socket.receive({ version: 3, type: "state_snapshot", state });
  });
}
