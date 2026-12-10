export const TelegramScriptUrl = 'https://telegram.org/js/telegram-web-app.js'
export const TelegramScriptTimeoutMs = 3000
export const TelegramInitParamsStorageKey = '__telegram__initParams'

const TelegramLaunchParamKeys = [
  'tgWebAppData',
  'tgWebAppVersion',
  'tgWebAppPlatform',
  'tgWebAppStartParam',
] as const

export interface TelegramWindowLike {
  Telegram?: {
    WebApp?: {
      initData?: unknown
    }
  }
  TelegramWebviewProxy?: unknown
  location?: {
    hash?: string
    search?: string
  }
  sessionStorage?: Pick<Storage, 'getItem'>
}

function hasTelegramParam(raw: string | undefined): boolean {
  if (!raw) {
    return false
  }
  const normalized = raw.replace(/^[#?]+/, '')
  if (normalized === '') {
    return false
  }
  const params = new URLSearchParams(normalized)
  return TelegramLaunchParamKeys.some((key) => params.has(key))
}

function defaultWindow(): TelegramWindowLike | undefined {
  return typeof window === 'undefined'
    ? undefined
    : (window as unknown as TelegramWindowLike)
}

export function hasTelegramLaunchHint(
  win: TelegramWindowLike | undefined = defaultWindow(),
): boolean {
  if (!win) {
    return false
  }
  try {
    const initData = win.Telegram?.WebApp?.initData
    if (typeof initData === 'string' && initData !== '') {
      return true
    }
  } catch {
    // Host globals can throw in restricted WebViews.
  }
  if (
    hasTelegramParam(win.location?.hash) ||
    hasTelegramParam(win.location?.search)
  ) {
    return true
  }
  if (
    win.TelegramWebviewProxy !== undefined &&
    win.TelegramWebviewProxy !== null
  ) {
    return true
  }
  try {
    const stored = win.sessionStorage?.getItem(TelegramInitParamsStorageKey)
    if (typeof stored === 'string' && stored !== '') {
      return true
    }
  } catch {
    // Storage access can throw when disabled or partitioned.
  }
  return false
}

export function needsTelegramScript(
  win: TelegramWindowLike | undefined = defaultWindow(),
): boolean {
  if (!win || !hasTelegramLaunchHint(win)) {
    return false
  }
  try {
    return win.Telegram?.WebApp === undefined
  } catch {
    return false
  }
}

export interface LoadTelegramScriptOptions {
  win?: TelegramWindowLike
  doc?: Document
  timeoutMs?: number
  scriptUrl?: string
}

// Injects the official Telegram WebApp SDK only when launch hints exist and
// WebApp is not already loaded. Resolves false on error or timeout so startup
// falls back safely to standalone web mode.
export function loadTelegramScript(
  options: LoadTelegramScriptOptions = {},
): Promise<boolean> {
  const win = options.win ?? defaultWindow()
  if (!hasTelegramLaunchHint(win)) {
    return Promise.resolve(false)
  }
  if (!needsTelegramScript(win)) {
    return Promise.resolve(true)
  }
  const doc =
    options.doc ?? (typeof document === 'undefined' ? undefined : document)
  const parent = doc?.head ?? doc?.documentElement
  if (!doc || !parent) {
    return Promise.resolve(false)
  }
  const timeoutMs = options.timeoutMs ?? TelegramScriptTimeoutMs
  const scriptUrl = options.scriptUrl ?? TelegramScriptUrl

  return new Promise<boolean>((resolve) => {
    const script = doc.createElement('script')
    script.src = scriptUrl
    let settled = false
    const finish = (loaded: boolean) => {
      if (settled) {
        return
      }
      settled = true
      clearTimeout(timer)
      script.removeEventListener('load', onLoad)
      script.removeEventListener('error', onError)
      resolve(loaded)
    }
    const onLoad = () => finish(true)
    const onError = () => finish(false)
    const timer = setTimeout(() => finish(false), timeoutMs)
    script.addEventListener('load', onLoad)
    script.addEventListener('error', onError)
    try {
      parent.appendChild(script)
    } catch {
      finish(false)
    }
  })
}
