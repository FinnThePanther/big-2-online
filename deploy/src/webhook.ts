export const TELEGRAM_WEBHOOK_PATH = '/api/telegram/webhook'
export const TELEGRAM_WEBHOOK_SECRET_HEADER = 'x-telegram-bot-api-secret-token'

// Matches the webhook route after percent-decoding so encoded paths such as
// /api/telegram/%77ebhook cannot bypass the Worker edge guard.
export function isTelegramWebhookPath(pathname: string): boolean {
  if (pathname === TELEGRAM_WEBHOOK_PATH) {
    return true
  }
  try {
    return decodeURIComponent(pathname) === TELEGRAM_WEBHOOK_PATH
  } catch {
    return false
  }
}

const encoder = new TextEncoder()

// Compares two secret strings in constant time regardless of input length by
// hashing both UTF-8 values with SHA-256 and comparing every digest byte.
export async function constantTimeSecretEqual(
  provided: string,
  expected: string,
): Promise<boolean> {
  const [providedDigest, expectedDigest] = await Promise.all([
    crypto.subtle.digest('SHA-256', encoder.encode(provided)),
    crypto.subtle.digest('SHA-256', encoder.encode(expected)),
  ])
  const left = new Uint8Array(providedDigest)
  const right = new Uint8Array(expectedDigest)
  let diff = 0
  for (let i = 0; i < left.length; i++) {
    diff |= left[i] ^ right[i]
  }
  return diff === 0
}

// Validates requests targeting /api/telegram/webhook at the Worker edge so
// unauthenticated or unsupported traffic cannot wake the container.
// Returns null when the request is allowed to forward to the Go backend.
export async function guardTelegramWebhookRequest(
  request: Request,
  secret: string | undefined,
): Promise<Response | null> {
  if (request.method !== 'POST') {
    return new Response('Method Not Allowed', {
      status: 405,
      headers: {
        Allow: 'POST',
        'Cache-Control': 'no-store',
      },
    })
  }
  if (!secret) {
    return new Response('Service Unavailable', {
      status: 503,
      headers: {
        'Cache-Control': 'no-store',
      },
    })
  }
  const provided = request.headers.get(TELEGRAM_WEBHOOK_SECRET_HEADER)
  if (provided === null || !(await constantTimeSecretEqual(provided, secret))) {
    return new Response('Unauthorized', {
      status: 401,
      headers: {
        'Cache-Control': 'no-store',
      },
    })
  }
  return null
}
