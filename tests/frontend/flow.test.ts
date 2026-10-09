import {
  closedView,
  decideStartup,
  registrationMessage,
  roomFromSearch,
  shareUrl,
  urlWithoutRoom,
} from "../../frontend/src/app/flow";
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
