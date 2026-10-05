import {
  SessionStorageKey,
  createSessionStore,
} from "../../frontend/src/session/session";
import type { StoredSession } from "../../frontend/src/session/session";
import { FaultyStorage, MemoryStorage } from "./fakeStorage";

const session: StoredSession = {
  session_token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
  room_code: "ABCDEF",
  player_id: "player-a",
};
const otherSession: StoredSession = {
  session_token: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA",
  room_code: "ZZZZZZ",
  player_id: "player-b",
};

afterEach(() => {
  vi.restoreAllMocks();
});

describe("session store with working storage", () => {
  it("persists exactly the three session fields under one key and replaces any prior session", () => {
    const storage = new MemoryStorage();
    const store = createSessionStore(() => storage);
    // A RegistrationResponse carries more than the stored fields.
    const response = {
      version: 1,
      type: "session_created",
      command_id: "c-1",
      ...session,
    };

    store.save(otherSession);
    store.save(response);

    expect([...storage.values.keys()]).toEqual([SessionStorageKey]);
    expect(JSON.parse(storage.getItem(SessionStorageKey) ?? "null")).toEqual(
      session,
    );
    expect(store.load()).toEqual(session);
    expect(store.persistent).toBe(true);
  });

  it("returns only the three fields when the stored object has extras", () => {
    const storage = new MemoryStorage();
    storage.setItem(
      SessionStorageKey,
      JSON.stringify({ ...session, legacy: "x", command_id: "c" }),
    );

    expect(createSessionStore(() => storage).load()).toStrictEqual(session);
  });

  it("clear removes the stored session", () => {
    const storage = new MemoryStorage();
    const store = createSessionStore(() => storage);
    store.save(session);

    store.clear();

    expect(storage.getItem(SessionStorageKey)).toBeNull();
    expect(store.load()).toBeNull();
    expect(store.persistent).toBe(true);
  });

  it("returns null without changing persistence when nothing is stored", () => {
    const store = createSessionStore(() => new MemoryStorage());

    expect(store.load()).toBeNull();
    expect(store.persistent).toBe(true);
  });

  it.each([
    ["unparsable JSON", "{not json"],
    ["JSON null", "null"],
    ["a JSON string", '"ABCDEF"'],
    ["a JSON array", JSON.stringify([session])],
    [
      "a missing field",
      JSON.stringify({ session_token: "t", room_code: "ABCDEF" }),
    ],
    ["an empty string field", JSON.stringify({ ...session, room_code: "" })],
    ["a non-string field", JSON.stringify({ ...session, player_id: 7 })],
  ])("discards a stored value that is %s", (_name, stored) => {
    const storage = new MemoryStorage();
    storage.setItem(SessionStorageKey, stored);
    const store = createSessionStore(() => storage);

    expect(store.load()).toBeNull();
    expect(storage.getItem(SessionStorageKey)).toBeNull();
    expect(store.persistent).toBe(true);
  });
});

describe("session store memory fallback", () => {
  it.each<[string, () => Storage]>([
    [
      "getStorage throws",
      () => {
        throw new Error("storage blocked");
      },
    ],
    ["setItem throws", () => new FaultyStorage(["setItem"])],
  ])(
    "keeps the saved session in memory and reports it unpersisted when %s",
    (_name, getStorage) => {
      const logs = (["log", "info", "warn", "error", "debug"] as const).map(
        (method) => vi.spyOn(console, method).mockImplementation(() => {}),
      );
      const store = createSessionStore(getStorage);

      store.save(session);

      expect(store.load()).toEqual(session);
      expect(store.persistent).toBe(false);
      store.clear();
      expect(store.load()).toBeNull();
      expect(JSON.stringify(logs.map((log) => log.mock.calls))).not.toContain(
        session.session_token,
      );
    },
  );

  it("stops using real storage for good once a read throws", () => {
    const storage = new FaultyStorage(["getItem"]);
    const store = createSessionStore(() => storage);

    expect(store.load()).toBeNull();
    expect(store.persistent).toBe(false);

    store.save(session);

    expect(store.load()).toEqual(session);
    expect(storage.values.size).toBe(0);
  });

  it("clear still empties the store and reports unpersisted when removeItem throws", () => {
    const storage = new FaultyStorage(["removeItem"]);
    storage.setItem(SessionStorageKey, JSON.stringify(session));
    const store = createSessionStore(() => storage);

    store.clear();

    expect(store.load()).toBeNull();
    expect(store.persistent).toBe(false);
  });
});
