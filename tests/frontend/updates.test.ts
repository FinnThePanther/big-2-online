// @vitest-environment jsdom
import { createAppUpdates } from "../../frontend/src/updates/controller";
import type {
  AppUpdates,
  RegisterUpdates,
  UpdateLifecycle,
} from "../../frontend/src/updates/controller";

// Browser/helper boundaries only. The real controller owns checks and consent.
class Worker extends EventTarget {
  state: ServiceWorkerState = "activated";
  scriptURL = "https://game.example/sw.js";
  postMessage = vi.fn();
}

function deferred() {
  let resolve!: () => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<void>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

function harness() {
  const listeners = new Set<() => void>();
  const page = { visible: true, online: true };
  const lifecycle: UpdateLifecycle = {
    visible: () => page.visible,
    online: () => page.online,
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  const registration = Object.assign(new EventTarget(), {
    active: new Worker(),
    waiting: null as Worker | null,
    installing: null as Worker | null,
    update: vi.fn<() => Promise<void>>(async () => undefined),
  });
  const attempts: Parameters<RegisterUpdates>[0][] = [];
  const apply = vi.fn<(reloadPage?: boolean) => Promise<void>>(
    async () => undefined,
  );
  const register: RegisterUpdates = vi.fn((callbacks) => {
    attempts.push(callbacks);
    return apply;
  });
  const reload = vi.fn();
  const updates = createAppUpdates({ register, lifecycle, reload });
  controllers.push(updates);
  const callbacks = () => attempts[attempts.length - 1];
  const registered = () =>
    callbacks().onRegisteredSW?.(
      "/sw.js",
      registration as unknown as ServiceWorkerRegistration,
    );
  const fire = () => {
    for (const listener of [...listeners]) listener();
  };
  const ready = () => {
    registration.waiting = new Worker();
    registration.waiting.state = "installed";
    callbacks().onNeedRefresh?.();
  };
  // Activation removes a worker from waiting before the helper reports that
  // the page can reload. Keep all observable browser state consistent.
  const activate = () => {
    if (registration.waiting !== null) {
      registration.waiting.state = "activated";
      registration.active = registration.waiting;
      registration.waiting = null;
      container.controller = registration.active;
    }
    callbacks().onNeedReload?.();
  };
  return {
    updates,
    page,
    registration,
    attempts,
    register,
    apply,
    reload,
    callbacks,
    registered,
    fire,
    ready,
    activate,
    listeners,
  };
}

const controllers: AppUpdates[] = [];
let container: EventTarget & { controller: Worker | null };

beforeEach(() => {
  vi.useFakeTimers();
  container = Object.assign(new EventTarget(), { controller: new Worker() });
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: container,
  });
});

afterEach(() => {
  for (const controller of controllers.splice(0)) controller.stop();
  vi.useRealTimers();
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, "serviceWorker");
});

describe("app update checks", () => {
  it("checks at startup and five visible online minutes, resumes immediately, and never overlaps checks or installation", async () => {
    const h = harness();
    h.updates.start();
    h.registered();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.registration.update).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(299_999);
    expect(h.registration.update).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.registration.update).toHaveBeenCalledTimes(2);

    for (const unavailable of ["visible", "online"] as const) {
      h.page[unavailable] = false;
      h.fire();
      await vi.advanceTimersByTimeAsync(300_000);
      expect(h.registration.update).toHaveBeenCalledTimes(2);
      h.page[unavailable] = true;
    }
    const inFlight = deferred();
    h.registration.update.mockImplementationOnce(() => inFlight.promise);
    h.fire(); // visible / pageshow / online use this same lifecycle seam.
    h.fire();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(h.registration.update).toHaveBeenCalledTimes(3);
    inFlight.resolve();
    await vi.advanceTimersByTimeAsync(0);

    h.registration.installing = new Worker();
    h.registration.installing.state = "installing";
    h.fire();
    expect(h.registration.update).toHaveBeenCalledTimes(3);
    h.registration.installing = null;
    h.fire();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.registration.update).toHaveBeenCalledTimes(4);
    expect(h.reload).not.toHaveBeenCalled();
  });

  it("re-registers after registration failure and retries failed checks without claiming an update", async () => {
    const h = harness();
    h.updates.start();
    h.callbacks().onRegisterError?.(new Error("registration offline"));
    expect(h.updates.getSnapshot().ready).toBe(false);
    h.fire();
    expect(h.attempts).toHaveLength(2);
    h.registration.update.mockRejectedValueOnce(new Error("download offline"));
    h.registered();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.updates.getSnapshot().ready).toBe(false);
    expect(h.reload).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(300_000);
    expect(h.registration.update).toHaveBeenCalledTimes(2);
    h.ready();
    expect(h.updates.getSnapshot().ready).toBe(true);
  });

  it("does not announce initial installation, announces a ready update, and keeps it through later check failures", async () => {
    container.controller = null;
    const h = harness();
    h.registration.active = new Worker();
    h.updates.start();
    h.registered();
    await vi.advanceTimersByTimeAsync(0);
    container.controller = h.registration.active;
    container.dispatchEvent(new Event("controllerchange"));
    const installed = h.updates.getSnapshot();
    expect(installed.ready).toBe(false);
    expect(h.updates.getSnapshot()).toBe(installed);
    expect(h.reload).not.toHaveBeenCalled();

    h.ready();
    const ready = h.updates.getSnapshot();
    expect(ready.ready).toBe(true);
    expect(h.updates.getSnapshot()).toBe(ready);
    h.registration.update.mockRejectedValueOnce(new Error("offline"));
    h.fire();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.updates.getSnapshot().ready).toBe(true);
    expect(h.reload).not.toHaveBeenCalled();
  });
});

describe("per-window update consent", () => {
  it("shared activation reloads only the consenting window and a stale window can consent later exactly once", async () => {
    const first = harness();
    const second = harness();
    for (const h of [first, second]) {
      h.updates.start();
      h.registered();
    }
    first.ready();
    second.page.visible = false;
    await vi.advanceTimersByTimeAsync(0);
    first.updates.requestReload(() => true);
    first.updates.requestReload(() => true);
    expect(first.apply).toHaveBeenCalledTimes(1);
    expect(first.reload).not.toHaveBeenCalled();
    // The suspended window misses worker events; resume must reconcile the
    // browser's controller identity before any activation callback is delivered.
    container.controller = new Worker();
    first.activate();
    await vi.advanceTimersByTimeAsync(0);
    expect(first.reload).toHaveBeenCalledTimes(1);
    expect(second.reload).not.toHaveBeenCalled();
    expect(second.updates.getSnapshot().ready).toBe(false);
    second.page.visible = true;
    second.fire();
    await vi.advanceTimersByTimeAsync(0);
    expect(second.updates.getSnapshot().ready).toBe(true);
    expect(second.reload).not.toHaveBeenCalled();
    // Even a delayed shared activation event must preserve local consent.
    container.dispatchEvent(new Event("controllerchange"));
    second.activate();
    expect(second.reload).not.toHaveBeenCalled();
    second.updates.requestReload(() => true);
    await vi.advanceTimersByTimeAsync(0);
    expect(second.reload).toHaveBeenCalledTimes(1);
    second.activate();
    first.activate();
    first.updates.requestReload(() => true);
    second.updates.requestReload(() => true);
    expect(first.reload).toHaveBeenCalledTimes(1);
    expect(second.reload).toHaveBeenCalledTimes(1);
  });

  it("activates the latest waiting build even after an earlier external activation", async () => {
    const h = harness();
    h.updates.start();
    h.registered();
    await vi.advanceTimersByTimeAsync(0);

    // This page still runs A after another window activates B.
    const buildB = new Worker();
    h.registration.active = buildB;
    container.controller = buildB;
    container.dispatchEvent(new Event("controllerchange"));
    expect(h.updates.getSnapshot().ready).toBe(true);
    expect(h.reload).not.toHaveBeenCalled();

    // C installs before this window consents. One action must activate C,
    // rather than reload into B and make the player accept C separately.
    h.ready();
    const buildC = h.registration.waiting!;
    h.updates.requestReload(() => true);
    expect(h.apply).toHaveBeenCalledTimes(1);
    expect(h.reload).not.toHaveBeenCalled();

    h.registration.waiting = null;
    h.registration.active = buildC;
    buildC.state = "activated";
    container.controller = buildC;
    container.dispatchEvent(new Event("controllerchange"));
    h.activate();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.reload).toHaveBeenCalledTimes(1);
    h.activate();
    h.updates.requestReload(() => true);
    expect(h.reload).toHaveBeenCalledTimes(1);
  });

  it("revokes consent if work becomes unsafe during activation and requires a fresh safe action", async () => {
    const h = harness();
    h.updates.start();
    h.registered();
    h.ready();
    let safe = true;
    h.updates.requestReload(() => safe);
    safe = false;
    h.activate();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.reload).not.toHaveBeenCalled();
    expect(h.updates.getSnapshot()).toMatchObject({
      ready: true,
      applying: false,
    });
    safe = true;
    h.fire();
    h.activate();
    expect(h.reload).not.toHaveBeenCalled();
    h.updates.requestReload(() => safe);
    await vi.advanceTimersByTimeAsync(0);
    expect(h.reload).toHaveBeenCalledTimes(1);
  });

  it("makes failed or stalled activation retryable and revokes the expired consent", async () => {
    const h = harness();
    h.updates.start();
    h.registered();
    h.ready();
    h.apply.mockRejectedValueOnce(new Error("activation failed"));
    h.updates.requestReload(() => true);
    await vi.advanceTimersByTimeAsync(0);
    expect(h.updates.getSnapshot()).toMatchObject({
      ready: true,
      applying: false,
      error: expect.any(String),
    });
    expect(h.reload).not.toHaveBeenCalled();

    // A resolved helper promise does not prove the worker activated. A stalled
    // attempt must unlock retry by 30 seconds and expire this window's consent.
    h.updates.requestReload(() => true);
    await vi.advanceTimersByTimeAsync(30_000);
    expect(h.updates.getSnapshot()).toMatchObject({
      ready: true,
      applying: false,
      error: expect.any(String),
    });
    expect(h.reload).not.toHaveBeenCalled();
    h.activate();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.reload).not.toHaveBeenCalled();

    h.updates.requestReload(() => true);
    await vi.advanceTimersByTimeAsync(0);
    expect(h.reload).toHaveBeenCalledTimes(1);
  });

  it("starts idempotently and stopping cancels checks and late reload callbacks", async () => {
    const h = harness();
    h.updates.start();
    h.updates.start();
    expect(h.attempts).toHaveLength(1);
    expect(h.listeners.size).toBe(1);
    h.registered();
    await vi.advanceTimersByTimeAsync(0);
    h.ready();
    h.updates.requestReload(() => true);
    h.updates.stop();
    expect(h.listeners.size).toBe(0);
    h.activate();
    container.controller = new Worker();
    container.dispatchEvent(new Event("controllerchange"));
    await vi.advanceTimersByTimeAsync(600_000);
    expect(h.registration.update).toHaveBeenCalledTimes(1);
    expect(h.reload).not.toHaveBeenCalled();
  });
});
