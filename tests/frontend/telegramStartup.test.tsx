// @vitest-environment jsdom
import { StrictMode } from "react";
import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../../frontend/src/app/App";
import { ConsumedStartParamStorageKey } from "../../frontend/src/app/flow";
import type { WebSocketLike } from "../../frontend/src/net/client";
import {
  ErrRoomFull,
  ErrRoomNotFound,
  ErrRoomStarted,
  ErrUnsupportedVersion,
} from "../../frontend/src/protocol/types";
import {
  SessionStorageKey,
  type StoredSession,
} from "../../frontend/src/session/session";
import {
  createTelegramAdapter,
  type TelegramAdapter,
} from "../../frontend/src/telegram/adapter";
import fixtures from "../protocol/fixtures.json";

const SampleInitData = fixtures.telegram_requests.telegram_session.init_data;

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
  close() {}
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

interface Call {
  url: string;
  body?: Record<string, unknown>;
}

const json = (body: unknown, status: number) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function stubFetch(
  handler: (call: Call) => Promise<Response> | Response,
): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const call: Call = { url: String(url) };
      if (init?.body !== undefined) {
        call.body = JSON.parse(String(init.body)) as Record<string, unknown>;
      }
      calls.push(call);
      if (call.url === "/api/health") {
        return json({ status: "ok" }, 200);
      }
      return handler(call);
    }),
  );
  return calls;
}

function makeTelegram(
  options: {
    startParam?: string;
    authDate?: number;
    initData?: string;
  } = {},
): TelegramAdapter {
  return createTelegramAdapter({
    webApp: {
      initData: options.initData ?? SampleInitData,
      initDataUnsafe: {
        start_param: options.startParam,
        auth_date: options.authDate ?? 1735689600,
      },
    },
  });
}

function readStoredSession(): StoredSession | null {
  return JSON.parse(
    window.localStorage.getItem(SessionStorageKey) ?? "null",
  ) as StoredSession | null;
}

function authenticate(socket: FakeSocket, roomCode = "ABCDEF") {
  act(() => {
    socket.open();
    const auth = socket.sent[0];
    socket.receive({
      ...fixtures.events.accepted_lobby,
      command_id: auth.command_id,
      room_code: roomCode,
    });
    socket.receive({
      ...fixtures.events.lobby,
      state: { ...fixtures.events.lobby.state, room_code: roomCode },
    });
  });
}

beforeEach(() => {
  sockets.length = 0;
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
  vi.stubGlobal("WebSocket", FakeSocket);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState(null, "", "/");
});

describe("Telegram startup loading, seat recovery, and EntryScreen (AC3, AC6)", () => {
  it("shows a startup loading panel without flashing EntryScreen, then recovers an active seat even when localStorage is empty", async () => {
    let resolveSession!: (response: Response) => void;
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return new Promise<Response>((resolve) => {
          resolveSession = resolve;
        });
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);

    expect(screen.getByText("Checking for an active game…")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Create room" })).toBeNull();
    expect(screen.queryByLabelText("Display name")).toBeNull();

    const sessionCall = calls.find((c) => c.url === "/api/telegram/session")!;
    expect(sessionCall.body).toEqual({
      version: 3,
      type: "telegram_session",
      command_id: expect.any(String),
      init_data: SampleInitData,
    });

    await act(async () => {
      resolveSession(
        json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: sessionCall.body!.command_id,
          },
          200,
        ),
      );
    });

    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
    expect(readStoredSession()).toEqual({
      session_token:
        fixtures.telegram_responses.telegram_session_active.session_token,
      room_code: "ABCDEF",
      player_id: "player-a",
    });
    expect(sockets).toHaveLength(1);
  });

  it("clears stale localStorage when no active seat exists and renders Telegram EntryScreen without Display name", async () => {
    window.localStorage.setItem(
      SessionStorageKey,
      JSON.stringify({
        session_token: "stale-token",
        room_code: "OLD123",
        player_id: "old-player",
      }),
    );
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      if (call.url === "/api/telegram/rooms/practice") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_create_practice_room,
            command_id: call.body!.command_id,
          },
          201,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);

    const createBtn = await screen.findByRole("button", {
      name: "Create room",
    });
    expect(createBtn).toBeTruthy();
    expect(screen.queryByLabelText("Display name")).toBeNull();
    expect(readStoredSession()).toBeNull();

    // Join without a room code validates the code field locally.
    await userEvent.click(screen.getByRole("button", { name: "Join room" }));
    expect(screen.getByRole("alert").textContent).toBe("Enter the room code.");

    // Play vs bots submits immediately to /api/telegram/rooms/practice without display_name.
    const practiceGroup = screen.getByRole("group", { name: "Practice" });
    await userEvent.click(
      within(practiceGroup).getByRole("button", { name: "Hard" }),
    );
    await userEvent.click(
      within(practiceGroup).getByRole("button", { name: "Play vs bots" }),
    );

    const practiceCall = calls.find(
      (c) => c.url === "/api/telegram/rooms/practice",
    )!;
    expect(practiceCall.body).toEqual({
      version: 3,
      type: "telegram_create_practice_room",
      command_id: expect.any(String),
      init_data: SampleInitData,
      difficulty: "hard",
    });
    expect(practiceCall.body).not.toHaveProperty("display_name");
    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
  });

  it("maps invalid_message on Telegram EntryScreen to a generic alert, never display-name copy", async () => {
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      return json(
        {
          ...fixtures.events.registration_rejected,
          command_id: call.body!.command_id,
          error: { code: "invalid_message", message: "bad", reason: null },
        },
        400,
      );
    });

    render(<App telegram={makeTelegram()} />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Create room" }),
    );

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Something went wrong. Try again.",
    );
  });

  it("deduplicates Telegram startup under StrictMode so only one token-rotating POST is sent", async () => {
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      return json({}, 500);
    });

    render(
      <StrictMode>
        <App telegram={makeTelegram()} />
      </StrictMode>,
    );

    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
    expect(calls.filter((c) => c.url === "/api/telegram/session")).toHaveLength(
      1,
    );
  });
});

describe("Telegram start_param auto-join, consumption, and reload dedup (AC1, AC3, AC7)", () => {
  it("auto-joins in one tap from start_param, cleans URL keeping hash, and skips consumed start_param on reload", async () => {
    window.history.replaceState(
      null,
      "",
      "/?tgWebAppStartParam=room_abc234&keep=1#tgWebAppData=signed",
    );

    let joinCalls = 0;
    let sessionCalls = 0;
    stubFetch((call) => {
      if (call.url === "/api/telegram/rooms/join") {
        joinCalls += 1;
        return json(
          {
            ...fixtures.telegram_responses.telegram_join_room,
            command_id: call.body!.command_id,
            room_code: "ABC234",
          },
          201,
        );
      }
      if (call.url === "/api/telegram/session") {
        sessionCalls += 1;
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
            room_code: "ABC234",
          },
          200,
        );
      }
      return json({}, 500);
    });

    const first = render(
      <App
        telegram={makeTelegram({
          startParam: "room_abc234",
          authDate: 1735689600,
        })}
      />,
    );
    expect(screen.getByText("Joining room ABC234…")).toBeTruthy();
    expect(await screen.findByText(/Connecting to room ABC234/)).toBeTruthy();
    expect(joinCalls).toBe(1);
    expect(sessionCalls).toBe(0);
    expect(window.location.search).toBe("?keep=1");
    expect(window.location.hash).toBe("#tgWebAppData=signed");
    expect(window.sessionStorage.getItem(ConsumedStartParamStorageKey)).toBe(
      "1735689600:room_abc234",
    );

    first.unmount();

    // Reload within the same WebView launch (same auth_date): skips consumed
    // start_param and restores via POST /api/telegram/session instead.
    const reload = render(
      <App
        telegram={makeTelegram({
          startParam: "room_abc234",
          authDate: 1735689600,
        })}
      />,
    );
    expect(await screen.findByText(/Connecting to room ABC234/)).toBeTruthy();
    expect(joinCalls).toBe(1);
    expect(sessionCalls).toBe(1);
    reload.unmount();

    // Fresh invite tap (new auth_date): runs auto-join again.
    render(
      <App
        telegram={makeTelegram({
          startParam: "room_abc234",
          authDate: 1735689999,
        })}
      />,
    );
    expect(await screen.findByText(/Connecting to room ABC234/)).toBeTruthy();
    expect(joinCalls).toBe(2);
  });

  it("handles startup failures with dedicated panels (Try again, Reload, and reopen guidance for 401)", async () => {
    let attempts = 0;
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        attempts += 1;
        if (attempts === 1) {
          return Promise.reject(new TypeError("offline"));
        }
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      return json({}, 500);
    });

    const first = render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText("Couldn't start session")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Create room" })).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(
      await screen.findByRole("button", { name: "Create room" }),
    ).toBeTruthy();
    first.unmount();

    // 401 invalid_telegram_auth: reopen guidance and no Try again loop.
    stubFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_auth_rejected,
          command_id: call.body!.command_id,
        },
        401,
      ),
    );
    const expired = render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText("Telegram session expired")).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toMatch(/reopen Big 2/i);
    expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
    expired.unmount();

    // 503 telegram_unavailable: Try again button shown.
    stubFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_unavailable,
          command_id: call.body!.command_id,
        },
        503,
      ),
    );
    const unavailable = render(<App telegram={makeTelegram()} />);
    expect(
      await screen.findByText("Telegram sign-in unavailable"),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Try again" })).toBeTruthy();
    unavailable.unmount();

    // 400 unsupported_version: Reload button shown.
    stubFetch((call) =>
      json(
        {
          ...fixtures.events.registration_rejected,
          command_id: call.body!.command_id,
          error: { code: ErrUnsupportedVersion, message: "old", reason: null },
        },
        400,
      ),
    );
    render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText("App update needed")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reload" })).toBeTruthy();
  });
});

describe("Telegram join-error panel and invalid start_param (AC4)", () => {
  it.each([
    [ErrRoomFull, 409, "That room already has four players."],
    [ErrRoomStarted, 409, "That game has already started."],
    [
      ErrRoomNotFound,
      404,
      "Room DEAD99 wasn't found. Check the code, or the room may have ended.",
    ],
  ])(
    "shows join-error panel for %s with one-tap Create room and Open entry screen",
    async (code, status, message) => {
      stubFetch((call) => {
        if (call.url === "/api/telegram/rooms/join") {
          return json(
            {
              ...fixtures.events.registration_rejected,
              command_id: call.body!.command_id,
              error: { code, message: "err", reason: null },
            },
            status,
          );
        }
        if (call.url === "/api/telegram/rooms") {
          return json(
            {
              ...fixtures.telegram_responses.telegram_create_room,
              command_id: call.body!.command_id,
              room_code: "NEW123",
            },
            201,
          );
        }
        return json({}, 500);
      });

      render(<App telegram={makeTelegram({ startParam: "room_DEAD99" })} />);

      expect(await screen.findByText("Couldn't join room DEAD99")).toBeTruthy();
      expect(screen.getByRole("alert").textContent).toBe(message);
      expect(
        screen.getByRole("button", { name: "Open entry screen" }),
      ).toBeTruthy();

      await userEvent.click(
        screen.getByRole("button", { name: "Create room" }),
      );
      expect(await screen.findByText(/Connecting to room NEW123/)).toBeTruthy();
    },
  );

  it("opens Telegram EntryScreen from join-error panel and routes 409 from join-error Create room to conflict", async () => {
    stubFetch((call) => {
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.events.registration_rejected,
            command_id: call.body!.command_id,
            error: { code: ErrRoomFull, message: "full", reason: null },
          },
          409,
        );
      }
      if (call.url === "/api/telegram/rooms") {
        return json(
          {
            ...fixtures.events.telegram_conflict,
            command_id: call.body!.command_id,
            room_code: "ACTIVE",
          },
          409,
        );
      }
      return json({}, 500);
    });

    const first = render(
      <App telegram={makeTelegram({ startParam: "room_FULL99" })} />,
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Open entry screen" }),
    );
    expect(screen.getByLabelText(/Room code/)).toBeTruthy();
    first.unmount();

    window.sessionStorage.clear();
    render(<App telegram={makeTelegram({ startParam: "room_FULL99" })} />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Create room" }),
    );
    expect(
      await screen.findByText(
        "You're in room ACTIVE. Create a new room instead?",
      ),
    ).toBeTruthy();
  });

  it("checks active session before showing invalid-invite alert on syntactically invalid start_param", async () => {
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
            room_code: "SEAT99",
          },
          200,
        );
      }
      return json({}, 500);
    });

    const withSeat = render(
      <App telegram={makeTelegram({ startParam: "not_a_room_code" })} />,
    );
    expect(await screen.findByText(/Connecting to room SEAT99/)).toBeTruthy();
    withSeat.unmount();

    window.sessionStorage.clear();
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram({ startParam: "not_a_room_code" })} />);
    expect((await screen.findByRole("alert")).textContent).toMatch(
      /invite link is invalid/i,
    );
    expect(screen.queryByLabelText("Display name")).toBeNull();
  });
});

describe("Telegram room-conflict resolution (AC5)", () => {
  it("restores room A via POST /api/telegram/session on Back to A and handles ended room A", async () => {
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.events.telegram_conflict,
            command_id: call.body!.command_id,
            room_code: "ROOMAA",
            game_id: null,
          },
          409,
        );
      }
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
            room_code: "ROOMAA",
          },
          200,
        );
      }
      return json({}, 500);
    });

    const first = render(
      <App
        telegram={makeTelegram({
          startParam: "room_ROOMBB",
          authDate: 1735689600,
        })}
      />,
    );
    expect(
      await screen.findByText(
        "You're in room ROOMAA. Join room ROOMBB instead?",
      ),
    ).toBeTruthy();
    // Lobby conflict does not show the mid-game bot-takeover warning.
    expect(screen.queryByText(/hands your seat to a bot/i)).toBeNull();
    // Start param stays unconsumed until the user resolves the conflict.
    expect(
      window.sessionStorage.getItem(ConsumedStartParamStorageKey),
    ).toBeNull();

    await userEvent.click(
      screen.getByRole("button", { name: "Back to ROOMAA" }),
    );
    expect(await screen.findByText(/Connecting to room ROOMAA/)).toBeTruthy();
    expect(calls.some((c) => c.url === "/api/telegram/session")).toBe(true);
    expect(window.sessionStorage.getItem(ConsumedStartParamStorageKey)).toBe(
      "1735689600:room_ROOMBB",
    );
    first.unmount();

    // If room A already ended when clicking Back to A, opens EntryScreen with a notice.
    window.sessionStorage.clear();
    stubFetch((call) => {
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.events.telegram_conflict,
            command_id: call.body!.command_id,
            room_code: "ROOMAA",
          },
          409,
        );
      }
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram({ startParam: "room_ROOMBB" })} />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Back to ROOMAA" }),
    );
    expect((await screen.findByRole("alert")).textContent).toBe(
      "Room ROOMAA is no longer active.",
    );
  });

  it("warns on in-game conflicts, calls leave (treating 404 as left) then joins B, and handles EntryScreen conflicts", async () => {
    let joinedOnce = false;
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/rooms/join") {
        if (!joinedOnce) {
          joinedOnce = true;
          return json(
            {
              ...fixtures.events.telegram_conflict,
              command_id: call.body!.command_id,
              room_code: "GAMEAA",
              game_id: "game-live-1",
              game_revision: 4,
            },
            409,
          );
        }
        return json(
          {
            ...fixtures.telegram_responses.telegram_join_room,
            command_id: call.body!.command_id,
            room_code: "ROOMBB",
          },
          201,
        );
      }
      if (call.url === "/api/telegram/session/leave") {
        return json(
          {
            ...fixtures.events.registration_rejected,
            command_id: call.body!.command_id,
            error: {
              code: ErrRoomNotFound,
              message: "already gone",
              reason: null,
            },
          },
          404,
        );
      }
      return json({}, 500);
    });

    const first = render(
      <App telegram={makeTelegram({ startParam: "room_ROOMBB" })} />,
    );
    expect(
      await screen.findByText(
        "You're in room GAMEAA. Join room ROOMBB instead?",
      ),
    ).toBeTruthy();
    expect(
      screen.getByText(/hands your seat to a bot permanently/i),
    ).toBeTruthy();

    await userEvent.click(
      screen.getByRole("button", { name: "Leave GAMEAA & Join ROOMBB" }),
    );
    expect(await screen.findByText(/Connecting to room ROOMBB/)).toBeTruthy();
    expect(
      calls.filter((c) => c.url === "/api/telegram/session/leave"),
    ).toHaveLength(1);
    first.unmount();

    // EntryScreen Create room hitting 409 already_in_room opens conflict and switches cleanly.
    window.sessionStorage.clear();
    let createCalls = 0;
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_empty,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      if (call.url === "/api/telegram/rooms") {
        createCalls += 1;
        if (createCalls === 1) {
          return json(
            {
              ...fixtures.events.telegram_conflict,
              command_id: call.body!.command_id,
              room_code: "OLD999",
            },
            409,
          );
        }
        return json(
          {
            ...fixtures.telegram_responses.telegram_create_room,
            command_id: call.body!.command_id,
            room_code: "FRESH1",
          },
          201,
        );
      }
      if (call.url === "/api/telegram/session/leave") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_leave_room,
            command_id: call.body!.command_id,
            room_code: "OLD999",
          },
          200,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Create room" }),
    );
    expect(
      await screen.findByText(
        "You're in room OLD999. Create a new room instead?",
      ),
    ).toBeTruthy();
    await userEvent.click(
      screen.getByRole("button", { name: "Leave OLD999 & Create room" }),
    );
    expect(await screen.findByText(/Connecting to room FRESH1/)).toBeTruthy();
  });
});

describe("RoomScreen Telegram 4001 token refresh and Start over (AC7)", () => {
  it("refreshes the rotated session_token on Use here after 4001 and reconnects with the new token", async () => {
    const rotatedToken = "ROTATED-TOKEN-NEW-DEVICE-TAKEOVER-1234567890";
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_join_room,
            command_id: call.body!.command_id,
            room_code: "ABCDEF",
            session_token: rotatedToken,
            player_id: "player-a",
          },
          200,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
    await act(async () => {});
    authenticate(sockets[0], "ABCDEF");

    act(() => {
      sockets[0].serverClose(4001);
    });
    expect(screen.getByText("Opened in another tab or device")).toBeTruthy();

    await userEvent.click(screen.getByRole("button", { name: "Use here" }));

    await screen.findByText(/Connecting to room ABCDEF/);
    expect(
      calls.find((c) => c.url === "/api/telegram/rooms/join")?.body,
    ).toEqual(
      expect.objectContaining({
        type: "telegram_join_room",
        room_code: "ABCDEF",
      }),
    );
    expect(readStoredSession()?.session_token).toBe(rotatedToken);
    expect(sockets).toHaveLength(2);
    act(() => {
      sockets[1].open();
    });
    expect(sockets[1].sent[0]).toEqual(
      expect.objectContaining({
        type: "authenticate",
        session_token: rotatedToken,
      }),
    );
  });

  it("clears storage and shows unavailable when Use here sees room ended, and Start over returns to entry without network calls", async () => {
    const calls = stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.events.registration_rejected,
            command_id: call.body!.command_id,
            error: { code: ErrRoomNotFound, message: "ended", reason: null },
          },
          404,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
    await act(async () => {});
    authenticate(sockets[0], "ABCDEF");

    act(() => {
      sockets[0].serverClose(4001);
    });
    await userEvent.click(screen.getByRole("button", { name: "Use here" }));

    expect(
      await screen.findByText("This game is no longer available"),
    ).toBeTruthy();
    expect(readStoredSession()).toBeNull();

    const callsBeforeStartOver = calls.length;
    await userEvent.click(screen.getByRole("button", { name: "Start over" }));
    expect(screen.getByRole("button", { name: "Create room" })).toBeTruthy();
    expect(screen.queryByLabelText("Display name")).toBeNull();
    expect(calls).toHaveLength(callsBeforeStartOver);
  });

  it("routes Use here after 4001 to the Telegram conflict panel when the player moved to another room", async () => {
    stubFetch((call) => {
      if (call.url === "/api/telegram/session") {
        return json(
          {
            ...fixtures.telegram_responses.telegram_session_active,
            command_id: call.body!.command_id,
          },
          200,
        );
      }
      if (call.url === "/api/telegram/rooms/join") {
        return json(
          {
            ...fixtures.events.telegram_conflict,
            command_id: call.body!.command_id,
            room_code: "ROOMBB",
          },
          409,
        );
      }
      return json({}, 500);
    });

    render(<App telegram={makeTelegram()} />);
    expect(await screen.findByText(/Connecting to room ABCDEF/)).toBeTruthy();
    await act(async () => {});
    authenticate(sockets[0], "ABCDEF");

    act(() => {
      sockets[0].serverClose(4001);
    });
    await userEvent.click(screen.getByRole("button", { name: "Use here" }));

    expect(
      await screen.findByText(
        "You're in room ROOMBB. Join room ABCDEF instead?",
      ),
    ).toBeTruthy();
  });
});

describe("Standalone web startup remains unchanged (AC1, AC6, AC8)", () => {
  it("mounts EntryScreen synchronously with Display name and makes zero /api/telegram/* calls outside Telegram", async () => {
    window.history.replaceState(null, "", "/?room=WEB123");
    const calls = stubFetch(() => json({}, 500));

    render(<App telegram={createTelegramAdapter({ webApp: null })} />);

    expect(screen.getByLabelText("Display name")).toBeTruthy();
    expect((screen.getByLabelText(/Room code/) as HTMLInputElement).value).toBe(
      "WEB123",
    );
    await screen.findByText("Backend: Connected");
    expect(calls.filter((c) => c.url.startsWith("/api/telegram"))).toEqual([]);
  });
});
