import {
  createAppUpdates,
  type AppUpdates,
  type RegisterUpdates,
} from '../updates/controller'
import {
  applyTelegramThemeColor,
  createTelegramAdapter,
  type TelegramAdapter,
  type TelegramWebApp,
} from './adapter'
import {
  loadTelegramScript,
  needsTelegramScript,
  type TelegramWindowLike,
} from './loader'

export interface StartAppRuntimeOptions {
  isProd: boolean
  registerSW: RegisterUpdates
  render: (deps: {
    updates: AppUpdates | null
    telegram: TelegramAdapter
  }) => void
  win?: TelegramWindowLike
  doc?: Document
  timeoutMs?: number
  getWebApp?: () => TelegramWebApp | null | undefined
}

// Runs Telegram conditional script loading (only when launch hints exist),
// applies Telegram WebView startup rules, skips PWA Service Worker updates
// inside Telegram, and mounts the React application.
export function startAppRuntime(options: StartAppRuntimeOptions): void {
  function mount() {
    const telegram = createTelegramAdapter(
      options.getWebApp ? { getWebApp: options.getWebApp } : {},
    )
    if (telegram.isTelegram()) {
      telegram.start()
      applyTelegramThemeColor(telegram)
    }
    const updates =
      options.isProd && !telegram.isTelegram()
        ? createAppUpdates({ register: options.registerSW })
        : null
    updates?.start()
    options.render({ updates, telegram })
  }

  if (needsTelegramScript(options.win)) {
    void loadTelegramScript({
      win: options.win,
      doc: options.doc,
      timeoutMs: options.timeoutMs,
    }).then(mount)
    return
  }

  mount()
}
