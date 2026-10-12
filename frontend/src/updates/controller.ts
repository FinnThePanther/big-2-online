export interface UpdateSnapshot {
  ready: boolean
  applying: boolean
  error: string | null
}

export interface UpdateLifecycle {
  visible(): boolean
  online(): boolean
  subscribe(listener: () => void): () => void
}

export type RegisterUpdates = (options: {
  immediate: true
  onNeedRefresh: () => void
  onNeedReload: () => void
  onRegisteredSW: (
    url: string,
    registration: ServiceWorkerRegistration | undefined,
  ) => void
  onRegisterError: (error: unknown) => void
}) => (reloadPage?: boolean) => Promise<void>

export interface AppUpdates {
  start(): void
  stop(): void
  subscribe(listener: () => void): () => void
  getSnapshot(): UpdateSnapshot
  requestReload(canReload: () => boolean): void
}

const browserLifecycle: UpdateLifecycle = {
  visible: () => document.visibilityState === 'visible',
  online: () => navigator.onLine,
  subscribe(listener) {
    const visible = () => {
      if (document.visibilityState === 'visible') listener()
    }
    document.addEventListener('visibilitychange', visible)
    window.addEventListener('pageshow', listener)
    window.addEventListener('online', listener)
    return () => {
      document.removeEventListener('visibilitychange', visible)
      window.removeEventListener('pageshow', listener)
      window.removeEventListener('online', listener)
    }
  },
}

export function createAppUpdates({
  register,
  lifecycle = browserLifecycle,
  reload = () => window.location.reload(),
}: {
  register: RegisterUpdates
  lifecycle?: UpdateLifecycle
  reload?: () => void
}): AppUpdates {
  let snapshot: UpdateSnapshot = { ready: false, applying: false, error: null }
  const listeners = new Set<() => void>()
  let running = false
  let reloaded = false
  let attempt = 0
  let registering = false
  let checking = false
  let registration: ServiceWorkerRegistration | undefined
  let apply: ReturnType<RegisterUpdates> | undefined
  let observedController: ServiceWorker | null = null
  let activeUpdate = false
  let consent: (() => boolean) | undefined
  let reloadAttempt = 0
  let interval: ReturnType<typeof setInterval> | undefined
  let applicationTimeout: ReturnType<typeof setTimeout> | undefined
  let unsubscribeLifecycle: (() => void) | undefined
  let removeRegistrationListeners: (() => void) | undefined
  let serviceWorkers: ServiceWorkerContainer | undefined

  function publish(next: Partial<UpdateSnapshot>) {
    const value = { ...snapshot, ...next }
    if (
      value.ready === snapshot.ready &&
      value.applying === snapshot.applying &&
      value.error === snapshot.error
    )
      return
    snapshot = value
    for (const listener of listeners) listener()
  }

  function clearConsent() {
    ++reloadAttempt
    consent = undefined
    clearTimeout(applicationTimeout)
    applicationTimeout = undefined
  }

  function finishReload() {
    if (!running || reloaded || !consent) return
    const safe = consent()
    clearConsent()
    if (!safe) {
      publish({ applying: false })
      return
    }
    reloaded = true
    publish({ applying: false })
    reload()
  }

  function reconcileController() {
    if (!running) return
    const current = serviceWorkers?.controller ?? null
    if (!current || current === observedController) return
    // Taking control for the first time is an initial installation, not an update.
    if (observedController) {
      activeUpdate = true
      publish({ ready: true, error: null })
      finishReload()
    }
    observedController = current
  }

  function observeRegistration(value: ServiceWorkerRegistration) {
    removeRegistrationListeners?.()
    let installing: ServiceWorker | null = null
    const stateChanged = () => {
      if (!running) return
      if (installing?.state === 'redundant')
        publish({ error: 'Update download failed. It will be checked again.' })
      if (value.waiting && serviceWorkers?.controller)
        publish({ ready: true, error: null })
    }
    const updateFound = () => {
      installing?.removeEventListener('statechange', stateChanged)
      installing = value.installing
      installing?.addEventListener('statechange', stateChanged)
      stateChanged()
    }
    value.addEventListener('updatefound', updateFound)
    updateFound()
    removeRegistrationListeners = () => {
      value.removeEventListener('updatefound', updateFound)
      installing?.removeEventListener('statechange', stateChanged)
    }
  }

  function registerWorker() {
    registering = true
    const id = ++attempt
    const current = () => running && id === attempt
    const failed = () => {
      if (!current()) return
      ++attempt
      registering = false
      registration = undefined
      apply = undefined
      checking = false
      removeRegistrationListeners?.()
      removeRegistrationListeners = undefined
      clearConsent()
      publish({ applying: false, error: 'Update check failed. It will retry.' })
    }
    try {
      const helper = register({
        immediate: true,
        onNeedRefresh: () => {
          if (current()) publish({ ready: true, error: null })
        },
        onNeedReload: () => {
          if (!current()) return
          activeUpdate = true
          publish({ ready: true, error: null })
          finishReload()
        },
        onRegisteredSW: (_url, value) => {
          if (!current()) return
          if (!value) {
            failed()
            return
          }
          registering = false
          registration = value
          observeRegistration(value)
          check()
        },
        onRegisterError: failed,
      })
      if (current()) apply = helper
    } catch {
      failed()
    }
  }

  function check() {
    if (!running) return
    reconcileController()
    if (!lifecycle.visible() || !lifecycle.online()) return
    if (!registration) {
      if (!registering) registerWorker()
      return
    }
    if (checking || registration.installing) return
    checking = true
    const id = attempt
    const value = registration
    void Promise.resolve()
      .then(() => {
        if (running && id === attempt) return value.update()
      })
      .then(() => {
        if (
          running &&
          id === attempt &&
          snapshot.error === 'Update check failed. It will retry.'
        )
          publish({ error: null })
      })
      .catch(() => {
        if (running && id === attempt)
          publish({ error: 'Update check failed. It will retry.' })
      })
      .finally(() => {
        if (id === attempt) checking = false
      })
  }

  return {
    start() {
      if (running) return
      running = true
      serviceWorkers = navigator.serviceWorker
      observedController = serviceWorkers?.controller ?? null
      serviceWorkers?.addEventListener('controllerchange', reconcileController)
      unsubscribeLifecycle = lifecycle.subscribe(check)
      interval = setInterval(check, 300_000)
      check()
    },
    stop() {
      running = false
      ++attempt
      clearInterval(interval)
      clearConsent()
      unsubscribeLifecycle?.()
      removeRegistrationListeners?.()
      serviceWorkers?.removeEventListener(
        'controllerchange',
        reconcileController,
      )
      registration = undefined
      apply = undefined
      registering = false
      checking = false
      publish({ applying: false })
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    getSnapshot: () => snapshot,
    requestReload(canReload) {
      if (!running || reloaded || !snapshot.ready || snapshot.applying) return
      if (!canReload()) return
      consent = canReload
      const id = ++reloadAttempt
      publish({ applying: true, error: null })
      if (activeUpdate && !registration?.waiting) {
        finishReload()
        return
      }
      const fail = () => {
        if (!running || !consent || id !== reloadAttempt) return
        clearConsent()
        publish({
          applying: false,
          error: 'Update could not be applied. Try again.',
        })
      }
      // A worker can disappear or fail to activate without a helper rejection.
      applicationTimeout = setTimeout(fail, 30_000)
      if (!apply) {
        fail()
        return
      }
      try {
        void apply(false).catch(fail)
      } catch {
        fail()
      }
    },
  }
}
