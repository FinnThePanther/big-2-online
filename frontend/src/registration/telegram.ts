import {
  ErrAlreadyInRoom,
  ErrInternal,
  ErrInvalidTelegramAuth,
  StatusAccepted,
  StatusRejected,
  TypeCommandResult,
  TypeSessionCreated,
  TypeTelegramCreatePracticeRoom,
  TypeTelegramCreateRoom,
  TypeTelegramJoinRoom,
  TypeTelegramLeaveRoom,
  TypeTelegramPrepareInvite,
  TypeTelegramSession,
  Version,
} from '../protocol/types'
import type { Difficulty, ErrorCode } from '../protocol/types'
import type { StoredSession } from '../session/session'
import {
  knownErrorCodes,
  RegistrationTimeoutMs,
  type RegistrationFailure,
  type RegistrationOptions,
} from './registration'

export interface TelegramConflictContext {
  room_code: string
  room_revision: number
  game_id: string | null
  game_revision: number | null
}

export type TelegramActionInput =
  | { type: typeof TypeTelegramCreateRoom }
  | { type: typeof TypeTelegramCreatePracticeRoom; difficulty: Difficulty }
  | { type: typeof TypeTelegramJoinRoom; room_code: string }

export type TelegramRegistrationOutcome =
  | { ok: true; session: StoredSession; reclaimed: boolean }
  | {
      ok: false
      error: typeof ErrAlreadyInRoom
      conflict: TelegramConflictContext
    }
  | { ok: false; error: Exclude<RegistrationFailure, typeof ErrAlreadyInRoom> }

export type TelegramSessionLookupOutcome =
  | { ok: true; session: StoredSession | null }
  | { ok: false; error: RegistrationFailure }

export type TelegramLeaveOutcome =
  { ok: true } | { ok: false; error: RegistrationFailure }

export type TelegramPrepareInviteOutcome =
  | { ok: true; prepared_message_id: string; expiration_date: number }
  | { ok: false; error: RegistrationFailure }

const telegramActionPaths: Record<TelegramActionInput['type'], string> = {
  [TypeTelegramCreateRoom]: '/api/telegram/rooms',
  [TypeTelegramCreatePracticeRoom]: '/api/telegram/rooms/practice',
  [TypeTelegramJoinRoom]: '/api/telegram/rooms/join',
}

const TelegramSessionPath = '/api/telegram/session'
const TelegramLeavePath = '/api/telegram/session/leave'
const TelegramInvitePath = '/api/telegram/rooms/invite'

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value !== ''
}

function positiveInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1
}

function parseRejectedCode(body: Record<string, unknown>): ErrorCode | null {
  if (body.type !== TypeCommandResult || body.status !== StatusRejected) {
    return null
  }
  const code = isObject(body.error) ? body.error.code : undefined
  if (typeof code === 'string' && knownErrorCodes.has(code)) {
    return code as ErrorCode
  }
  return null
}

function parseConflictContext(
  body: Record<string, unknown>,
): TelegramConflictContext | null {
  if (!nonEmptyString(body.room_code) || !positiveInteger(body.room_revision)) {
    return null
  }
  const gameId = body.game_id
  const gameRevision = body.game_revision
  if (gameId !== null && !nonEmptyString(gameId)) {
    return null
  }
  if (gameRevision !== null && !positiveInteger(gameRevision)) {
    return null
  }
  return {
    room_code: body.room_code,
    room_revision: body.room_revision,
    game_id: gameId,
    game_revision: gameRevision,
  }
}

function postJson<T>(
  path: string,
  payload: Record<string, unknown>,
  options: RegistrationOptions,
  interpret: (status: number, ok: boolean, body: unknown) => T,
  onNetwork: () => T,
): Promise<T> {
  const send = options.fetch ?? globalThis.fetch.bind(globalThis)
  const timeoutMs = options.timeoutMs ?? RegistrationTimeoutMs
  const controller = new AbortController()

  const request = (async (): Promise<T> => {
    try {
      const response = await send(path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
        signal: controller.signal,
      })
      const body: unknown = await response.json().catch(() => null)
      return interpret(response.status, response.ok, body)
    } catch {
      return onNetwork()
    }
  })()

  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<T>((resolve) => {
    timer = setTimeout(() => {
      controller.abort()
      resolve(onNetwork())
    }, timeoutMs)
  })

  return Promise.race([request, timeout]).finally(() => clearTimeout(timer))
}

export function telegramLookupSession(
  initData: string,
  options: RegistrationOptions = {},
): Promise<TelegramSessionLookupOutcome> {
  if (initData === '') {
    return Promise.resolve({ ok: false, error: ErrInvalidTelegramAuth })
  }
  const commandID = crypto.randomUUID()
  return postJson<TelegramSessionLookupOutcome>(
    TelegramSessionPath,
    {
      version: Version,
      type: TypeTelegramSession,
      command_id: commandID,
      init_data: initData,
    },
    options,
    (status, ok, body) => {
      if (!isObject(body)) {
        return { ok: false, error: ErrInternal }
      }
      if (status === 200) {
        if (
          body.version === Version &&
          body.type === TypeTelegramSession &&
          body.command_id === commandID
        ) {
          if (
            body.session_token === null &&
            body.room_code === null &&
            body.player_id === null
          ) {
            return { ok: true, session: null }
          }
          if (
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
        }
        return { ok: false, error: ErrInternal }
      }
      if (!ok) {
        const code = parseRejectedCode(body)
        if (code !== null) {
          return { ok: false, error: code }
        }
      }
      return { ok: false, error: ErrInternal }
    },
    () => ({ ok: false, error: 'network' }),
  )
}

export function telegramRegister(
  initData: string,
  input: TelegramActionInput,
  options: RegistrationOptions = {},
): Promise<TelegramRegistrationOutcome> {
  if (initData === '') {
    return Promise.resolve({ ok: false, error: ErrInvalidTelegramAuth })
  }
  const commandID = crypto.randomUUID()
  const path = telegramActionPaths[input.type]
  const payload: Record<string, unknown> = {
    version: Version,
    type: input.type,
    command_id: commandID,
    init_data: initData,
  }
  if (input.type === TypeTelegramJoinRoom) {
    payload.room_code = input.room_code
  } else if (input.type === TypeTelegramCreatePracticeRoom) {
    payload.difficulty = input.difficulty
  }

  return postJson<TelegramRegistrationOutcome>(
    path,
    payload,
    options,
    (status, ok, body) => {
      if (!isObject(body)) {
        return { ok: false, error: ErrInternal }
      }
      const isCreated = status === 201
      const isReclaimed = status === 200 && input.type === TypeTelegramJoinRoom
      if (isCreated || isReclaimed) {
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
            reclaimed: isReclaimed,
            session: {
              session_token: body.session_token,
              room_code: body.room_code,
              player_id: body.player_id,
            },
          }
        }
        return { ok: false, error: ErrInternal }
      }
      if (!ok) {
        const code = parseRejectedCode(body)
        if (code === ErrAlreadyInRoom) {
          const conflict = parseConflictContext(body)
          if (conflict !== null) {
            return { ok: false, error: ErrAlreadyInRoom, conflict }
          }
          return { ok: false, error: ErrInternal }
        }
        if (code !== null) {
          return { ok: false, error: code }
        }
      }
      return { ok: false, error: ErrInternal }
    },
    () => ({ ok: false, error: 'network' }),
  )
}

export function telegramLeaveRoom(
  initData: string,
  roomCode: string,
  options: RegistrationOptions = {},
): Promise<TelegramLeaveOutcome> {
  if (initData === '') {
    return Promise.resolve({ ok: false, error: ErrInvalidTelegramAuth })
  }
  const commandID = crypto.randomUUID()
  return postJson<TelegramLeaveOutcome>(
    TelegramLeavePath,
    {
      version: Version,
      type: TypeTelegramLeaveRoom,
      command_id: commandID,
      init_data: initData,
      room_code: roomCode,
    },
    options,
    (status, ok, body) => {
      if (!isObject(body)) {
        return { ok: false, error: ErrInternal }
      }
      if (
        status === 200 &&
        body.version === Version &&
        body.type === TypeCommandResult &&
        body.status === StatusAccepted &&
        body.command_id === commandID
      ) {
        return { ok: true }
      }
      if (!ok) {
        const code = parseRejectedCode(body)
        if (code !== null) {
          return { ok: false, error: code }
        }
      }
      return { ok: false, error: ErrInternal }
    },
    () => ({ ok: false, error: 'network' }),
  )
}

export function telegramPrepareInvite(
  initData: string,
  roomCode: string,
  options: RegistrationOptions = {},
): Promise<TelegramPrepareInviteOutcome> {
  if (initData === '') {
    return Promise.resolve({ ok: false, error: ErrInvalidTelegramAuth })
  }
  const commandID = crypto.randomUUID()
  return postJson<TelegramPrepareInviteOutcome>(
    TelegramInvitePath,
    {
      version: Version,
      type: TypeTelegramPrepareInvite,
      command_id: commandID,
      init_data: initData,
      room_code: roomCode,
    },
    options,
    (status, ok, body) => {
      if (!isObject(body)) {
        return { ok: false, error: ErrInternal }
      }
      if (
        status === 200 &&
        body.version === Version &&
        body.type === TypeTelegramPrepareInvite &&
        body.command_id === commandID &&
        nonEmptyString(body.prepared_message_id) &&
        positiveInteger(body.expiration_date)
      ) {
        return {
          ok: true,
          prepared_message_id: body.prepared_message_id,
          expiration_date: body.expiration_date,
        }
      }
      if (!ok) {
        const code = parseRejectedCode(body)
        if (code !== null) {
          return { ok: false, error: code }
        }
      }
      return { ok: false, error: ErrInternal }
    },
    () => ({ ok: false, error: 'network' }),
  )
}
