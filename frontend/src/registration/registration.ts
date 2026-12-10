import {
  ErrAlreadyInRoom,
  ErrCommandIDConflict,
  ErrForbidden,
  ErrGameComplete,
  ErrGameMismatch,
  ErrGameNotComplete,
  ErrGameNotStarted,
  ErrInternal,
  ErrInvalidMessage,
  ErrInvalidPass,
  ErrInvalidPlay,
  ErrInvalidSession,
  ErrInvalidTelegramAuth,
  ErrNotYourTurn,
  ErrRoomFull,
  ErrRoomNotFound,
  ErrRoomNotReady,
  ErrRoomStarted,
  ErrStaleGameRevision,
  ErrStaleRoomRevision,
  ErrTelegramUnavailable,
  ErrUnknownCommand,
  ErrUnsupportedVersion,
  StatusRejected,
  TypeCommandResult,
  TypeCreatePracticeRoom,
  TypeCreateRoom,
  TypeJoinRoom,
  TypeSessionCreated,
  Version,
} from '../protocol/types'
import type { Difficulty, ErrorCode } from '../protocol/types'
import type { StoredSession } from '../session/session'

export const RegistrationTimeoutMs = 10000

export type RegistrationInput =
  | { type: 'create_room'; display_name: string }
  | {
      type: 'create_practice_room'
      display_name: string
      difficulty: Difficulty
    }
  | { type: 'join_room'; room_code: string; display_name: string }
export type RegistrationFailure = ErrorCode | 'network'
export type RegistrationOutcome =
  | { ok: true; session: StoredSession }
  | { ok: false; error: RegistrationFailure }
export interface RegistrationOptions {
  fetch?: typeof fetch
  timeoutMs?: number
}

export const knownErrorCodes: ReadonlySet<string> = new Set<ErrorCode>([
  ErrInvalidMessage,
  ErrUnsupportedVersion,
  ErrUnknownCommand,
  ErrInvalidSession,
  ErrRoomNotFound,
  ErrRoomFull,
  ErrRoomStarted,
  ErrForbidden,
  ErrRoomNotReady,
  ErrGameNotStarted,
  ErrGameComplete,
  ErrGameNotComplete,
  ErrNotYourTurn,
  ErrInvalidPlay,
  ErrInvalidPass,
  ErrStaleRoomRevision,
  ErrStaleGameRevision,
  ErrGameMismatch,
  ErrCommandIDConflict,
  ErrInvalidTelegramAuth,
  ErrAlreadyInRoom,
  ErrTelegramUnavailable,
  ErrInternal,
])

const registrationPaths: Record<RegistrationInput['type'], string> = {
  [TypeCreateRoom]: '/api/rooms',
  [TypeCreatePracticeRoom]: '/api/rooms/practice',
  [TypeJoinRoom]: '/api/rooms/join',
}

const internalError: RegistrationOutcome = { ok: false, error: ErrInternal }
const networkError: RegistrationOutcome = { ok: false, error: 'network' }

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value !== ''
}

function interpret(
  status: number,
  ok: boolean,
  body: unknown,
  commandID: string,
): RegistrationOutcome {
  if (!isObject(body)) {
    return internalError
  }
  if (status === 201) {
    if (
      body.version === Version &&
      body.type === TypeSessionCreated &&
      body.command_id === commandID &&
      nonEmptyString(body.session_token) &&
      nonEmptyString(body.room_code) &&
      nonEmptyString(body.player_id)
    ) {
      return {
        ok: true,
        session: {
          session_token: body.session_token,
          room_code: body.room_code,
          player_id: body.player_id,
        },
      }
    }
    return internalError
  }
  if (
    !ok &&
    body.type === TypeCommandResult &&
    body.status === StatusRejected
  ) {
    const code = isObject(body.error) ? body.error.code : undefined
    if (typeof code === 'string' && knownErrorCodes.has(code)) {
      return { ok: false, error: code as ErrorCode }
    }
  }
  return internalError
}

// Sends exactly one registration request and never retries. A response that
// arrives after the timeout is discarded, so it can never become a session.
export function register(
  input: RegistrationInput,
  options: RegistrationOptions = {},
): Promise<RegistrationOutcome> {
  const send = options.fetch ?? globalThis.fetch.bind(globalThis)
  const timeoutMs = options.timeoutMs ?? RegistrationTimeoutMs
  const commandID = crypto.randomUUID()
  const path = registrationPaths[input.type]
  const controller = new AbortController()

  const request = (async (): Promise<RegistrationOutcome> => {
    try {
      const response = await send(path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          version: Version,
          ...input,
          command_id: commandID,
        }),
        signal: controller.signal,
      })
      const body: unknown = await response.json().catch(() => null)
      return interpret(response.status, response.ok, body, commandID)
    } catch {
      return networkError
    }
  })()

  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<RegistrationOutcome>((resolve) => {
    timer = setTimeout(() => {
      controller.abort()
      resolve(networkError)
    }, timeoutMs)
  })

  return Promise.race([request, timeout]).finally(() => clearTimeout(timer))
}
