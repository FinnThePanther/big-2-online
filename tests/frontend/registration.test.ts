import { register } from "../../frontend/src/registration/registration";
import type {
  RegistrationInput,
  RegistrationOutcome,
} from "../../frontend/src/registration/registration";
import fixtures from "../protocol/fixtures.json";

const UuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

const create: RegistrationInput = {
  type: "create_room",
  display_name: "Ada",
};
const join: RegistrationInput = {
  type: "join_room",
  room_code: "ABC234",
  display_name: "Bo",
};

const practice: RegistrationInput = {
  type: "create_practice_room",
  display_name: "Ada",
  difficulty: "easy",
};

interface Call {
  url: string;
  init: RequestInit;
  body: Record<string, unknown>;
}

// A fake network boundary: records requests and answers each with `respond`.
function fakeFetch(respond: (call: Call) => Response | Promise<Response>): {
  fetch: typeof fetch;
  calls: Call[];
} {
  const calls: Call[] = [];
  const fetchFake = (async (
    url: string | URL | Request,
    init?: RequestInit,
  ) => {
    const call: Call = {
      url: String(url),
      init: init ?? {},
      body: JSON.parse(String(init?.body ?? "null")),
    };
    calls.push(call);
    return respond(call);
  }) as typeof fetch;
  return { fetch: fetchFake, calls };
}

const json = (body: unknown, status: number) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

// A valid session_created body echoing the request's command_id.
const created = (call: Call, patch: Record<string, unknown> = {}) => ({
  ...fixtures.registration_responses.create_room,
  command_id: call.body.command_id,
  ...patch,
});

const rejected = (code: string) => ({
  ...fixtures.events.registration_rejected,
  error: { code, message: "ignored", reason: null },
});

async function run(
  respond: (call: Call) => Response | Promise<Response>,
  input: RegistrationInput = create,
  timeoutMs?: number,
): Promise<{ outcome: RegistrationOutcome; calls: Call[] }> {
  const { fetch, calls } = fakeFetch(respond);
  const outcome = await register(input, { fetch, timeoutMs });
  return { outcome, calls };
}

describe("register request", () => {
  it.each([
    ["create", create, "/api/rooms", { display_name: "Ada" }],
    [
      "join",
      join,
      "/api/rooms/join",
      { room_code: "ABC234", display_name: "Bo" },
    ],
    [
      "practice",
      practice,
      "/api/rooms/practice",
      { display_name: "Ada", difficulty: "easy" },
    ],
  ])(
    "%s sends one JSON POST to the right route",
    async (_n, input, url, fields) => {
      const { calls } = await run((call) => json(created(call), 201), input);

      expect(calls).toHaveLength(1);
      expect(calls[0].url).toBe(url);
      expect(calls[0].init.method).toBe("POST");
      expect(new Headers(calls[0].init.headers).get("Content-Type")).toBe(
        "application/json",
      );
      expect(calls[0].body).toEqual({
        version: 2,
        type: input.type,
        command_id: expect.stringMatching(UuidPattern),
        ...fields,
      });
    },
  );

  it("uses a fresh command_id for each registration", async () => {
    const first = await run((call) => json(created(call), 201));
    const second = await run((call) => json(created(call), 201));

    expect(first.calls[0].body.command_id).not.toBe(
      second.calls[0].body.command_id,
    );
  });
});

describe("register success", () => {
  it("returns exactly the three session fields", async () => {
    const { outcome } = await run((call) =>
      json(created(call, { extra: "ignored" }), 201),
    );

    expect(outcome).toStrictEqual({
      ok: true,
      session: {
        session_token:
          fixtures.registration_responses.create_room.session_token,
        room_code: fixtures.registration_responses.create_room.room_code,
        player_id: fixtures.registration_responses.create_room.player_id,
      },
    });
  });
});

describe("register response validation", () => {
  // Each variant must be rejected so a malformed session is never saved.
  it.each<[string, (call: Call) => Response]>([
    ["wrong version", (c) => json(created(c, { version: 1 }), 201)],
    ["wrong type", (c) => json(created(c, { type: "command_result" }), 201)],
    [
      "missing session_token",
      (c) => json(created(c, { session_token: undefined }), 201),
    ],
    ["empty room_code", (c) => json(created(c, { room_code: "" }), 201)],
    ["non-string player_id", (c) => json(created(c, { player_id: 7 }), 201)],
    [
      "mismatched command_id",
      (c) =>
        json(
          created(c, { command_id: "99999999-9999-4999-8999-999999999999" }),
          201,
        ),
    ],
    ["array body", () => json([], 201)],
    ["non-JSON body", () => new Response("<html>", { status: 201 })],
  ])("treats a 201 with %s as internal_error", async (_name, respond) => {
    const { outcome, calls } = await run(respond);

    expect(outcome).toEqual({ ok: false, error: "internal_error" });
    expect(calls).toHaveLength(1);
  });
});

describe("register failures", () => {
  it.each([
    ["invalid_message", 400],
    ["unsupported_version", 400],
    ["room_not_found", 404],
    ["room_full", 409],
    ["room_started", 409],
    ["internal_error", 500],
  ])(
    "maps the rejected %s body (HTTP %d) to that code",
    async (code, status) => {
      const { outcome, calls } = await run(
        () => json(rejected(code), status),
        join,
      );

      expect(outcome).toEqual({ ok: false, error: code });
      expect(calls).toHaveLength(1);
    },
  );

  it.each([
    ["an unknown error code", () => json(rejected("teapot"), 418)],
    [
      "a non-JSON error body",
      () => new Response("Bad Gateway", { status: 502 }),
    ],
    ["a non-rejected JSON body", () => json({ hello: "world" }, 500)],
  ])("maps %s to internal_error", async (_name, respond) => {
    const { outcome } = await run(respond);

    expect(outcome).toEqual({ ok: false, error: "internal_error" });
  });

  it("reports a rejected fetch as network without retrying", async () => {
    const { outcome, calls } = await run(() => {
      throw new TypeError("Failed to fetch");
    });

    expect(outcome).toEqual({ ok: false, error: "network" });
    expect(calls).toHaveLength(1);
  });
});

describe("register timeout", () => {
  it("aborts a request that never answers and reports network", async () => {
    let signal: AbortSignal | null | undefined;
    const { fetch, calls } = fakeFetch(
      (call) =>
        new Promise<Response>((_resolve, reject) => {
          signal = call.init.signal;
          signal?.addEventListener("abort", () =>
            reject(new DOMException("aborted", "AbortError")),
          );
        }),
    );

    const outcome = await register(create, { fetch, timeoutMs: 20 });

    expect(outcome).toEqual({ ok: false, error: "network" });
    expect(signal?.aborted).toBe(true);
    expect(calls).toHaveLength(1);
  });

  it("does not report a success that arrives after the timeout", async () => {
    // This fake ignores the abort signal and answers late with a valid session.
    const { fetch, calls } = fakeFetch(
      (call) =>
        new Promise<Response>((resolve) =>
          setTimeout(() => resolve(json(created(call), 201)), 80),
        ),
    );

    const outcome = await register(create, { fetch, timeoutMs: 20 });
    await new Promise((resolve) => setTimeout(resolve, 100));

    expect(outcome).toEqual({ ok: false, error: "network" });
    expect(calls).toHaveLength(1);
  });
});
