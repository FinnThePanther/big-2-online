// @vitest-environment jsdom
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import AppShell from "../../frontend/src/app/AppShell";
import RoomScreen from "../../frontend/src/app/RoomScreen";
import { createGameClient } from "../../frontend/src/net/client";
import type { WebSocketLike } from "../../frontend/src/net/client";
import type { Member, RoomState } from "../../frontend/src/protocol/types";
import {
  createTelegramAdapter,
  type TelegramEventName,
  type TelegramWebApp,
} from "../../frontend/src/telegram/adapter";
import fixtures from "../protocol/fixtures.json";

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

function makeMembers(count: number): Member[] {
  return ["Ada", "Bob", "Cy", "Dee"].slice(0, count).map((name, i) => ({
    player_id: `player-${i}`,
    display_name: name,
    ready: false,
    connected: true,
    kind: "human",
    difficulty: null,
    stand_in: false,
  }));
}

function makeLobby(memberCount = 2): RoomState {
  return {
    room_code: "ABCDEF",
    host_id: "player-0",
    self_player_id: "player-0",
    members: makeMembers(memberCount),
    rules: { allow_triplets: false },
    started: false,
    room_revision: 3,
    game: null,
  };
}

interface FakeTelegramControls {
  webApp: TelegramWebApp;
  shareCalls: string[];
  openLinkCalls: string[];
  emit: (event: TelegramEventName, payload?: unknown) => void;
}

function makeFakeTelegram(
  options: {
    version?: string;
    onShare?: (
      id: string,
      cb: ((sent?: boolean) => void) | undefined,
      emit: (event: TelegramEventName, payload?: unknown) => void,
    ) => void;
    omitOpenTelegramLink?: boolean;
  } = {},
): FakeTelegramControls {
  const shareCalls: string[] = [];
  const openLinkCalls: string[] = [];
  const listeners: Record<TelegramEventName, Set<(event?: unknown) => void>> = {
    activated: new Set(),
    deactivated: new Set(),
    shareMessageSent: new Set(),
    shareMessageFailed: new Set(),
  };
  const emit = (event: TelegramEventName, payload?: unknown) => {
    for (const fn of [...listeners[event]]) fn(payload);
  };
  const version = options.version ?? "8.0";
  const webApp: TelegramWebApp = {
    initData: fixtures.telegram_requests.telegram_prepare_invite.init_data,
    isActive: true,
    isVersionAtLeast: (min) => {
      const a = version.split(".").map(Number);
      const b = min.split(".").map(Number);
      for (let i = 0; i < Math.max(a.length, b.length); i++) {
        if ((a[i] ?? 0) !== (b[i] ?? 0)) return (a[i] ?? 0) > (b[i] ?? 0);
      }
      return true;
    },
    onEvent: (event, fn) => listeners[event].add(fn),
    offEvent: (event, fn) => listeners[event].delete(fn),
    shareMessage: (id, cb) => {
      shareCalls.push(id);
      options.onShare?.(id, cb, emit);
    },
    ...(options.omitOpenTelegramLink
      ? {}
      : {
          openTelegramLink: (url: string) => {
            openLinkCalls.push(url);
          },
        }),
  };
  return { webApp, shareCalls, openLinkCalls, emit };
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const clipboardDescriptor = Object.getOwnPropertyDescriptor(
  navigator,
  "clipboard",
);
const stubClipboard = (clipboard: unknown) =>
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: clipboard,
  });

function mountTelegramLobby(
  tg: FakeTelegramControls,
  options: { memberCount?: number } = {},
) {
  const adapter = createTelegramAdapter({ webApp: tg.webApp });
  render(
    <AppShell status="" telegram={adapter}>
      <RoomScreen
        session={session}
        onMembershipEnded={vi.fn()}
        onStartOver={vi.fn()}
        telegram={adapter}
      />
    </AppShell>,
  );
  const socket = sockets[sockets.length - 1] as FakeSocket;
  const deliver = (frame: Record<string, unknown>) =>
    act(() =>
      socket.onmessage?.({ data: JSON.stringify({ version: 3, ...frame }) }),
    );
  act(() => {
    socket.onopen?.({});
  });
  deliver({
    type: "command_result",
    command_id: socket.sent[0].command_id,
    status: "accepted",
    error: null,
    room_code: "ABCDEF",
    room_revision: 4,
    game_id: null,
    game_revision: null,
  });
  deliver({
    type: "state_snapshot",
    state: makeLobby(options.memberCount ?? 2),
  });
  return { socket, deliver };
}

beforeEach(() => {
  sockets.length = 0;
});

afterEach(() => {
  vi.unstubAllGlobals();
  if (clipboardDescriptor !== undefined) {
    Object.defineProperty(navigator, "clipboard", clipboardDescriptor);
  } else {
    Reflect.deleteProperty(navigator, "clipboard");
  }
  vi.mocked(createGameClient).mockClear();
});

describe("Telegram lobby native invite cards", () => {
  it("omits raw Share link input, prepares and shares an invite card, and handles sent vs cancelled", async () => {
    let resolvePrepare!: (res: Response) => void;
    const calls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request, init?: RequestInit) => {
        const path = String(url);
        calls.push(path);
        if (path === "/api/config") {
          return Promise.resolve(
            json({
              telegram: {
                bot_username: "Big2TableBot",
                app_short_name: "big2",
              },
            }),
          );
        }
        if (path === "/api/telegram/rooms/invite") {
          const body = JSON.parse(String(init?.body)) as { command_id: string };
          return new Promise<Response>((resolve) => {
            resolvePrepare = (res) => resolve(res);
            void body;
          });
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    let nextOutcome: "sent" | "cancelled" = "sent";
    const tg = makeFakeTelegram({
      onShare: (_id, cb, emit) => {
        if (nextOutcome === "sent") {
          cb?.(true);
        } else {
          emit("shareMessageFailed", { error: "USER_DECLINED" });
          cb?.(false);
        }
      },
    });
    mountTelegramLobby(tg);

    expect(screen.queryByLabelText("Share link")).toBeNull();
    const inviteBtn = screen.getByRole("button", {
      name: "Invite friends",
    }) as HTMLButtonElement;
    screen.getByRole("button", { name: "Copy link" });

    // Tap Invite friends -> disabled while preparing with status text.
    const clickPromise = userEvent.click(inviteBtn);
    await waitFor(() => {
      expect(inviteBtn.disabled).toBe(true);
      expect(screen.getByText("Preparing invite…")).toBeTruthy();
    });

    const inviteCall = vi
      .mocked(globalThis.fetch)
      .mock.calls.find(([url]) => String(url) === "/api/telegram/rooms/invite");
    const cmdId = (
      JSON.parse(String(inviteCall![1]?.body)) as { command_id: string }
    ).command_id;

    act(() => {
      resolvePrepare(
        json({
          ...fixtures.telegram_responses.telegram_prepare_invite,
          command_id: cmdId,
        }),
      );
    });
    await clickPromise;

    await waitFor(() => {
      expect(tg.shareCalls).toEqual(["msg-prepared-1"]);
      expect(screen.getByText("Invite sent.")).toBeTruthy();
      expect(inviteBtn.disabled).toBe(false);
    });
    expect(tg.openLinkCalls).toEqual([]);

    // User cancelling the native picker returns quietly to idle without fallback.
    nextOutcome = "cancelled";
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request, init?: RequestInit) => {
        if (String(url) === "/api/telegram/rooms/invite") {
          const body = JSON.parse(String(init?.body)) as { command_id: string };
          return Promise.resolve(
            json({
              ...fixtures.telegram_responses.telegram_prepare_invite,
              command_id: body.command_id,
              prepared_message_id: "msg-prepared-2",
            }),
          );
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    await userEvent.click(inviteBtn);
    await waitFor(() => {
      expect(tg.shareCalls).toEqual(["msg-prepared-1", "msg-prepared-2"]);
      expect(inviteBtn.disabled).toBe(false);
    });
    expect(tg.openLinkCalls).toEqual([]);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByText("Invite sent.")).toBeNull();
    expect(calls).toContain("/api/config");
  });

  it("skips backend prepare and opens t.me/share/url fallback directly on clients older than 8.0", async () => {
    const fetchSpy = vi.fn((url: string | URL | Request) => {
      if (String(url) === "/api/config") {
        return Promise.resolve(
          json({
            telegram: { bot_username: "Big2TableBot", app_short_name: "big2" },
          }),
        );
      }
      return Promise.resolve(json({}, 500));
    });
    vi.stubGlobal("fetch", fetchSpy);

    const tg = makeFakeTelegram({ version: "7.10" });
    mountTelegramLobby(tg);

    await waitFor(() => {
      expect(fetchSpy).toHaveBeenCalledWith("/api/config", expect.anything());
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Invite friends" }),
    );

    expect(
      fetchSpy.mock.calls.some(
        ([url]) => String(url) === "/api/telegram/rooms/invite",
      ),
    ).toBe(false);
    expect(tg.openLinkCalls).toHaveLength(1);
    const shareUrl = new URL(tg.openLinkCalls[0]);
    expect(shareUrl.origin + shareUrl.pathname).toBe("https://t.me/share/url");
    expect(shareUrl.searchParams.get("url")).toBe(
      "https://t.me/Big2TableBot/big2?startapp=room_ABCDEF",
    );
  });

  it("falls back to openTelegramLink on prepare 503 or non-decline shareMessage failure, using web URL if /api/config is null", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request, init?: RequestInit) => {
        if (String(url) === "/api/config") {
          return Promise.resolve(json({ telegram: null }));
        }
        if (String(url) === "/api/telegram/rooms/invite") {
          const body = JSON.parse(String(init?.body)) as { command_id: string };
          return Promise.resolve(
            json(
              {
                ...fixtures.events.telegram_unavailable,
                command_id: body.command_id,
              },
              503,
            ),
          );
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    const tg = makeFakeTelegram({
      onShare: (_id, cb, emit) => {
        emit("shareMessageFailed", { error: "MESSAGE_EXPIRED" });
        cb?.(false);
      },
    });
    mountTelegramLobby(tg);

    await userEvent.click(
      screen.getByRole("button", { name: "Invite friends" }),
    );
    await waitFor(() => {
      expect(tg.openLinkCalls).toHaveLength(1);
    });
    const fallbackFrom503 = new URL(tg.openLinkCalls[0]);
    expect(fallbackFrom503.searchParams.get("url")).toBe(
      `${window.location.origin}/?room=ABCDEF`,
    );

    // Now return 200 prepare, but shareMessage emits MESSAGE_EXPIRED -> fallback runs.
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request, init?: RequestInit) => {
        if (String(url) === "/api/telegram/rooms/invite") {
          const body = JSON.parse(String(init?.body)) as { command_id: string };
          return Promise.resolve(
            json({
              ...fixtures.telegram_responses.telegram_prepare_invite,
              command_id: body.command_id,
            }),
          );
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    await userEvent.click(
      screen.getByRole("button", { name: "Invite friends" }),
    );
    await waitFor(() => {
      expect(tg.shareCalls).toEqual(["msg-prepared-1"]);
      expect(tg.openLinkCalls).toHaveLength(2);
    });
  });

  it.each([
    ["room_started", "The game has already started."],
    ["room_full", "The room is full."],
  ])(
    "shows inline alert without fallback on 409 %s",
    async (errorCode, expectedMessage) => {
      vi.stubGlobal(
        "fetch",
        vi.fn((url: string | URL | Request, init?: RequestInit) => {
          if (String(url) === "/api/config") {
            return Promise.resolve(
              json({
                telegram: {
                  bot_username: "Big2TableBot",
                  app_short_name: "big2",
                },
              }),
            );
          }
          if (String(url) === "/api/telegram/rooms/invite") {
            const body = JSON.parse(String(init?.body)) as {
              command_id: string;
            };
            return Promise.resolve(
              json(
                {
                  ...fixtures.events.registration_rejected,
                  command_id: body.command_id,
                  error: {
                    code: errorCode,
                    message: errorCode,
                    reason: null,
                  },
                },
                409,
              ),
            );
          }
          return Promise.resolve(json({}, 404));
        }),
      );

      const tg = makeFakeTelegram();
      mountTelegramLobby(tg);

      await userEvent.click(
        screen.getByRole("button", { name: "Invite friends" }),
      );
      expect(await screen.findByText(expectedMessage)).toBeTruthy();
      expect(tg.openLinkCalls).toEqual([]);
    },
  );

  it("shows an alert when fallback sharing is unavailable on older clients", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request) => {
        if (String(url) === "/api/config") {
          return Promise.resolve(
            json({
              telegram: {
                bot_username: "Big2TableBot",
                app_short_name: "big2",
              },
            }),
          );
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    const brokenTg = makeFakeTelegram({
      version: "7.10",
      omitOpenTelegramLink: true,
    });
    mountTelegramLobby(brokenTg);

    await userEvent.click(
      screen.getByRole("button", { name: "Invite friends" }),
    );
    expect(
      await screen.findByText(
        "Couldn't open Telegram share. Use Copy link instead.",
      ),
    ).toBeTruthy();
  });

  it("disables Invite friends when full (4/4) or disconnected, and copies Direct Link with room-code fallback", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string | URL | Request) => {
        if (String(url) === "/api/config") {
          return Promise.resolve(
            json({
              telegram: {
                bot_username: "Big2TableBot",
                app_short_name: "big2",
              },
            }),
          );
        }
        return Promise.resolve(json({}, 404));
      }),
    );

    const writeText = vi
      .fn<(text: string) => Promise<void>>()
      .mockResolvedValue(undefined);
    stubClipboard({ writeText });

    const tg = makeFakeTelegram();
    const { socket, deliver } = mountTelegramLobby(tg, { memberCount: 4 });

    const inviteBtn = screen.getByRole("button", {
      name: "Invite friends",
    }) as HTMLButtonElement;
    expect(inviteBtn.disabled).toBe(true);

    // Wait for /api/config, then copy Direct Link.
    await waitFor(() => {
      expect(globalThis.fetch).toHaveBeenCalledWith(
        "/api/config",
        expect.anything(),
      );
    });
    await userEvent.click(screen.getByRole("button", { name: "Copy link" }));
    expect(writeText).toHaveBeenCalledExactlyOnceWith(
      "https://t.me/Big2TableBot/big2?startapp=room_ABCDEF",
    );
    expect(screen.getByText("Link copied.")).toBeTruthy();

    // Clipboard failure shows room code status fallback.
    stubClipboard({ writeText: () => Promise.reject(new Error("denied")) });
    await userEvent.click(screen.getByRole("button", { name: "Copy link" }));
    expect(
      screen.getByText("Couldn't copy link. Share room code ABCDEF."),
    ).toBeTruthy();

    // Drop to 2 members -> enabled while connected, disabled when disconnected.
    deliver({ type: "room_updated", state: makeLobby(2) });
    expect(inviteBtn.disabled).toBe(false);

    act(() => {
      socket.onclose?.({ code: 1006 });
    });
    expect(inviteBtn.disabled).toBe(true);
  });
});
