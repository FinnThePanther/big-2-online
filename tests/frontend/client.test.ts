import {
  classifyClose,
  createGameClient,
  defaultSocketUrl,
} from "../../frontend/src/net/client";
import type {
  OutgoingCommand,
  WebSocketLike,
} from "../../frontend/src/net/client";
import { createSessionStore } from "../../frontend/src/session/session";
import type { ServerEvent } from "../../frontend/src/protocol/types";
import fixtures from "../protocol/fixtures.json";
import { MemoryStorage } from "./fakeStorage";

const Token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA";
const Url = "wss://game.example/api/ws";
const UuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

const setReady: OutgoingCommand = {
  type: "set_ready",
  expected_room_revision: 2,
  ready: true,
};
const leaveRoom: OutgoingCommand = {
  type: "leave_room",
  expected_room_revision: 2,
};
const play: OutgoingCommand = {
  type: "play",
  game_id: "game-opaque-a",
  expected_game_revision: 1,
  cards: [{ rank: 1, suit: 1 }],
};

// Realistic server frames derived from the shared protocol fixtures.
function snapshot(revision: number, state: Record<string, unknown> = {}) {
  return {
    ...fixtures.events.lobby,
    state: {
      ...fixtures.events.lobby.state,
      room_revision: revision,
      ...state,
    },
  };
}
function accepted(commandId: string | null) {
  return { ...fixtures.events.accepted_lobby, command_id: commandId };
}
function rejected(commandId: string | null) {
  return { ...fixtures.events.rejected, command_id: commandId };
}

// Transport boundary fake: records frames and lets the test drive the socket.
class FakeSocket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: string[] = [];
  readonly closeCalls: Array<{ code?: number; reason?: string }> = [];

  send(data: string): void {
    this.sent.push(data);
  }
  close(code?: number, reason?: string): void {
    this.closeCalls.push({ code, reason });
  }
  open(): void {
    this.onopen?.({});
  }
  receive(data: unknown): void {
    this.onmessage?.({
      data: typeof data === "string" ? data : JSON.stringify(data),
    });
  }
  receiveRaw(data: unknown): void {
    this.onmessage?.({ data });
  }
  serverClose(code: number): void {
    this.onclose?.({ code });
  }
}

function setup(options: { onMembershipEnded?: () => void } = {}) {
  const sockets: FakeSocket[] = [];
  const problems: string[] = [];
  const membershipEnded = vi.fn();
  const createSocket = vi.fn((_url: string) => {
    const socket = new FakeSocket();
    sockets.push(socket);
    return socket;
  });
  const client = createGameClient({
    sessionToken: Token,
    url: Url,
    createSocket,
    onInvalidMessage: (problem) => problems.push(problem),
    onMembershipEnded: options.onMembershipEnded ?? membershipEnded,
  });
  const socket = () => sockets[0];
  const authId = (): string => JSON.parse(socket().sent[0]).command_id;
  const open = () => {
    client.connect();
    socket().open();
  };
  const ready = (revision = 5) => {
    open();
    socket().receive(accepted(authId()));
    socket().receive(snapshot(revision));
  };
  const sentFrame = (index: number) => JSON.parse(socket().sent[index]);
  return {
    client,
    sockets,
    problems,
    membershipEnded,
    createSocket,
    socket,
    authId,
    open,
    ready,
    sentFrame,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("connecting and authenticating", () => {
  it("starts idle, opens one socket on connect, and ignores a second connect", () => {
    const h = setup();
    const listener = vi.fn();
    h.client.subscribe(listener);

    expect(h.client.getSnapshot()).toEqual({
      status: "idle",
      room: null,
      close: null,
    });
    expect(h.createSocket).not.toHaveBeenCalled();

    h.client.connect();
    h.client.connect();

    expect(h.createSocket.mock.calls).toEqual([[Url]]);
    expect(h.client.getSnapshot().status).toBe("connecting");
    expect(h.socket().sent).toEqual([]);
    expect(listener.mock.calls).toEqual([[null]]);
  });

  it("sends exactly one authenticate frame with a fresh command id when the socket opens", () => {
    const h = setup();
    const listener = vi.fn();
    h.client.subscribe(listener);
    h.client.connect();

    h.socket().open();

    expect(h.client.getSnapshot().status).toBe("authenticating");
    expect(h.socket().sent).toHaveLength(1);
    expect(h.sentFrame(0)).toEqual({
      version: 1,
      type: "authenticate",
      command_id: expect.stringMatching(UuidPattern),
      session_token: Token,
    });
    expect(listener.mock.calls).toEqual([[null], [null]]);

    const second = setup();
    second.open();
    expect(second.authId()).not.toBe(h.authId());
  });

  // AC4: ready only after BOTH the correlated accepted result and a state event.
  it.each<[string, (authId: string) => unknown[], "authenticating" | "ready"]>([
    ["accepted result only", (id) => [accepted(id)], "authenticating"],
    ["state snapshot only", () => [snapshot(2)], "authenticating"],
    [
      "rejected authenticate result then state",
      (id) => [rejected(id), snapshot(2)],
      "authenticating",
    ],
    [
      "accepted result for another command then state",
      () => [accepted("other-id"), snapshot(2)],
      "authenticating",
    ],
    [
      "accepted result then state",
      (id) => [accepted(id), snapshot(2)],
      "ready",
    ],
    [
      "state then accepted result",
      (id) => [snapshot(2), accepted(id)],
      "ready",
    ],
    [
      "accepted result then a non-snapshot state event",
      (id) => [accepted(id), { ...fixtures.events.room_updated }],
      "ready",
    ],
  ])("after %s the status is %s", (_name, frames, expected) => {
    const h = setup();
    h.open();

    for (const frame of frames(h.authId())) {
      h.socket().receive(frame);
    }

    expect(h.client.getSnapshot().status).toBe(expected);
  });
});

describe("sending commands", () => {
  it("refuses and never queues commands before ready", () => {
    const h = setup();

    expect(h.client.send(setReady)).toBeNull(); // idle
    h.client.connect();
    expect(h.client.send(setReady)).toBeNull(); // connecting
    h.socket().open();
    expect(h.client.send(setReady)).toBeNull(); // authenticating
    h.socket().receive(accepted(h.authId()));
    expect(h.client.send(setReady)).toBeNull(); // result received, no state yet

    h.socket().receive(snapshot(2));

    expect(h.client.getSnapshot().status).toBe("ready");
    expect(h.socket().sent).toHaveLength(1); // authenticate only
  });

  it("sends a flat version-1 frame with a fresh id and returns that id when ready", () => {
    const h = setup();
    h.ready();

    const first = h.client.send(setReady);
    const second = h.client.send(play);

    expect(first).toMatch(UuidPattern);
    expect(second).toMatch(UuidPattern);
    expect(first).not.toBe(second);
    expect(first).not.toBe(h.authId());
    expect(h.socket().sent).toHaveLength(3);
    expect(h.sentFrame(1)).toEqual({
      version: 1,
      command_id: first,
      ...setReady,
    });
    expect(h.sentFrame(2)).toEqual({ version: 1, command_id: second, ...play });
  });
});

describe("incoming frame checks", () => {
  const marker = `${Token} PAYLOAD-MARKER`;
  const valid = snapshot(7);

  it.each<[string, unknown]>([
    [
      "a non-string value that coerces to valid JSON",
      new String(JSON.stringify({ ...valid, marker })),
    ],
    ["unparsable text", `{not json ${marker}`],
    ["JSON null", "null"],
    [
      "an unsupported version",
      JSON.stringify({ ...valid, version: 2, marker }),
    ],
    ["a stringly version", JSON.stringify({ ...valid, version: "1", marker })],
    [
      "an unknown type",
      JSON.stringify({ version: 1, type: "session_created", marker }),
    ],
    [
      "a command result with an unknown status",
      JSON.stringify({ ...accepted("x"), status: "pending", marker }),
    ],
    [
      "a state event with null state",
      JSON.stringify({ ...valid, type: "room_updated", state: null, marker }),
    ],
    [
      "a state event with a string state",
      JSON.stringify({ ...valid, type: "game_started", state: marker }),
    ],
  ])(
    "drops %s, reports it without the payload, and keeps working",
    (_name, data) => {
      const consoleCalls = (
        ["log", "info", "warn", "error", "debug"] as const
      ).map((method) => vi.spyOn(console, method).mockImplementation(() => {}));
      const h = setup();
      h.ready();
      const listener = vi.fn();
      h.client.subscribe(listener);
      const before = h.client.getSnapshot();

      h.socket().receiveRaw(data);

      expect(h.problems).toHaveLength(1);
      expect(h.problems[0]).toEqual(expect.any(String));
      expect(h.problems[0]).not.toBe("");
      expect(h.problems[0]).not.toContain("PAYLOAD-MARKER");
      expect(h.problems[0]).not.toContain(Token);
      expect(
        JSON.stringify(consoleCalls.map((spy) => spy.mock.calls)),
      ).not.toContain("PAYLOAD-MARKER");
      expect(listener).not.toHaveBeenCalled();
      expect(h.client.getSnapshot()).toBe(before);
      expect(h.socket().closeCalls).toEqual([]);

      h.socket().receive(snapshot(9));
      expect(h.client.getSnapshot().room?.room_revision).toBe(9);
    },
  );

  it("never exposes the session token in the url, frames other than authenticate, or console output", () => {
    const consoleCalls = (
      ["log", "info", "warn", "error", "debug"] as const
    ).map((method) => vi.spyOn(console, method).mockImplementation(() => {}));
    const h = setup();
    h.ready();
    h.client.send(setReady);
    h.socket().receive("garbage");
    h.socket().serverClose(4003);

    expect(h.createSocket.mock.calls[0][0]).not.toContain(Token);
    expect(h.socket().sent.slice(1).join("")).not.toContain(Token);
    expect(
      JSON.stringify(consoleCalls.map((spy) => spy.mock.calls)),
    ).not.toContain(Token);
  });
});

describe("revision-ordered state and notification", () => {
  it("applies equal or higher revisions, ignores lower ones, and never changes room from results", () => {
    const h = setup();
    h.ready(5);
    const roomAtNotification: Array<number | undefined> = [];
    const events: Array<ServerEvent | null> = [];
    h.client.subscribe((event) => {
      events.push(event);
      roomAtNotification.push(h.client.getSnapshot().room?.room_revision);
    });
    const room = () => h.client.getSnapshot().room;

    h.socket().receive(snapshot(4, { host_id: "stale-host" }));
    expect(room()).toMatchObject({ room_revision: 5, host_id: "player-a" });

    h.socket().receive({
      ...snapshot(5, { host_id: "player-b" }),
      unexpected_extra: true,
    });
    expect(room()).toMatchObject({ room_revision: 5, host_id: "player-b" });

    h.socket().receive(snapshot(6));
    expect(room()?.room_revision).toBe(6);

    h.socket().receive({ ...accepted("c-1"), room_revision: 99 });
    expect(room()?.room_revision).toBe(6);

    // Every accepted frame, including the ignored stale one, is delivered once,
    // and state is already updated when subscribers are told.
    expect(events.map((event) => event?.type)).toEqual([
      "state_snapshot",
      "state_snapshot",
      "state_snapshot",
      "command_result",
    ]);
    expect(events[0]).toMatchObject({ state: { room_revision: 4 } });
    expect(roomAtNotification).toEqual([5, 5, 6, 6]);
  });

  it("gives useSyncExternalStore a stable snapshot until something changes, and honours unsubscribe", () => {
    const h = setup();
    const first = vi.fn();
    const second = vi.fn();
    const unsubscribeFirst = h.client.subscribe(first);
    h.client.subscribe(second);

    const idle = h.client.getSnapshot();
    expect(h.client.getSnapshot()).toBe(idle);

    h.open();
    const authenticating = h.client.getSnapshot();
    expect(authenticating).not.toBe(idle);
    expect(h.client.getSnapshot()).toBe(authenticating);

    unsubscribeFirst();
    first.mockClear();
    second.mockClear();
    h.socket().receive(accepted(h.authId()));
    h.socket().receive(snapshot(2));

    expect(first).not.toHaveBeenCalled();
    expect(second.mock.calls.filter(([event]) => event !== null)).toHaveLength(
      2,
    );
    expect(h.client.getSnapshot()).not.toBe(authenticating);
    expect(h.client.getSnapshot().room?.room_revision).toBe(2);
  });
});

describe("closing", () => {
  it.each<[string, "authenticating" | "ready", number, string, boolean]>([
    ["auth rejected", "authenticating", 4003, "session_rejected", false],
    ["server shutdown", "ready", 1001, "server_shutdown", true],
    ["abnormal loss", "ready", 1006, "lost", true],
  ])(
    "enters the terminal closed state after %s without reconnecting or ending membership",
    (_name, stage, code, reason, retryable) => {
      const h = setup();
      const listener = vi.fn();
      if (stage === "ready") {
        h.ready();
      } else {
        h.open();
        h.socket().receive(rejected(h.authId()));
      }
      h.client.subscribe(listener);

      h.socket().serverClose(code);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "closed",
        close: { code, reason, retryable },
      });
      expect(listener).toHaveBeenCalledWith(null);
      expect(h.client.send(setReady)).toBeNull();
      expect(h.socket().sent).toHaveLength(1);
      h.client.connect();
      expect(h.createSocket).toHaveBeenCalledTimes(1);
      expect(h.membershipEnded).not.toHaveBeenCalled();
    },
  );

  it.each([1000, 1006])(
    "closes its own socket with 1000 and reports client_closed (close event %i) without ending membership",
    (firedCode) => {
      const h = setup();
      h.ready();

      h.client.close();

      expect(h.socket().closeCalls[0]?.code).toBe(1000);
      // Refused immediately, before the close event arrives.
      expect(h.client.send(setReady)).toBeNull();
      expect(h.socket().sent).toHaveLength(1); // authenticate only

      h.socket().serverClose(firedCode);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "closed",
        close: { code: firedCode, reason: "client_closed", retryable: false },
      });
      expect(h.membershipEnded).not.toHaveBeenCalled();
    },
  );
});

describe("membership end", () => {
  it("fires once when this client's leave_room is accepted, even if replayed or followed by close 1000", () => {
    const h = setup();
    h.ready();
    const id = h.client.send(leaveRoom);

    h.socket().receive(accepted(id));
    h.socket().receive(accepted(id));
    h.socket().serverClose(1000);

    expect(h.membershipEnded).toHaveBeenCalledTimes(1);
    expect(h.client.getSnapshot().close).toEqual({
      code: 1000,
      reason: "left",
      retryable: false,
    });
  });

  it("fires once when the server closes the socket with 1000", () => {
    const h = setup();
    h.ready();

    h.socket().serverClose(1000);

    expect(h.membershipEnded).toHaveBeenCalledTimes(1);
  });

  it("does not fire for a rejected leave, an accepted unrelated command, or an unknown id", () => {
    const h = setup();
    h.ready(); // includes the accepted authenticate result
    const leave = h.client.send(leaveRoom);
    const other = h.client.send(setReady);

    h.socket().receive(rejected(leave));
    h.socket().receive(accepted(other));
    h.socket().receive(accepted("never-sent"));

    expect(h.membershipEnded).not.toHaveBeenCalled();
  });

  // AC9: cleared after accepted leave or 1000; kept for 4003 and other closes.
  it.each<[string, (h: ReturnType<typeof setup>) => void, boolean]>([
    [
      "an accepted leave_room",
      (h) => h.socket().receive(accepted(h.client.send(leaveRoom))),
      true,
    ],
    ["a server close with 1000", (h) => h.socket().serverClose(1000), true],
    ["a 4003 close", (h) => h.socket().serverClose(4003), false],
    ["a 1006 close", (h) => h.socket().serverClose(1006), false],
  ])(
    "wired to the session store, %s leaves the stored session cleared: %s",
    (_name, trigger, cleared) => {
      const storage = new MemoryStorage();
      const store = createSessionStore(() => storage);
      const stored = {
        session_token: Token,
        room_code: "ABCDEF",
        player_id: "player-a",
      };
      store.save(stored);
      const h = setup({ onMembershipEnded: () => store.clear() });
      h.ready(2);

      trigger(h);

      expect(store.load()).toEqual(cleared ? null : stored);
      expect(storage.length).toBe(cleared ? 0 : 1);
    },
  );
});

describe("classifyClose", () => {
  it.each([
    [1000, "left", false],
    [1001, "server_shutdown", true],
    [1003, "protocol_error", false],
    [1009, "protocol_error", false],
    [1013, "overflow", true],
    [4001, "replaced", false],
    [4002, "incompatible", false],
    [4003, "session_rejected", false],
    [1006, "lost", true],
    [1005, "lost", true],
    [1011, "lost", true],
    [4000, "lost", true],
  ])("maps close code %i to %s (retryable: %s)", (code, reason, retryable) => {
    expect(classifyClose(code)).toEqual({ reason, retryable });
  });
});

describe("defaultSocketUrl", () => {
  it.each([
    [{ protocol: "https:", host: "a.example" }, "wss://a.example/api/ws"],
    [
      { protocol: "http:", host: "127.0.0.1:5173" },
      "ws://127.0.0.1:5173/api/ws",
    ],
  ])("derives the same-origin socket url from %j", (location, expected) => {
    expect(defaultSocketUrl(location)).toBe(expected);
  });
});
