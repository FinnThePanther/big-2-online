export const PublicConfigTimeoutMs = 5000

export interface TelegramPublicConfig {
  botUsername: string
  appShortName: string
}

export interface FetchTelegramConfigOptions {
  fetch?: typeof fetch
  timeoutMs?: number
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

const TelegramIdentifierPattern = /^[A-Za-z0-9_]+$/

function validIdentifier(value: unknown): value is string {
  return typeof value === 'string' && TelegramIdentifierPattern.test(value)
}

export function parseTelegramPublicConfig(
  body: unknown,
): TelegramPublicConfig | null {
  if (!isObject(body)) {
    return null
  }
  const telegram = body.telegram
  if (telegram === null || !isObject(telegram)) {
    return null
  }
  if (
    !validIdentifier(telegram.bot_username) ||
    !validIdentifier(telegram.app_short_name)
  ) {
    return null
  }
  return {
    botUsername: telegram.bot_username,
    appShortName: telegram.app_short_name,
  }
}

// Fetches public Telegram Mini App identifiers from the backend.
// Returns null when Telegram is disabled, unreachable, or returns invalid data.
export function fetchTelegramConfig(
  options: FetchTelegramConfigOptions = {},
): Promise<TelegramPublicConfig | null> {
  const send = options.fetch ?? globalThis.fetch.bind(globalThis)
  const timeoutMs = options.timeoutMs ?? PublicConfigTimeoutMs
  const controller = new AbortController()

  const request = (async (): Promise<TelegramPublicConfig | null> => {
    try {
      const response = await send('/api/config', {
        method: 'GET',
        cache: 'no-store',
        headers: { Accept: 'application/json' },
        signal: controller.signal,
      })
      if (!response.ok) {
        return null
      }
      const body: unknown = await response.json().catch(() => null)
      return parseTelegramPublicConfig(body)
    } catch {
      return null
    }
  })()

  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<TelegramPublicConfig | null>((resolve) => {
    timer = setTimeout(() => {
      controller.abort()
      resolve(null)
    }, timeoutMs)
  })

  return Promise.race([request, timeout]).finally(() => clearTimeout(timer))
}
