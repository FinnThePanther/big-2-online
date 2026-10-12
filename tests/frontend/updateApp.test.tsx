// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import App from "../../frontend/src/app/App";
import { createAppUpdates } from "../../frontend/src/updates/controller";
import type {
  AppUpdates,
  RegisterUpdates,
} from "../../frontend/src/updates/controller";
import type { WebSocketLike } from "../../frontend/src/net/client";
import { SessionStorageKey } from "../../frontend/src/session/session";
import fixtures from "../protocol/fixtures.json";
import { FaultyStorage, MemoryStorage } from "./fakeStorage";

// Network and storage boundaries; App, notice, controller and client stay real.
const sockets: Socket[] = [];
class Socket implements WebSocketLike {
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onclose: ((event: { code: number }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  readonly sent: Record<string, unknown>[] = [];
  closed = false;
  constructor() {
    sockets.push(this);
  }
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {
    this.closed = true;
    this.onclose?.({ code: 1000 });
  }
  receive(frame: unknown) {
    this.onmessage?.({ data: JSON.stringify(frame) });
  }
}
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const session = {
  session_token: fixtures.registration_responses.create_room.session_token,
  room_code: fixtures.registration_responses.create_room.room_code,
  player_id: fixtures.registration_responses.create_room.player_id,
};
const controllers: AppUpdates[] = [];
const originalStorage = Object.getOwnPropertyDescriptor(
  window,
  "localStorage",
)!;

function mount(storage: Storage = new MemoryStorage()) {
  Object.defineProperty(window, "localStorage", {
    configurable: true,
    value: storage,
  });
  let callbacks!: Parameters<RegisterUpdates>[0];
  const apply = vi.fn<(reloadPage?: boolean) => Promise<void>>(
    async () => undefined,
  );
  const register: RegisterUpdates = (options) => {
    callbacks = options;
    return apply;
  };
  const reload = vi.fn();
  const updates = createAppUpdates({
    register,
    reload,
    lifecycle: {
      visible: () => true,
      online: () => true,
      subscribe: () => () => {},
    },
  });
  controllers.push(updates);
  updates.start();
  const requests: Array<{
    body: Record<string, unknown>;
    answer: (response: Response) => void;
    fail: (error: Error) => void;
  }> = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string | URL | Request, init?: RequestInit) => {
      if (String(url) === "/api/health")
        return Promise.resolve(json({ status: "ok" }));
      return new Promise<Response>((answer, fail) =>
        requests.push({ body: JSON.parse(String(init?.body)), answer, fail }),
      );
    }),
  );
  render(<App updates={updates} />);
  const ready = () => act(() => callbacks.onNeedRefresh?.());
  const activate = () => act(() => callbacks.onNeedReload?.());
  const registerRoom = async () => {
    fireEvent.change(screen.getByLabelText("Display name"), {
      target: { value: "Ada" },
    });
    click("Create room");
    const request = requests[requests.length - 1];
    await act(async () =>
      request.answer(
        json(
          {
            ...fixtures.registration_responses.create_room,
            command_id: request.body.command_id,
          },
          201,
        ),
      ),
    );
    const socket = sockets[sockets.length - 1];
    act(() => {
      socket.onopen?.({});
      socket.receive({
        ...fixtures.events.accepted_lobby,
        command_id: socket.sent[0].command_id,
      });
      socket.receive(fixtures.events.lobby);
    });
    return socket;
  };
  return {
    updates,
    storage,
    requests,
    apply,
    reload,
    ready,
    activate,
    registerRoom,
  };
}
const click = (name: string) =>
  act(() => screen.getByRole("button", { name }).click());
const updateButton = () =>
  screen.getByRole("button", { name: "Reload to update" }) as HTMLButtonElement;

beforeEach(() => {
  vi.useFakeTimers();
  sockets.length = 0;
  window.history.replaceState(null, "", "/");
  vi.stubGlobal("WebSocket", Socket);
});
afterEach(() => {
  cleanup();
  for (const controller of controllers.splice(0)) controller.stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  Object.defineProperty(window, "localStorage", originalStorage);
});

describe("safe update actions through the real app", () => {
  it("keeps the notice across screens, blocks registration and recoverable mutations, and preserves stored credentials", async () => {
    const h = mount();
    expect(screen.queryByText("Update available")).toBeNull();
    h.ready();
    screen.getByText("Update available");
    fireEvent.change(screen.getByLabelText("Display name"), {
      target: { value: "Ada" },
    });
    click("Create room");
    expect(updateButton().disabled).toBe(true);
    click("Reload to update");
    expect(h.apply).not.toHaveBeenCalled();

    // Registration timeout ends the attempt; late responses cannot create a seat.
    await act(async () => vi.advanceTimersByTimeAsync(10_000));
    expect(updateButton().disabled).toBe(false);
    expect(
      (screen.getByLabelText("Display name") as HTMLInputElement).value,
    ).toBe("Ada");
    click("Create room");
    expect(updateButton().disabled).toBe(true);
    await act(async () => h.requests[1].fail(new Error("network unavailable")));
    expect(updateButton().disabled).toBe(false);

    const socket = await h.registerRoom();
    screen.getByText("Update available");
    expect(updateButton().disabled).toBe(false);
    expect(JSON.parse(h.storage.getItem(SessionStorageKey)!)).toEqual(session);
    click("Mark ready");
    const mutation = socket.sent.find((frame) => frame.type === "set_ready")!;
    expect(updateButton().disabled).toBe(true);
    await act(async () => vi.advanceTimersByTimeAsync(5_000));
    act(() => {
      socket.receive({
        ...fixtures.events.accepted_lobby,
        command_id: "unrelated-result",
      });
      socket.receive({
        ...fixtures.events.lobby,
        state: { ...fixtures.events.lobby.state, room_revision: 6 },
      });
    });
    expect(updateButton().disabled).toBe(true);
    expect(h.reload).not.toHaveBeenCalled();
    act(() =>
      socket.receive({
        ...fixtures.events.accepted_lobby,
        command_id: mutation.command_id,
      }),
    );
    expect(updateButton().disabled).toBe(false);
    click("Reload to update");
    expect(h.reload).not.toHaveBeenCalled();
    h.activate();
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(h.reload).toHaveBeenCalledTimes(1);
    expect(JSON.parse(h.storage.getItem(SessionStorageKey)!)).toEqual(session);
    expect(h.requests).toHaveLength(3);
  });

  it("revokes entry consent for a new memory seat, then warns and requires separate confirmation while Cancel preserves play", async () => {
    const h = mount(new FaultyStorage(["setItem"]));
    h.ready();
    click("Reload to update"); // No seat exists when this consent is given.
    expect(h.apply).toHaveBeenCalledTimes(1);
    const socket = await h.registerRoom();
    // Registration has finished, so pending-work flags alone are insufficient:
    // the earlier action never consented to losing this newly acquired seat.
    h.activate();
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(h.reload).not.toHaveBeenCalled();
    expect(socket.closed).toBe(false);

    click("Reload to update");
    expect(screen.getByText(/reload.*los.*seat/i)).toBeTruthy();
    expect(h.apply).toHaveBeenCalledTimes(1);
    expect(h.reload).not.toHaveBeenCalled();
    click("Cancel");
    expect(screen.queryByRole("button", { name: "Reload anyway" })).toBeNull();
    screen.getByText("Update available");
    expect(socket.closed).toBe(false);
    expect(sockets).toHaveLength(1);
    expect(h.requests).toHaveLength(1);
    expect(h.reload).not.toHaveBeenCalled();
    click("Reload to update");
    click("Reload anyway");
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(h.reload).toHaveBeenCalledTimes(1);
    h.activate();
    expect(h.reload).toHaveBeenCalledTimes(1);
  });

  it("uses fresh app safety when a mutation begins after update consent and requires another action after resolution", async () => {
    const h = mount();
    const socket = await h.registerRoom();
    h.ready();
    click("Reload to update");
    click("Mark ready");
    const mutation = socket.sent.find((frame) => frame.type === "set_ready")!;
    h.activate();
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(h.reload).not.toHaveBeenCalled();
    expect(updateButton().disabled).toBe(true);
    act(() =>
      socket.receive({
        ...fixtures.events.accepted_lobby,
        command_id: mutation.command_id,
      }),
    );
    expect(updateButton().disabled).toBe(false);
    expect(h.reload).not.toHaveBeenCalled();
    click("Reload to update");
    await act(async () => vi.advanceTimersByTimeAsync(0));
    expect(h.reload).toHaveBeenCalledTimes(1);
  });
});
