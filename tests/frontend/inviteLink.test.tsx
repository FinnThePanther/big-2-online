// @vitest-environment jsdom
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "../../frontend/src/app/App";
import * as flow from "../../frontend/src/app/flow";
import type { WebSocketLike } from "../../frontend/src/net/client";
import { SessionStorageKey } from "../../frontend/src/session/session";
import type { StoredSession } from "../../frontend/src/session/session";

// DEV-160 AC3 needs a startup distinction the current code collapses:
// roomFromSearch returns null both for "no room parameter" and for "a room
// parameter that normalizes to nothing". These tests assume flow.ts grows a
// single helper that keeps the three cases apart:
//
//   inviteFromSearch(search: string) =>
//     { kind: "none" }                   no room parameter at all
//     { kind: "join"; roomCode: string } a normalized, usable code
//     { kind: "invalid" }                parameter present but unusable
//
// The App-level cases pin the observable contract (visible invalid-link
// feedback plus consumption of the parameter) and do not depend on the name;
// the implementer may conform to this shape or minimally rename it.
const inviteFromSearch = (flow as unknown as Record<string, unknown>)[
  "inviteFromSearch"
] as ((search: string) => unknown) | undefined;

// App stays real; only the network is replaced. Fetch records calls, sockets
// record frames so "nothing joined" is observable.
const sockets: Socket[] = [];
class Socket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Record<string, unknown>[] = [];
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {}
}

interface Call {
  url: string;
  body?: Record<string, unknown>;
}

function stubFetch() {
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
        return new Response(JSON.stringify({ status: "ok" }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response("{}", { status: 500 });
    }),
  );
  return calls;
}

const registrationCalls = (calls: Call[]) =>
  calls.filter((c) => c.url.startsWith("/api/rooms"));

const stored: StoredSession = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-a",
};
const seedStoredSession = () =>
  window.localStorage.setItem(SessionStorageKey, JSON.stringify(stored));
const storedSession = () =>
  JSON.parse(
    window.localStorage.getItem(SessionStorageKey) ?? "null",
  ) as StoredSession | null;

const codeField = () => screen.getByLabelText(/Room code/) as HTMLInputElement;

beforeEach(() => {
  sockets.length = 0;
  window.localStorage.clear();
  window.history.replaceState(null, "", "/");
  vi.stubGlobal("WebSocket", Socket);
});
afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.history.replaceState(null, "", "/");
});

describe("inviteFromSearch: the assumed API behind invalid-link feedback", () => {
  it("is exported from flow.ts", () => {
    expect(inviteFromSearch).toBeTypeOf("function");
  });

  it.each([
    ["?room=ABC234", { kind: "join", roomCode: "ABC234" }],
    ["?room=abc234", { kind: "join", roomCode: "ABC234" }],
    ["?room=%20abc234%20", { kind: "join", roomCode: "ABC234" }],
    ["?foo=1&room=xyz789", { kind: "join", roomCode: "XYZ789" }],
    ["?room=", { kind: "invalid" }],
    ["?room", { kind: "invalid" }],
    ["?room=%20%20", { kind: "invalid" }],
    ["?room=%09", { kind: "invalid" }],
    ["?room=+%20", { kind: "invalid" }],
    // URLSearchParams first-value semantics: the first room parameter wins.
    ["?room=&room=VALID4", { kind: "invalid" }],
    ["?room=ABC234&room=ZZZ999", { kind: "join", roomCode: "ABC234" }],
    ["?foo=1", { kind: "none" }],
    ["?other=", { kind: "none" }],
    ["", { kind: "none" }],
  ])("%j gives %j", (search, expected) => {
    expect(inviteFromSearch).toBeTypeOf("function");
    expect(inviteFromSearch?.(search)).toEqual(expected);
  });
});

describe("opening an invite link on the entry screen", () => {
  it("prefills the normalized code and consumes only the room parameter (AC1)", async () => {
    window.history.replaceState(null, "", "/?room=%20abc234%20&foo=1");
    render(<App />);

    await screen.findByLabelText(/Room code/);
    expect(codeField().value).toBe("ABC234");
    // The link is consumed; unrelated parameters stay.
    expect(window.location.search).toBe("?foo=1");
  });

  it("prefills the first room parameter when several are present (AC1)", async () => {
    window.history.replaceState(null, "", "/?room=abc234&room=zzz999");
    render(<App />);

    await screen.findByLabelText(/Room code/);
    expect(codeField().value).toBe("ABC234");
    // Consumption removes every room parameter, not just the first.
    expect(window.location.search).toBe("");
  });

  it("joins nothing until a display name and the explicit Join room action (AC2)", async () => {
    const calls = stubFetch();
    window.history.replaceState(null, "", "/?room=abc234");
    render(<App />);
    await screen.findByLabelText("Display name");

    // No registration request on load — not even once the form has rendered.
    expect(registrationCalls(calls)).toHaveLength(0);

    await userEvent.click(screen.getByRole("button", { name: "Join room" }));

    expect((await screen.findByRole("alert")).textContent).toBe(
      "Enter a name of 1 to 32 characters with no control characters.",
    );
    expect(registrationCalls(calls)).toHaveLength(0);
  });

  it("sends join_room with the prefilled code only after that explicit action", async () => {
    const calls = stubFetch();
    window.history.replaceState(null, "", "/?room=abc234");
    render(<App />);
    await userEvent.type(await screen.findByLabelText("Display name"), "Ada");

    await userEvent.click(screen.getByRole("button", { name: "Join room" }));

    const joins = calls.filter((c) => c.url === "/api/rooms/join");
    expect(joins).toHaveLength(1);
    expect(joins[0].body).toEqual(
      expect.objectContaining({
        type: "join_room",
        room_code: "ABC234",
        display_name: "Ada",
      }),
    );
  });
});

describe("an unusable invite link (DEV-160 AC3)", () => {
  it.each([
    "/?room=",
    "/?room",
    "/?room=%20%20",
    "/?room=+%20",
    "/?room=&room=VALID4",
  ])(
    "%s reports the invite link as invalid instead of the plain form",
    async (path) => {
      window.history.replaceState(null, "", path);
      render(<App />);

      const alert = await screen.findByRole("alert");
      expect(alert.textContent).toMatch(/invite link/i);
      expect(alert.textContent).toMatch(/invalid/i);
      // The join form still renders, with an empty code field.
      expect(codeField().value).toBe("");
    },
  );

  it.each([
    ["/?room=", ""],
    ["/?room=%20%20", ""],
    ["/?room=&room=valid4", ""],
    ["/?foo=1&room=%20&bar=2", "?foo=1&bar=2"],
  ])(
    "consumes the unusable parameter in %s so a reload does not repeat the notice",
    async (path, remaining) => {
      window.history.replaceState(null, "", path);
      render(<App />);

      await screen.findByRole("alert");
      expect(window.location.search).toBe(remaining);
    },
  );
});

describe("invite links against a stored session", () => {
  it("restores a stored session for the same room directly (AC4)", async () => {
    seedStoredSession();
    window.history.replaceState(null, "", "/?room=%20abcdef%20");
    render(<App />);

    await screen.findByText("Connecting to room ABCDEF…");
    expect(screen.queryByLabelText("Display name")).toBeNull();
    // The same-room link is consumed on restore.
    expect(window.location.search).toBe("");
  });

  it("restores over an unusable link and still consumes the parameter", async () => {
    seedStoredSession();
    window.history.replaceState(null, "", "/?room=%20");
    render(<App />);

    // Membership wins: the broken link is a silent no-op, not an alert.
    await screen.findByText("Connecting to room ABCDEF…");
    expect(screen.queryByLabelText("Display name")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(window.location.search).toBe("");
  });

  it("shows the conflict choice for a different room, keeps the stored session, and joins nothing (AC4)", async () => {
    seedStoredSession();
    window.history.replaceState(null, "", "/?room=zzzzzz");
    render(<App />);

    await screen.findByText(/Join room ZZZZZZ instead\?/);
    screen.getByRole("button", { name: "Back to ABCDEF" });
    screen.getByRole("button", { name: "Join ZZZZZZ" });
    // The link is not consumed and no socket is opened before the user chooses.
    expect(window.location.search).toBe("?room=zzzzzz");
    expect(sockets).toHaveLength(0);
    expect(storedSession()).toEqual(stored);
  });

  it("'Back to' keeps the stored membership and consumes the link", async () => {
    seedStoredSession();
    window.history.replaceState(null, "", "/?room=zzzzzz");
    render(<App />);
    await screen.findByText(/Join room ZZZZZZ instead\?/);

    await userEvent.click(
      screen.getByRole("button", { name: "Back to ABCDEF" }),
    );

    await screen.findByText("Connecting to room ABCDEF…");
    expect(storedSession()).toEqual(stored);
    expect(window.location.search).toBe("");
  });

  it("choosing the invited room clears the old session and prefills the new code", async () => {
    seedStoredSession();
    window.history.replaceState(null, "", "/?room=zzzzzz");
    render(<App />);
    await screen.findByText(/Join room ZZZZZZ instead\?/);

    await userEvent.click(screen.getByRole("button", { name: "Join ZZZZZZ" }));

    expect(codeField().value).toBe("ZZZZZZ");
    expect(storedSession()).toBeNull();
    expect(window.location.search).toBe("");
  });
});
