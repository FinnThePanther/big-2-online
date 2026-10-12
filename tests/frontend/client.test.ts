import {
  classifyClose,
  createGameClient,
  defaultSocketUrl,
} from "../../frontend/src/net/client";
import type {
  CloseReason,
  LifecycleTrigger,
  OutgoingCommand,
  PageLifecycle,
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
const pass: OutgoingCommand = {
  type: "pass",
  game_id: "game-opaque-a",
  expected_game_revision: 1,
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

// Page-lifecycle boundary fake: the test owns visibility and fires triggers.
function fakeLifecycle() {
  const listeners = new Set<(trigger: LifecycleTrigger) => void>();
  const page = { visible: true };
  const lifecycle: PageLifecycle = {
    visible: () => page.visible,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    lifecycle,
    page,
    fire: (trigger: LifecycleTrigger) => {
      for (const listener of [...listeners]) listener(trigger);
    },
    listenerCount: () => listeners.size,
  };
}

function setup(
  options: { onMembershipEnded?: () => void; random?: () => number } = {},
) {
  const sockets: FakeSocket[] = [];
  const problems: string[] = [];
  let pendingMutations = false;
  const membershipEnded = vi.fn();
  const lifecycle = fakeLifecycle();
  const createSocket = vi.fn((_url: string) => {
    const socket = new FakeSocket();
    sockets.push(socket);
    return socket;
  });
  const client = createGameClient({
    sessionToken: Token,
    url: Url,
    createSocket,
    lifecycle: lifecycle.lifecycle,
    // 0.5 makes the jitter factor exactly 1.
    random: options.random ?? (() => 0.5),
    onInvalidMessage: (problem) => problems.push(problem),
    onPendingMutationsChange: (pending: boolean) => {
      pendingMutations = pending;
    },
    onMembershipEnded: options.onMembershipEnded ?? membershipEnded,
  });
  const socket = () => sockets[0];
  const latest = () => sockets[sockets.length - 1];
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
  // Finishes the newest reconnect attempt like a healthy server would.
  const recover = (revision = 6) => {
    const attempt = latest();
    attempt.open();
    attempt.receive(accepted(JSON.parse(attempt.sent[0]).command_id));
    attempt.receive(snapshot(revision));
  };
  const sentFrame = (index: number) => JSON.parse(socket().sent[index]);
  return {
    client,
    sockets,
    problems,
    membershipEnded,
    pendingMutations: () => pendingMutations,
    createSocket,
    lifecycle,
    socket,
    latest,
    authId,
    open,
    ready,
    recover,
    sentFrame,
  };
}

// An attempt must not start before `delay` ms and must have started just
// after it. The 2 ms slack keeps fake-timer rounding out of the assertion.
function expectAttemptAfter(h: ReturnType<typeof setup>, delay: number) {
  const before = h.sockets.length;
  vi.advanceTimersByTime(delay - 2);
  expect(h.sockets).toHaveLength(before);
  vi.advanceTimersByTime(3);
  expect(h.sockets).toHaveLength(before + 1);
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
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
      version: 2,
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

  it("sends a flat version-2 frame with a fresh id and returns that id when ready", () => {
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
      version: 2,
      command_id: first,
      ...setReady,
    });
    expect(h.sentFrame(2)).toEqual({ version: 2, command_id: second, ...play });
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
      JSON.stringify({ ...valid, version: 1, marker }),
    ],
    ["a stringly version", JSON.stringify({ ...valid, version: "2", marker })],
    [
      "an unknown type",
      JSON.stringify({ version: 2, type: "session_created", marker }),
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
  // Before the first ready there is no session to recover: a close is final.
  it.each<[string, "opening" | "rejected", number, string, boolean]>([
    ["auth rejected", "rejected", 4003, "session_rejected", false],
    ["a lost connection while opening", "opening", 1006, "lost", true],
  ])(
    "enters the terminal closed state after %s before ever being ready, without reconnecting or ending membership",
    (_name, stage, code, reason, retryable) => {
      const h = setup();
      const listener = vi.fn();
      if (stage === "opening") {
        h.client.connect();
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
      vi.advanceTimersByTime(60_000);
      h.lifecycle.fire("visible");
      h.lifecycle.fire("online");
      h.client.connect();
      expect(h.createSocket).toHaveBeenCalledTimes(1);
      expect(h.socket().sent).toHaveLength(stage === "opening" ? 0 : 1);
      expect(h.membershipEnded).not.toHaveBeenCalled();
    },
  );

  it.each([1000, 1006])(
    "closes its own socket with 1000 and reports client_closed (close event %i) without ending membership",
    (firedCode) => {
      const h = setup();
      h.ready();

      h.client.send(setReady);
      expect(h.pendingMutations()).toBe(true);
      h.client.close();
      expect(h.pendingMutations()).toBe(false);

      expect(h.socket().closeCalls[0]?.code).toBe(1000);
      // Refused immediately, before the close event arrives.
      expect(h.client.send(setReady)).toBeNull();
      expect(h.socket().sent).toHaveLength(2); // authenticate and mutation

      h.socket().serverClose(firedCode);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "closed",
        close: { code: firedCode, reason: "client_closed", retryable: false },
      });
      expect(h.membershipEnded).not.toHaveBeenCalled();
    },
  );
});

describe("automatic reconnect", () => {
  const authIdOf = (socket: FakeSocket): string =>
    JSON.parse(socket.sent[0]).command_id;
  const sentIds = (socket: FakeSocket) =>
    socket.sent.map((raw) => JSON.parse(raw).command_id);

  it("keeps the room while reconnecting, authenticates the new socket with the stored token, and is ready only after the accepted result and a snapshot", () => {
    const h = setup();
    h.ready(5);
    const firstAuth = h.authId();
    const listener = vi.fn();
    h.client.subscribe(listener);

    h.socket().serverClose(1006);

    expect(h.client.getSnapshot()).toMatchObject({
      status: "reconnecting",
      close: null,
      room: { room_revision: 5 },
    });
    expect(listener).toHaveBeenCalledWith(null);
    expect(h.client.send(setReady)).toBeNull();
    expectAttemptAfter(h, 500);

    const next = h.latest();
    next.open();
    expect(h.client.getSnapshot().status).toBe("reconnecting");
    expect(next.sent).toHaveLength(1);
    expect(JSON.parse(next.sent[0])).toEqual({
      version: 2,
      type: "authenticate",
      command_id: expect.stringMatching(UuidPattern),
      session_token: Token,
    });
    expect(authIdOf(next)).not.toBe(firstAuth);

    next.receive(accepted(authIdOf(next)));
    expect(h.client.getSnapshot().status).toBe("reconnecting");
    expect(h.client.send(setReady)).toBeNull();

    next.receive(snapshot(6, { host_id: "player-b" }));
    expect(h.client.getSnapshot()).toMatchObject({
      status: "ready",
      close: null,
      room: { room_revision: 6, host_id: "player-b" },
    });
    // The same url every time: recovery never goes through registration.
    expect(h.createSocket.mock.calls).toEqual([[Url], [Url]]);
    expect(next.sent).toHaveLength(1);
  });

  it.each([1006, 1001, 1013])(
    "retries after close %i from a ready connection",
    (code) => {
      const h = setup();
      h.ready();

      h.socket().serverClose(code);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "reconnecting",
        close: null,
        room: { room_revision: 5 },
      });
      expectAttemptAfter(h, 500);
      expect(h.membershipEnded).not.toHaveBeenCalled();
    },
  );

  it.each<[number, CloseReason]>([
    [4001, "replaced"],
    [4002, "incompatible"],
    [1003, "protocol_error"],
    [1009, "protocol_error"],
    [1000, "left"],
  ])(
    "stops for good after close %i from a ready connection",
    (code, reason) => {
      const h = setup();
      h.ready();
      h.client.send(setReady);
      expect(h.pendingMutations()).toBe(true);

      h.socket().serverClose(code);
      expect(h.pendingMutations()).toBe(false);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "closed",
        close: { code, reason },
      });
      vi.advanceTimersByTime(60_000);
      h.lifecycle.fire("visible");
      h.lifecycle.fire("online");
      h.lifecycle.fire("pageshow");
      expect(h.sockets).toHaveLength(1);
      expect(h.lifecycle.listenerCount()).toBe(0);
      expect(h.membershipEnded).toHaveBeenCalledTimes(code === 1000 ? 1 : 0);
    },
  );

  it("retries the first 4003 once, and a second consecutive 4003 ends the session", () => {
    const h = setup();
    h.ready();

    h.socket().serverClose(4003);

    expect(h.client.getSnapshot()).toMatchObject({
      status: "reconnecting",
      close: null,
    });
    expectAttemptAfter(h, 500);
    h.latest().open();
    h.latest().receive(rejected(authIdOf(h.latest())));
    h.latest().serverClose(4003);

    expect(h.client.getSnapshot()).toMatchObject({
      status: "closed",
      close: { code: 4003, reason: "session_rejected", retryable: false },
    });
    vi.advanceTimersByTime(60_000);
    h.lifecycle.fire("visible");
    expect(h.sockets).toHaveLength(2);
    expect(h.lifecycle.listenerCount()).toBe(0);
    expect(h.membershipEnded).not.toHaveBeenCalled();
  });

  it("allows another single 4003 retry after an intervening recovery", () => {
    const h = setup();
    h.ready();
    h.socket().serverClose(4003);
    expectAttemptAfter(h, 500);
    h.recover();
    expect(h.client.getSnapshot().status).toBe("ready");

    h.latest().serverClose(4003);

    expect(h.client.getSnapshot().status).toBe("reconnecting");
    expectAttemptAfter(h, 500);
    expect(h.sockets).toHaveLength(3);
  });

  it("keeps retrying when a non-4003 loss separates two 4003 closes", () => {
    const h = setup();
    h.ready();
    h.socket().serverClose(4003);
    expectAttemptAfter(h, 500);
    h.latest().serverClose(1006);
    expectAttemptAfter(h, 1000);

    h.latest().serverClose(4003);

    expect(h.client.getSnapshot()).toMatchObject({
      status: "reconnecting",
      close: null,
    });
    vi.advanceTimersByTime(10_000);
    expect(h.sockets).toHaveLength(4);
  });

  it("waits 0.5s, 1s, 2s, 4s, 8s, then 10s between failed attempts, and starts over after a recovery", () => {
    const h = setup();
    h.ready();
    h.socket().serverClose(1006);

    for (const delay of [500, 1000, 2000, 4000, 8000, 10000, 10000, 10000]) {
      expectAttemptAfter(h, delay);
      // A refused connection is reported as a close, never an open.
      h.latest().serverClose(1006);
      expect(h.client.getSnapshot()).toMatchObject({
        status: "reconnecting",
        close: null,
      });
    }

    expectAttemptAfter(h, 10000);
    h.recover();
    expect(h.client.getSnapshot().status).toBe("ready");
    h.latest().serverClose(1006);
    expectAttemptAfter(h, 500);
  });

  // The factor is 0.8 + 0.4 * random, so the first wait spans 400 to 600 ms.
  it.each([
    [0, 400],
    [0.999, 600],
  ])(
    "scales the wait by a jitter factor from random %f, giving about %i ms",
    (random, expected) => {
      const h = setup({ random: () => random });
      h.ready();
      h.socket().serverClose(1006);

      vi.advanceTimersByTime(expected - 3);
      expect(h.sockets).toHaveLength(1);
      vi.advanceTimersByTime(5);
      expect(h.sockets).toHaveLength(2);
    },
  );

  it.each(["before the loss", "while the retry was waiting"])(
    "makes no attempt while the page is hidden (hidden %s) and attempts at once when it is visible again",
    (when) => {
      const h = setup();
      h.ready();
      if (when === "before the loss") h.lifecycle.page.visible = false;
      h.socket().serverClose(1006);
      if (when !== "before the loss") h.lifecycle.page.visible = false;

      vi.advanceTimersByTime(60_000);

      expect(h.sockets).toHaveLength(1);
      expect(h.client.getSnapshot().status).toBe("reconnecting");

      h.lifecycle.page.visible = true;
      h.lifecycle.fire("visible");

      expect(h.sockets).toHaveLength(2);
    },
  );

  it.each<LifecycleTrigger>(["online"])(
    "attempts at once on %s while waiting, resets the backoff, and ignores it while an attempt is in flight",
    (trigger) => {
      const h = setup();
      h.ready();
      h.socket().serverClose(1006);
      expectAttemptAfter(h, 500);
      h.latest().serverClose(1006); // the next wait would be 1000 ms

      h.lifecycle.fire(trigger);

      expect(h.sockets).toHaveLength(3);
      h.lifecycle.fire(trigger); // socket still opening
      h.latest().open();
      h.lifecycle.fire(trigger); // authenticating
      expect(h.sockets).toHaveLength(3);
      expect(h.latest().closeCalls).toEqual([]);

      h.latest().serverClose(1006);
      expectAttemptAfter(h, 500);
    },
  );

  it("re-sends unanswered commands unchanged and in order once the new session is ready, until each is answered", () => {
    const h = setup();
    h.ready();
    expect(h.pendingMutations()).toBe(false);
    h.client.send({ type: "sync_state" });
    expect(h.pendingMutations()).toBe(false);
    const answered = h.client.send(setReady)!;
    expect(h.pendingMutations()).toBe(true);
    const refused = h.client.send(pass)!;
    const pendingPlay = h.client.send(play)!;
    const pendingReady = h.client.send(setReady)!; // same body, own id
    const [, , , , playFrame, readyFrame] = h.socket().sent;
    h.socket().receive(accepted(answered));
    h.socket().receive(rejected(refused));
    h.socket().receive(accepted("unrelated-command"));
    h.socket().receive(snapshot(6));
    expect(h.pendingMutations()).toBe(true);

    h.socket().serverClose(1006);
    expect(h.pendingMutations()).toBe(true);

    expect(h.client.send(play)).toBeNull();
    expectAttemptAfter(h, 500);
    const second = h.latest();
    second.open();
    second.receive(accepted(authIdOf(second)));
    // Neither the open socket nor an accepted authenticate is enough.
    expect(second.sent).toHaveLength(1);
    second.receive(snapshot(6));
    expect(h.client.getSnapshot().status).toBe("ready");
    expect(h.pendingMutations()).toBe(true);
    expect(second.sent.slice(1)).toEqual([playFrame, readyFrame]);
    expect(sentIds(second).slice(1)).toEqual([pendingPlay, pendingReady]);

    // Still unanswered, so a second loss re-sends them again.
    second.serverClose(1006);
    expectAttemptAfter(h, 500);
    h.recover();
    expect(h.latest().sent.slice(1)).toEqual([playFrame, readyFrame]);

    h.latest().receive(accepted(pendingPlay));
    expect(h.pendingMutations()).toBe(true);
    h.latest().serverClose(1006);
    expectAttemptAfter(h, 500);
    h.recover();
    expect(h.latest().sent.slice(1)).toEqual([readyFrame]);
    h.latest().receive(rejected(pendingReady));
    expect(h.pendingMutations()).toBe(false);
  });

  it.each<LifecycleTrigger>(["visible"])(
    "on %s sends one sync_state probe and any incoming frame calls it off",
    (trigger) => {
      const h = setup();
      h.ready();

      h.lifecycle.fire(trigger);
      h.lifecycle.fire(trigger); // one is already outstanding

      expect(h.socket().sent).toHaveLength(2);
      expect(h.sentFrame(1)).toEqual({
        version: 2,
        type: "sync_state",
        command_id: expect.stringMatching(UuidPattern),
      });

      h.socket().receive(snapshot(5));
      vi.advanceTimersByTime(10_000);

      expect(h.client.getSnapshot().status).toBe("ready");
      expect(h.socket().closeCalls).toEqual([]);
      expect(h.sockets).toHaveLength(1);
      h.lifecycle.fire(trigger);
      expect(h.socket().sent).toHaveLength(3);
    },
  );

  it("abandons a socket that stays silent for 5s after a probe, reconnects at once, and recovers", () => {
    const h = setup();
    h.ready();
    h.lifecycle.fire("online");

    vi.advanceTimersByTime(4999);
    expect(h.sockets).toHaveLength(1);
    expect(h.socket().closeCalls).toEqual([]);
    vi.advanceTimersByTime(1);

    expect(h.socket().closeCalls).toHaveLength(1);
    expect(h.sockets).toHaveLength(2);
    expect(h.client.getSnapshot()).toMatchObject({
      status: "reconnecting",
      close: null,
      room: { room_revision: 5 },
    });
    h.recover();
    expect(h.client.getSnapshot().status).toBe("ready");
  });

  it("echoes the server heartbeat without notifying subscribers or changing the snapshot", () => {
    const payload = "7";
    const h = setup();
    h.ready();
    const before = h.client.getSnapshot();
    const listener = vi.fn();
    h.client.subscribe(listener);
    listener.mockClear();

    h.socket().receive({ ...fixtures.events.heartbeat, payload });

    expect(h.socket().sent).toHaveLength(2);
    expect(h.sentFrame(1)).toEqual({
      version: 2,
      type: "heartbeat",
      payload,
    });
    expect(listener).not.toHaveBeenCalled();
    expect(h.client.getSnapshot()).toBe(before);
  });

  it("probes after 30s without any frame while ready", () => {
    const h = setup();
    h.ready();

    vi.advanceTimersByTime(29_999);
    expect(h.socket().sent).toHaveLength(1);
    vi.advanceTimersByTime(1);

    expect(h.socket().sent).toHaveLength(2);
    expect(h.sentFrame(1)).toMatchObject({ type: "sync_state" });
  });

  it("restarts the 30s silence timer on every frame, heartbeats included", () => {
    const h = setup();
    h.ready();

    vi.advanceTimersByTime(29_000);
    h.socket().receive(fixtures.events.heartbeat);
    expect(h.socket().sent).toHaveLength(2); // authenticate and the echo
    vi.advanceTimersByTime(29_999);
    expect(h.socket().sent).toHaveLength(2);
    vi.advanceTimersByTime(1);

    expect(h.socket().sent).toHaveLength(3);
    expect(h.sentFrame(2)).toMatchObject({ type: "sync_state" });
  });

  it("probes once a command has had no result for 5s, but not when it was answered", () => {
    const h = setup();
    h.ready();
    const first = h.client.send(play)!;
    vi.advanceTimersByTime(1000);
    h.socket().receive(accepted(first));
    expect(h.pendingMutations()).toBe(false);

    vi.advanceTimersByTime(10_000);
    expect(h.socket().sent).toHaveLength(2);

    h.client.send(play);
    expect(h.pendingMutations()).toBe(true);
    vi.advanceTimersByTime(4999);
    expect(h.socket().sent).toHaveLength(3);
    vi.advanceTimersByTime(1);

    expect(h.socket().sent).toHaveLength(4);
    expect(h.sentFrame(3)).toMatchObject({ type: "sync_state" });
    expect(h.pendingMutations()).toBe(true);
  });

  it("ignores everything an abandoned socket still reports", () => {
    const h = setup();
    h.ready(5);
    const old = h.socket();
    h.lifecycle.fire("visible");
    vi.advanceTimersByTime(5000);
    expect(h.sockets).toHaveLength(2);

    old.receive(snapshot(99, { host_id: "stale-host" }));
    old.serverClose(4001);
    old.serverClose(1006);

    expect(h.client.getSnapshot()).toMatchObject({
      status: "reconnecting",
      close: null,
      room: { room_revision: 5 },
    });
    vi.advanceTimersByTime(60_000);
    expect(h.sockets).toHaveLength(2);
    h.recover(6);
    expect(h.client.getSnapshot()).toMatchObject({
      status: "ready",
      room: { room_revision: 6 },
    });
  });

  it("reconnectNow attempts at once while reconnecting, replaces an attempt in flight, resets the backoff, and does nothing when ready", () => {
    const h = setup();
    h.ready();
    h.client.reconnectNow();
    expect(h.sockets).toHaveLength(1);
    expect(h.socket().sent).toHaveLength(1);
    expect(h.socket().closeCalls).toEqual([]);

    h.socket().serverClose(1006);
    expectAttemptAfter(h, 500);
    h.latest().serverClose(1006); // the next wait would be 1000 ms
    h.client.reconnectNow();
    expect(h.sockets).toHaveLength(3);

    const abandoned = h.latest();
    h.client.reconnectNow(); // that attempt has not opened yet
    expect(h.sockets).toHaveLength(4);
    expect(abandoned.closeCalls).toHaveLength(1);
    abandoned.serverClose(1006);
    vi.advanceTimersByTime(60_000);
    expect(h.sockets).toHaveLength(4);

    h.latest().serverClose(1006);
    expectAttemptAfter(h, 500);
  });

  it.each([
    "ready with a probe outstanding",
    "waiting to retry",
    "an attempt in flight",
  ])(
    "close() while %s leaves no timer or lifecycle listener behind",
    (phase) => {
      const h = setup();
      h.ready();
      if (phase.startsWith("ready")) {
        h.lifecycle.fire("visible");
      } else {
        h.socket().serverClose(1006);
        if (phase.startsWith("an attempt")) expectAttemptAfter(h, 500);
      }
      const sockets = h.sockets.length;
      const frames = h.latest().sent.length;

      h.client.close();
      // The browser reports the close of a socket the client closed itself.
      if (!phase.startsWith("waiting")) h.latest().serverClose(1006);

      expect(h.client.getSnapshot()).toMatchObject({
        status: "closed",
        close: { reason: "client_closed", retryable: false },
      });
      vi.advanceTimersByTime(60_000);
      h.lifecycle.fire("visible");
      h.lifecycle.fire("online");
      h.lifecycle.fire("pageshow");
      expect(h.sockets).toHaveLength(sockets);
      expect(h.latest().sent).toHaveLength(frames);
      expect(h.lifecycle.listenerCount()).toBe(0);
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
