import type { AppearanceController } from '../appearance/controller'
import type { ClientSnapshot } from '../net/client'

export type TelegramEventName = 'activated' | 'deactivated'

export interface TelegramWebAppInitDataUnsafe {
  readonly start_param?: unknown
  readonly auth_date?: unknown
}

export interface TelegramWebApp {
  readonly initData?: unknown
  readonly initDataUnsafe?: TelegramWebAppInitDataUnsafe
  readonly isActive?: boolean
  isVersionAtLeast?: (version: string) => boolean
  ready?: () => void
  expand?: () => void
  disableVerticalSwipes?: () => void
  setHeaderColor?: (color: string) => void
  setBackgroundColor?: (color: string) => void
  setBottomBarColor?: (color: string) => void
  enableClosingConfirmation?: () => void
  disableClosingConfirmation?: () => void
  onEvent?: (eventType: TelegramEventName, handler: () => void) => void
  offEvent?: (eventType: TelegramEventName, handler: () => void) => void
}

export interface TelegramActivationHandlers {
  onActivated: () => void
  onDeactivated: () => void
}

export interface TelegramAdapter {
  isTelegram(): boolean
  getInitData(): string | null
  getStartParam(): string | null
  getAuthDate(): number | null
  start(): void
  isActive(): boolean
  applyThemeColor(hex: string): void
  setClosingConfirmation(enabled: boolean): void
  subscribeActivation(handlers: TelegramActivationHandlers): () => void
}

export interface CreateTelegramAdapterOptions {
  webApp?: TelegramWebApp | null
  getWebApp?: () => TelegramWebApp | null | undefined
}

const HexColorPattern = /^#[0-9a-fA-F]{6}$/
const MinVersionBackgroundColor = '6.1'
const MinVersionClosingConfirmation = '6.2'
const MinVersionHeaderHexColor = '6.9'
const MinVersionDisableVerticalSwipes = '7.7'
const MinVersionBottomBarColor = '7.10'
const MinVersionActivationEvents = '8.0'

function readGlobalWebApp(): TelegramWebApp | null | undefined {
  try {
    return (globalThis as { Telegram?: { WebApp?: TelegramWebApp } }).Telegram
      ?.WebApp
  } catch {
    return undefined
  }
}

function supportsVersion(app: TelegramWebApp, minVersion?: string): boolean {
  if (minVersion === undefined) {
    return true
  }
  if (typeof app.isVersionAtLeast !== 'function') {
    return true
  }
  try {
    return Boolean(app.isVersionAtLeast(minVersion))
  } catch {
    return false
  }
}

function invokeSafe(
  app: TelegramWebApp,
  minVersion: string | undefined,
  call: () => void,
): void {
  if (!supportsVersion(app, minVersion)) {
    return
  }
  try {
    call()
  } catch {
    // WebView bridge errors must never disrupt gameplay.
  }
}

export function createTelegramAdapter(
  options: CreateTelegramAdapterOptions = {},
): TelegramAdapter {
  const resolveWebApp =
    options.getWebApp ??
    ('webApp' in options ? () => options.webApp : readGlobalWebApp)

  let lastThemeColor: string | null = null
  let closingConfirmation: boolean | null = null

  function activeWebApp(): TelegramWebApp | null {
    try {
      const app = resolveWebApp()
      if (app && typeof app.initData === 'string' && app.initData !== '') {
        return app
      }
    } catch {
      // Host globals can throw in restricted environments.
    }
    return null
  }

  return {
    isTelegram(): boolean {
      return activeWebApp() !== null
    },
    getInitData(): string | null {
      const app = activeWebApp()
      if (app === null || typeof app.initData !== 'string') {
        return null
      }
      return app.initData
    },
    getStartParam(): string | null {
      const app = activeWebApp()
      if (app === null) {
        return null
      }
      try {
        const raw = app.initDataUnsafe?.start_param
        return typeof raw === 'string' && raw !== '' ? raw : null
      } catch {
        return null
      }
    },
    getAuthDate(): number | null {
      const app = activeWebApp()
      if (app === null) {
        return null
      }
      try {
        const raw = app.initDataUnsafe?.auth_date
        if (typeof raw === 'number' && Number.isFinite(raw)) {
          return raw
        }
        if (typeof raw === 'string' && /^\d+$/.test(raw)) {
          const parsed = Number(raw)
          return Number.isFinite(parsed) ? parsed : null
        }
        return null
      } catch {
        return null
      }
    },
    start(): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, undefined, () => app.ready?.())
      invokeSafe(app, undefined, () => app.expand?.())
      invokeSafe(app, MinVersionDisableVerticalSwipes, () =>
        app.disableVerticalSwipes?.(),
      )
    },
    isActive(): boolean {
      const app = activeWebApp()
      if (app === null) {
        return true
      }
      try {
        return typeof app.isActive === 'boolean' ? app.isActive : true
      } catch {
        return true
      }
    },
    applyThemeColor(hex: string): void {
      const app = activeWebApp()
      if (app === null || !HexColorPattern.test(hex)) {
        return
      }
      if (lastThemeColor === hex) {
        return
      }
      lastThemeColor = hex
      invokeSafe(app, MinVersionHeaderHexColor, () => app.setHeaderColor?.(hex))
      invokeSafe(app, MinVersionBackgroundColor, () =>
        app.setBackgroundColor?.(hex),
      )
      invokeSafe(app, MinVersionBottomBarColor, () =>
        app.setBottomBarColor?.(hex),
      )
    },
    setClosingConfirmation(enabled: boolean): void {
      const app = activeWebApp()
      if (app === null || closingConfirmation === enabled) {
        return
      }
      closingConfirmation = enabled
      if (enabled) {
        invokeSafe(app, MinVersionClosingConfirmation, () =>
          app.enableClosingConfirmation?.(),
        )
      } else {
        invokeSafe(app, MinVersionClosingConfirmation, () =>
          app.disableClosingConfirmation?.(),
        )
      }
    },
    subscribeActivation(handlers: TelegramActivationHandlers): () => void {
      const app = activeWebApp()
      if (
        app === null ||
        !supportsVersion(app, MinVersionActivationEvents) ||
        typeof app.onEvent !== 'function'
      ) {
        return () => {}
      }
      const onActivated = () => handlers.onActivated()
      const onDeactivated = () => handlers.onDeactivated()
      invokeSafe(app, MinVersionActivationEvents, () =>
        app.onEvent?.('activated', onActivated),
      )
      invokeSafe(app, MinVersionActivationEvents, () =>
        app.onEvent?.('deactivated', onDeactivated),
      )
      let unsubscribed = false
      return () => {
        if (unsubscribed) {
          return
        }
        unsubscribed = true
        invokeSafe(app, MinVersionActivationEvents, () =>
          app.offEvent?.('activated', onActivated),
        )
        invokeSafe(app, MinVersionActivationEvents, () =>
          app.offEvent?.('deactivated', onDeactivated),
        )
      }
    },
  }
}

export function isActiveIncompleteGame(snapshot: ClientSnapshot): boolean {
  return (
    (snapshot.status === 'ready' || snapshot.status === 'reconnecting') &&
    snapshot.room !== null &&
    snapshot.room.started &&
    snapshot.room.game !== null &&
    !snapshot.room.game.complete
  )
}

export interface SyncTelegramThemeOptions {
  root?: HTMLElement
  getComputedStyle?: typeof window.getComputedStyle
}

export function applyTelegramThemeColor(
  adapter: TelegramAdapter,
  options: SyncTelegramThemeOptions = {},
): void {
  if (!adapter.isTelegram()) {
    return
  }
  try {
    const root =
      options.root ??
      (typeof document === 'undefined' ? undefined : document.documentElement)
    const readStyle =
      options.getComputedStyle ??
      (typeof window === 'undefined' ? undefined : window.getComputedStyle)
    if (!root || !readStyle) {
      return
    }
    const pageBg = readStyle(root).getPropertyValue('--color-page-bg').trim()
    adapter.applyThemeColor(pageBg)
  } catch {
    // Computed style lookup can fail in non-DOM environments.
  }
}

export function syncTelegramTheme(
  adapter: TelegramAdapter,
  appearance: AppearanceController,
  options: SyncTelegramThemeOptions = {},
): () => void {
  if (!adapter.isTelegram()) {
    return () => {}
  }
  const apply = () => applyTelegramThemeColor(adapter, options)
  apply()
  return appearance.subscribe(apply)
}
