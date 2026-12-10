import type { AppearanceController } from '../appearance/controller'
import type { ClientSnapshot } from '../net/client'

export type TelegramEventName =
  'activated' | 'deactivated' | 'shareMessageSent' | 'shareMessageFailed'

export type TelegramShareOutcome = 'sent' | 'cancelled' | 'failed'

export type TelegramHapticImpactStyle =
  'light' | 'medium' | 'heavy' | 'rigid' | 'soft'

export type TelegramHapticNotificationType = 'error' | 'success' | 'warning'

export interface TelegramHapticFeedback {
  impactOccurred?: (style: TelegramHapticImpactStyle) => void
  notificationOccurred?: (type: TelegramHapticNotificationType) => void
  selectionChanged?: () => void
}

export interface TelegramBackButton {
  readonly isVisible?: boolean
  show?: () => void
  hide?: () => void
  onClick?: (callback: () => void) => void
  offClick?: (callback: () => void) => void
}

export interface TelegramWebAppInitDataUnsafe {
  readonly start_param?: unknown
  readonly auth_date?: unknown
}

export interface TelegramWebApp {
  readonly initData?: unknown
  readonly initDataUnsafe?: TelegramWebAppInitDataUnsafe
  readonly isActive?: boolean
  readonly HapticFeedback?: TelegramHapticFeedback
  readonly BackButton?: TelegramBackButton
  isVersionAtLeast?: (version: string) => boolean
  ready?: () => void
  expand?: () => void
  disableVerticalSwipes?: () => void
  setHeaderColor?: (color: string) => void
  setBackgroundColor?: (color: string) => void
  setBottomBarColor?: (color: string) => void
  enableClosingConfirmation?: () => void
  disableClosingConfirmation?: () => void
  shareMessage?: (msgId: string, callback?: (sent?: boolean) => void) => void
  openTelegramLink?: (url: string) => void
  onEvent?: (
    eventType: TelegramEventName,
    handler: (event?: unknown) => void,
  ) => void
  offEvent?: (
    eventType: TelegramEventName,
    handler: (event?: unknown) => void,
  ) => void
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
  canShareMessage(): boolean
  shareMessage(msgId: string): Promise<TelegramShareOutcome>
  openTelegramLink(url: string): boolean
  subscribeActivation(handlers: TelegramActivationHandlers): () => void
  hapticSelectionChanged(): void
  hapticImpact(style: TelegramHapticImpactStyle): void
  hapticNotification(type: TelegramHapticNotificationType): void
  showBackButton(): void
  hideBackButton(): void
  onBackButtonClick(handler: () => void): void
  offBackButtonClick(handler: () => void): void
}

export interface CreateTelegramAdapterOptions {
  webApp?: TelegramWebApp | null
  getWebApp?: () => TelegramWebApp | null | undefined
}

const HexColorPattern = /^#[0-9a-fA-F]{6}$/
const MinVersionBackgroundColor = '6.1'
const MinVersionHapticFeedback = '6.1'
const MinVersionBackButton = '6.1'
const MinVersionClosingConfirmation = '6.2'
const MinVersionHeaderHexColor = '6.9'
const MinVersionDisableVerticalSwipes = '7.7'
const MinVersionBottomBarColor = '7.10'
const MinVersionActivationEvents = '8.0'
const MinVersionShareMessage = '8.0'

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
    canShareMessage(): boolean {
      const app = activeWebApp()
      return (
        app !== null &&
        supportsVersion(app, MinVersionShareMessage) &&
        typeof app.shareMessage === 'function'
      )
    },
    shareMessage(msgId: string): Promise<TelegramShareOutcome> {
      const app = activeWebApp()
      if (
        app === null ||
        msgId === '' ||
        !supportsVersion(app, MinVersionShareMessage) ||
        typeof app.shareMessage !== 'function'
      ) {
        return Promise.resolve('failed')
      }
      return new Promise<TelegramShareOutcome>((resolve) => {
        let settled = false
        let failedReason: string | null = null
        let callbackResolvedFalse = false
        const canListen =
          typeof app.onEvent === 'function' &&
          typeof app.offEvent === 'function'

        const onSent = () => {
          finish('sent')
        }
        const onFailed = (event?: unknown) => {
          const reason =
            typeof event === 'object' &&
            event !== null &&
            'error' in event &&
            typeof (event as { error?: unknown }).error === 'string'
              ? (event as { error: string }).error
              : 'UNKNOWN_ERROR'
          failedReason = reason
          finish(reason === 'USER_DECLINED' ? 'cancelled' : 'failed')
        }
        const cleanup = () => {
          if (!canListen) {
            return
          }
          try {
            app.offEvent?.('shareMessageSent', onSent)
            app.offEvent?.('shareMessageFailed', onFailed)
          } catch {
            // Bridge cleanup errors must never disrupt gameplay.
          }
        }
        const finish = (outcome: TelegramShareOutcome) => {
          if (settled) {
            return
          }
          settled = true
          cleanup()
          resolve(outcome)
        }

        if (canListen) {
          try {
            app.onEvent?.('shareMessageSent', onSent)
            app.onEvent?.('shareMessageFailed', onFailed)
          } catch {
            // Fall back to callback-only settlement if event registration throws.
          }
        }

        try {
          app.shareMessage?.(msgId, (sent) => {
            if (sent === true) {
              finish('sent')
              return
            }
            if (failedReason !== null) {
              finish(failedReason === 'USER_DECLINED' ? 'cancelled' : 'failed')
              return
            }
            if (callbackResolvedFalse) {
              return
            }
            callbackResolvedFalse = true
            // Wait one microtask in case Telegram emits shareMessageFailed
            // synchronously right after invoking the callback with false.
            queueMicrotask(() => {
              if (settled) {
                return
              }
              finish(
                failedReason !== null && failedReason !== 'USER_DECLINED'
                  ? 'failed'
                  : 'cancelled',
              )
            })
          })
        } catch {
          finish('failed')
        }
      })
    },
    openTelegramLink(url: string): boolean {
      const app = activeWebApp()
      if (
        app === null ||
        url === '' ||
        typeof app.openTelegramLink !== 'function'
      ) {
        return false
      }
      try {
        app.openTelegramLink(url)
        return true
      } catch {
        return false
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
    hapticSelectionChanged(): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionHapticFeedback, () => {
        if (typeof app.HapticFeedback?.selectionChanged === 'function') {
          app.HapticFeedback.selectionChanged()
        }
      })
    },
    hapticImpact(style: TelegramHapticImpactStyle): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionHapticFeedback, () => {
        if (typeof app.HapticFeedback?.impactOccurred === 'function') {
          app.HapticFeedback.impactOccurred(style)
        }
      })
    },
    hapticNotification(type: TelegramHapticNotificationType): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionHapticFeedback, () => {
        if (typeof app.HapticFeedback?.notificationOccurred === 'function') {
          app.HapticFeedback.notificationOccurred(type)
        }
      })
    },
    showBackButton(): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionBackButton, () => {
        if (typeof app.BackButton?.show === 'function') {
          app.BackButton.show()
        }
      })
    },
    hideBackButton(): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionBackButton, () => {
        if (typeof app.BackButton?.hide === 'function') {
          app.BackButton.hide()
        }
      })
    },
    onBackButtonClick(handler: () => void): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionBackButton, () => {
        if (typeof app.BackButton?.onClick === 'function') {
          app.BackButton.onClick(handler)
        }
      })
    },
    offBackButtonClick(handler: () => void): void {
      const app = activeWebApp()
      if (app === null) {
        return
      }
      invokeSafe(app, MinVersionBackButton, () => {
        if (typeof app.BackButton?.offClick === 'function') {
          app.BackButton.offClick(handler)
        }
      })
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
