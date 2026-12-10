import {
  closedView,
  ConsumedStartParamStorageKey,
  decideStartup,
  isStartParamConsumed,
  markStartParamConsumed,
  parseTelegramStartParam,
  registrationMessage,
  roomFromSearch,
  shareUrl,
  telegramDirectLink,
  telegramInviteFromLaunch,
  telegramRegistrationMessage,
  telegramShareFallbackUrl,
  urlWithoutRoom,
  urlWithoutTelegramInvite,
} from "../../frontend/src/app/flow";
import { MemoryStorage } from "./fakeStorage";
import type { RegistrationFailure } from "../../frontend/src/registration/registration";
import { classifyClose } from "../../frontend/src/net/client";
import type { StoredSession } from "../../frontend/src/session/session";

const stored: StoredSession = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-a",
};

describe("roomFromSearch", () => {
  it.each([
    ["?room=ABC234", "ABC234"],
    ["?room=abc234", "ABC234"],
    ["?room=%20abc234%20", "ABC234"],
    ["?foo=1&room=xyz789", "XYZ789"],
    ["?room=", null],
    ["?room=%20%20", null],
    ["?foo=1", null],
    ["", null],
  ])("%j gives %j", (search, expected) => {
    expect(roomFromSearch(search)).toBe(expected);
  });
});

describe("urlWithoutRoom", () => {
  // The result may be absolute or relative; history.replaceState accepts both.
  it.each([
    ["https://x.test/?room=ABC234", "https://x.test/"],
    ["https://x.test/?room=A&foo=1#h", "https://x.test/?foo=1#h"],
    [
      "https://x.test/play?foo=1&room=A&bar=2",
      "https://x.test/play?foo=1&bar=2",
    ],
    ["https://x.test/?room=A&room=B", "https://x.test/"],
    ["https://x.test/?foo=1#h", "https://x.test/?foo=1#h"],
  ])("%s", (href, expected) => {
    expect(new URL(urlWithoutRoom(href), href).href).toBe(expected);
  });
});

describe("shareUrl", () => {
  it.each([
    ["https://x.test", "ABC234", "https://x.test/?room=ABC234"],
    ["http://localhost:5173", "ABC234", "http://localhost:5173/?room=ABC234"],
    ["https://x.test", "A B&C", "https://x.test/?room=A%20B%26C"],
  ])("%s + %s", (origin, code, expected) => {
    expect(shareUrl(origin, code)).toBe(expected);
  });
});

describe("decideStartup", () => {
  it.each([
    ["no session, no link", null, null, { kind: "entry", roomCode: null }],
    [
      "no session, link opens the join form",
      null,
      "ABC234",
      { kind: "entry", roomCode: "ABC234" },
    ],
    [
      "session, no link restores",
      stored,
      null,
      { kind: "restore", session: stored },
    ],
    [
      "session, link to the same room restores",
      stored,
      "ABCDEF",
      { kind: "restore", session: stored },
    ],
    [
      "same room compares after normalization",
      stored,
      " abcdef ",
      { kind: "restore", session: stored },
    ],
    [
      "session, link to another room is a conflict (never auto-joins)",
      stored,
      "ZZZZZZ",
      { kind: "conflict", session: stored, roomCode: "ZZZZZZ" },
    ],
  ])("%s", (_name, session, link, expected) => {
    expect(decideStartup(session, link)).toEqual(expected);
  });
});

describe("closedView", () => {
  // Real close classification from the client layer feeds the decision.
  it.each([
    [1000, "ended"],
    [4001, "replaced"],
    [4002, "outdated"],
    [4003, "unavailable"],
    [1003, "disconnected"],
    [1009, "disconnected"],
    [1001, "reconnect"],
    [1013, "reconnect"],
    [1006, "reconnect"],
  ])("close %d shows %s", (code, expected) => {
    expect(closedView({ code, ...classifyClose(code) })).toBe(expected);
  });
});

describe("registrationMessage", () => {
  const generic = "Something went wrong. Try again.";
  it.each<[RegistrationFailure, string | null, string]>([
    [
      "room_not_found",
      "ABC234",
      "Room ABC234 wasn't found. Check the code, or the room may have ended.",
    ],
    [
      "room_not_found",
      "ZZZZZZ",
      "Room ZZZZZZ wasn't found. Check the code, or the room may have ended.",
    ],
    ["room_full", "ABC234", "That room already has four players."],
    ["room_started", "ABC234", "That game has already started."],
    ["unsupported_version", null, "This app is out of date. Reload to update."],
    [
      "network",
      null,
      "Couldn't reach the server. Check your connection and try again.",
    ],
    ["internal_error", null, generic],
    ["unknown_command", null, generic],
  ])("%s (room %s) shows the AC17 copy", (error, code, text) => {
    expect(registrationMessage(error, code)).toEqual({ field: null, text });
  });

  it("attaches invalid_message to the display name field", () => {
    const message = registrationMessage("invalid_message", null);
    expect(message.field).toBe("display_name");
    expect(message.text).not.toBe("");
  });
});

describe("Telegram start_param parsing, precedence, and consumption", () => {
  it.each([
    ["room_ABC234", { kind: "join", roomCode: "ABC234" }],
    ["ROOM_abc234", { kind: "join", roomCode: "ABC234" }],
    ["  room_xyz789  ", { kind: "join", roomCode: "XYZ789" }],
    ["", { kind: "none" }],
    ["   ", { kind: "invalid" }],
    ["ABC234", { kind: "invalid" }],
    ["room_", { kind: "invalid" }],
    ["room_AB-CD", { kind: "invalid" }],
    ["practice_hard", { kind: "invalid" }],
  ])("parseTelegramStartParam(%j) gives %j", (raw, expected) => {
    expect(parseTelegramStartParam(raw)).toEqual(expected);
  });

  it("applies source precedence: initDataUnsafe.start_param > tgWebAppStartParam > ?room", () => {
    expect(
      telegramInviteFromLaunch(
        "room_AAA222",
        "?tgWebAppStartParam=room_BBB333&room=CCC444",
      ),
    ).toEqual({
      invite: { kind: "join", roomCode: "AAA222" },
      rawStartParam: "room_AAA222",
    });

    expect(
      telegramInviteFromLaunch(
        null,
        "?tgWebAppStartParam=room_BBB333&room=CCC444",
      ),
    ).toEqual({
      invite: { kind: "join", roomCode: "BBB333" },
      rawStartParam: "room_BBB333",
    });

    expect(
      telegramInviteFromLaunch(null, "?tgWebAppStartParam=&room=CCC444"),
    ).toEqual({
      invite: { kind: "join", roomCode: "CCC444" },
      rawStartParam: null,
    });

    expect(telegramInviteFromLaunch("bad_payload", "?room=CCC444")).toEqual({
      invite: { kind: "invalid" },
      rawStartParam: "bad_payload",
    });
  });

  it("strips tgWebAppStartParam and room while preserving other query params and hash", () => {
    expect(
      urlWithoutTelegramInvite(
        "https://x.test/play?foo=1&tgWebAppStartParam=room_ABC234&room=ABC234&bar=2#tgWebAppData=xyz",
      ),
    ).toBe("https://x.test/play?foo=1&bar=2#tgWebAppData=xyz");
  });

  it("tracks consumed start_param by auth_date:start_param and tolerates storage errors", () => {
    const storage = new MemoryStorage();
    expect(isStartParamConsumed(1735689600, "room_ABC234", () => storage)).toBe(
      false,
    );

    markStartParamConsumed(1735689600, "room_ABC234", () => storage);
    expect(storage.getItem(ConsumedStartParamStorageKey)).toBe(
      "1735689600:room_ABC234",
    );
    expect(isStartParamConsumed(1735689600, "room_ABC234", () => storage)).toBe(
      true,
    );
    expect(isStartParamConsumed(1735689999, "room_ABC234", () => storage)).toBe(
      false,
    );
    expect(isStartParamConsumed(null, "room_ABC234", () => storage)).toBe(
      false,
    );

    const broken = () => {
      throw new Error("storage blocked");
    };
    expect(() =>
      markStartParamConsumed(1735689600, "room_ABC234", broken),
    ).not.toThrow();
    expect(isStartParamConsumed(1735689600, "room_ABC234", broken)).toBe(false);
  });

  it("maps Telegram-specific errors without leaking display-name copy on invalid_message", () => {
    expect(telegramRegistrationMessage("invalid_message", null)).toBe(
      "Something went wrong. Try again.",
    );
    expect(telegramRegistrationMessage("invalid_telegram_auth", null)).toBe(
      "Your Telegram session expired. Close and reopen Big 2 from Telegram.",
    );
    expect(telegramRegistrationMessage("telegram_unavailable", null)).toBe(
      "Telegram sign-in is currently unavailable. Try again later.",
    );
  });

  it("builds Direct Links that round-trip through parseTelegramStartParam and builds share fallback URLs", () => {
    const direct = telegramDirectLink(
      { botUsername: "Big2TableBot", appShortName: "big2" },
      " abc234 ",
    );
    expect(direct).toBe("https://t.me/Big2TableBot/big2?startapp=room_ABC234");
    const parsedDirect = new URL(direct);
    expect(
      parseTelegramStartParam(parsedDirect.searchParams.get("startapp") ?? ""),
    ).toEqual({ kind: "join", roomCode: "ABC234" });

    const fallback = telegramShareFallbackUrl(direct, "abc234");
    const parsedFallback = new URL(fallback);
    expect(parsedFallback.origin + parsedFallback.pathname).toBe(
      "https://t.me/share/url",
    );
    expect(parsedFallback.searchParams.get("url")).toBe(direct);
    expect(parsedFallback.searchParams.get("text")).toBe(
      "Join my Big 2 Online table (Room ABC234)",
    );
  });
});
