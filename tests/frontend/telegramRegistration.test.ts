import {
  ErrAlreadyInRoom,
  ErrInternal,
  ErrInvalidTelegramAuth,
  ErrRoomFull,
  ErrRoomNotFound,
  ErrRoomStarted,
  ErrTelegramUnavailable,
  ErrUnsupportedVersion,
  TypeTelegramCreatePracticeRoom,
  TypeTelegramCreateRoom,
  TypeTelegramJoinRoom,
  TypeTelegramLeaveRoom,
  TypeTelegramPrepareInvite,
  TypeTelegramSession,
  Version,
} from "../../frontend/src/protocol/types";
import {
  telegramLeaveRoom,
  telegramLookupSession,
  telegramPrepareInvite,
  telegramRegister,
} from "../../frontend/src/registration/telegram";
import fixtures from "../protocol/fixtures.json";

const SampleInitData = fixtures.telegram_requests.telegram_session.init_data;

interface Call {
  url: string;
  body: Record<string, unknown>;
  signal?: AbortSignal;
}

const json = (body: unknown, status: number) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

function fakeFetch(respond: (call: Call) => Promise<Response> | Response): {
  calls: Call[];
  fetch: typeof fetch;
} {
  const calls: Call[] = [];
  const fn = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
    const call: Call = {
      url: String(url),
      body: JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>,
      signal: init?.signal ?? undefined,
    };
    calls.push(call);
    return respond(call);
  }) as unknown as typeof fetch;
  return { calls, fetch: fn };
}

afterEach(() => {
  vi.useRealTimers();
});

describe("telegramLookupSession", () => {
  it("returns active seat and null empty seat on HTTP 200", async () => {
    const active = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_session_active,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    const activeResult = await telegramLookupSession(SampleInitData, {
      fetch: active.fetch,
    });
    expect(active.calls).toHaveLength(1);
    expect(active.calls[0].url).toBe("/api/telegram/session");
    expect(active.calls[0].body).toEqual({
      version: Version,
      type: TypeTelegramSession,
      command_id: expect.any(String),
      init_data: SampleInitData,
    });
    expect(activeResult).toEqual({
      ok: true,
      session: {
        session_token:
          fixtures.telegram_responses.telegram_session_active.session_token,
        room_code:
          fixtures.telegram_responses.telegram_session_active.room_code,
        player_id:
          fixtures.telegram_responses.telegram_session_active.player_id,
      },
    });

    const empty = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_session_empty,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    expect(
      await telegramLookupSession(SampleInitData, { fetch: empty.fetch }),
    ).toEqual({ ok: true, session: null });
  });

  it("rejects empty initData without calling fetch and rejects partial-null payloads as internal_error", async () => {
    const spy = fakeFetch(() => json({}, 500));
    expect(await telegramLookupSession("", { fetch: spy.fetch })).toEqual({
      ok: false,
      error: ErrInvalidTelegramAuth,
    });
    expect(spy.calls).toHaveLength(0);

    const partial = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_session_active,
          command_id: call.body.command_id,
          player_id: null,
        },
        200,
      ),
    );
    expect(
      await telegramLookupSession(SampleInitData, { fetch: partial.fetch }),
    ).toEqual({ ok: false, error: ErrInternal });
  });

  it.each([
    [401, fixtures.events.telegram_auth_rejected, ErrInvalidTelegramAuth],
    [503, fixtures.events.telegram_unavailable, ErrTelegramUnavailable],
    [
      400,
      {
        ...fixtures.events.registration_rejected,
        error: { code: ErrUnsupportedVersion, message: "old", reason: null },
      },
      ErrUnsupportedVersion,
    ],
  ])("maps HTTP %d rejected responses to %s", async (status, body, code) => {
    const stub = fakeFetch((call) =>
      json({ ...body, command_id: call.body.command_id }, status),
    );
    expect(
      await telegramLookupSession(SampleInitData, { fetch: stub.fetch }),
    ).toEqual({ ok: false, error: code });
  });

  it("aborts after timeout with zero retries and reports network error", async () => {
    vi.useFakeTimers();
    const stub = fakeFetch(() => new Promise<Response>(() => {}));
    const pending = telegramLookupSession(SampleInitData, {
      fetch: stub.fetch,
      timeoutMs: 250,
    });

    await vi.advanceTimersByTimeAsync(250);
    expect(await pending).toEqual({ ok: false, error: "network" });
    expect(stub.calls).toHaveLength(1);
    expect(stub.calls[0].signal?.aborted).toBe(true);
  });
});

describe("telegramRegister", () => {
  it("supports create, practice, new join (201), and same-room reclaim (200) without display_name", async () => {
    const create = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_create_room,
          command_id: call.body.command_id,
        },
        201,
      ),
    );
    const created = await telegramRegister(
      SampleInitData,
      { type: TypeTelegramCreateRoom },
      { fetch: create.fetch },
    );
    expect(create.calls[0].url).toBe("/api/telegram/rooms");
    expect(create.calls[0].body).not.toHaveProperty("display_name");
    expect(created).toEqual({
      ok: true,
      reclaimed: false,
      session: {
        session_token:
          fixtures.telegram_responses.telegram_create_room.session_token,
        room_code: fixtures.telegram_responses.telegram_create_room.room_code,
        player_id: fixtures.telegram_responses.telegram_create_room.player_id,
      },
    });

    const practice = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_create_practice_room,
          command_id: call.body.command_id,
        },
        201,
      ),
    );
    const practiceOut = await telegramRegister(
      SampleInitData,
      { type: TypeTelegramCreatePracticeRoom, difficulty: "hard" },
      { fetch: practice.fetch },
    );
    expect(practice.calls[0].url).toBe("/api/telegram/rooms/practice");
    expect(practice.calls[0].body).toEqual({
      version: Version,
      type: TypeTelegramCreatePracticeRoom,
      command_id: expect.any(String),
      init_data: SampleInitData,
      difficulty: "hard",
    });
    expect(practiceOut.ok).toBe(true);

    const reclaim = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_join_room,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    const reclaimed = await telegramRegister(
      SampleInitData,
      { type: TypeTelegramJoinRoom, room_code: "ABCDEF" },
      { fetch: reclaim.fetch },
    );
    expect(reclaim.calls[0].url).toBe("/api/telegram/rooms/join");
    expect(reclaimed).toEqual({
      ok: true,
      reclaimed: true,
      session: {
        session_token:
          fixtures.telegram_responses.telegram_join_room.session_token,
        room_code: fixtures.telegram_responses.telegram_join_room.room_code,
        player_id: fixtures.telegram_responses.telegram_join_room.player_id,
      },
    });

    // HTTP 200 is only valid for join reclaim, never for create_room.
    const badCreateStatus = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_create_room,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    expect(
      await telegramRegister(
        SampleInitData,
        { type: TypeTelegramCreateRoom },
        { fetch: badCreateStatus.fetch },
      ),
    ).toEqual({ ok: false, error: ErrInternal });
  });

  it("parses 409 already_in_room conflict context for lobby and in-game seats and rejects malformed conflicts", async () => {
    const lobbyConflict = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_conflict,
          command_id: call.body.command_id,
        },
        409,
      ),
    );
    expect(
      await telegramRegister(
        SampleInitData,
        { type: TypeTelegramJoinRoom, room_code: "ZZZZZZ" },
        { fetch: lobbyConflict.fetch },
      ),
    ).toEqual({
      ok: false,
      error: ErrAlreadyInRoom,
      conflict: {
        room_code: "ABCDEF",
        room_revision: 5,
        game_id: null,
        game_revision: null,
      },
    });

    const inGameConflict = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_conflict,
          command_id: call.body.command_id,
          game_id: "game-1",
          game_revision: 3,
        },
        409,
      ),
    );
    expect(
      await telegramRegister(
        SampleInitData,
        { type: TypeTelegramCreateRoom },
        { fetch: inGameConflict.fetch },
      ),
    ).toEqual({
      ok: false,
      error: ErrAlreadyInRoom,
      conflict: {
        room_code: "ABCDEF",
        room_revision: 5,
        game_id: "game-1",
        game_revision: 3,
      },
    });

    const malformedConflict = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_conflict,
          command_id: call.body.command_id,
          room_code: null,
        },
        409,
      ),
    );
    expect(
      await telegramRegister(
        SampleInitData,
        { type: TypeTelegramCreateRoom },
        { fetch: malformedConflict.fetch },
      ),
    ).toEqual({ ok: false, error: ErrInternal });

    const fullRoom = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.registration_rejected,
          command_id: call.body.command_id,
        },
        409,
      ),
    );
    expect(
      await telegramRegister(
        SampleInitData,
        { type: TypeTelegramJoinRoom, room_code: "ZZZZZZ" },
        { fetch: fullRoom.fetch },
      ),
    ).toEqual({ ok: false, error: ErrRoomFull });
  });
});

describe("telegramLeaveRoom", () => {
  it("accepts HTTP 200 CommandResult and maps 404 room_not_found", async () => {
    const okStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_leave_room,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    expect(
      await telegramLeaveRoom(SampleInitData, "ABCDEF", {
        fetch: okStub.fetch,
      }),
    ).toEqual({ ok: true });
    expect(okStub.calls[0].url).toBe("/api/telegram/session/leave");
    expect(okStub.calls[0].body).toEqual({
      version: Version,
      type: TypeTelegramLeaveRoom,
      command_id: expect.any(String),
      init_data: SampleInitData,
      room_code: "ABCDEF",
    });

    const missingStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.registration_rejected,
          command_id: call.body.command_id,
          error: { code: ErrRoomNotFound, message: "missing", reason: null },
        },
        404,
      ),
    );
    expect(
      await telegramLeaveRoom(SampleInitData, "ABCDEF", {
        fetch: missingStub.fetch,
      }),
    ).toEqual({ ok: false, error: ErrRoomNotFound });
  });
});

describe("telegramPrepareInvite", () => {
  it("posts telegram_prepare_invite, accepts HTTP 200 payload, and maps rejections and failures", async () => {
    expect(await telegramPrepareInvite("", "ABCDEF")).toEqual({
      ok: false,
      error: ErrInvalidTelegramAuth,
    });

    const okStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_prepare_invite,
          command_id: call.body.command_id,
        },
        200,
      ),
    );
    expect(
      await telegramPrepareInvite(SampleInitData, "ABCDEF", {
        fetch: okStub.fetch,
      }),
    ).toEqual({
      ok: true,
      prepared_message_id: "msg-prepared-1",
      expiration_date: 1735690200,
    });
    expect(okStub.calls[0].url).toBe("/api/telegram/rooms/invite");
    expect(okStub.calls[0].body).toEqual({
      version: Version,
      type: TypeTelegramPrepareInvite,
      command_id: expect.any(String),
      init_data: SampleInitData,
      room_code: "ABCDEF",
    });

    const startedStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.registration_rejected,
          command_id: call.body.command_id,
          error: { code: ErrRoomStarted, message: "started", reason: null },
        },
        409,
      ),
    );
    expect(
      await telegramPrepareInvite(SampleInitData, "ABCDEF", {
        fetch: startedStub.fetch,
      }),
    ).toEqual({ ok: false, error: ErrRoomStarted });

    const unavailableStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.events.telegram_unavailable,
          command_id: call.body.command_id,
        },
        503,
      ),
    );
    expect(
      await telegramPrepareInvite(SampleInitData, "ABCDEF", {
        fetch: unavailableStub.fetch,
      }),
    ).toEqual({ ok: false, error: ErrTelegramUnavailable });

    const badPayloadStub = fakeFetch((call) =>
      json(
        {
          ...fixtures.telegram_responses.telegram_prepare_invite,
          command_id: call.body.command_id,
          prepared_message_id: "",
        },
        200,
      ),
    );
    expect(
      await telegramPrepareInvite(SampleInitData, "ABCDEF", {
        fetch: badPayloadStub.fetch,
      }),
    ).toEqual({ ok: false, error: ErrInternal });

    expect(
      await telegramPrepareInvite(SampleInitData, "ABCDEF", {
        fetch: () => Promise.reject(new Error("offline")),
      }),
    ).toEqual({ ok: false, error: "network" });
  });
});
