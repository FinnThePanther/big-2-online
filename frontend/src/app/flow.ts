import { normalizeRoomCode } from '../registration/input'
import type { RegistrationFailure } from '../registration/registration'
import type { CloseInfo } from '../net/client'
import type { StoredSession } from '../session/session'
import type { TelegramPublicConfig } from '../telegram/config'

export type InviteFromSearch =
  { kind: 'none' } | { kind: 'join'; roomCode: string } | { kind: 'invalid' }

// A `room` parameter that is present but normalizes to nothing is distinct
// from no parameter at all: the link was an invite and should not fail
// silently.
export function inviteFromSearch(search: string): InviteFromSearch {
  const params = new URLSearchParams(search)
  if (!params.has('room')) {
    return { kind: 'none' }
  }
  const roomCode = normalizeRoomCode(params.get('room') ?? '')
  return roomCode === '' ? { kind: 'invalid' } : { kind: 'join', roomCode }
}

export function roomFromSearch(search: string): string | null {
  const invite = inviteFromSearch(search)
  return invite.kind === 'join' ? invite.roomCode : null
}

export const ConsumedStartParamStorageKey =
  'big2.telegram.consumedStartParam.v1'

const TelegramRoomStartParamPattern = /^room_([A-Za-z0-9]+)$/i

export interface TelegramLaunchInvite {
  invite: InviteFromSearch
  rawStartParam: string | null
}

// Parses a Telegram start_param value. Only the prefixed `room_<CODE>` format
// is valid; any other non-empty string is marked invalid so bad deep links do
// not fail silently or collide with future commands.
export function parseTelegramStartParam(raw: string): InviteFromSearch {
  if (raw === '') {
    return { kind: 'none' }
  }
  const match = TelegramRoomStartParamPattern.exec(raw.trim())
  if (match === null) {
    return { kind: 'invalid' }
  }
  return { kind: 'join', roomCode: match[1].toUpperCase() }
}

// Resolves a Telegram launch invite in priority order:
// 1. WebApp.initDataUnsafe.start_param
// 2. URL query `tgWebAppStartParam`
// 3. Fallback `/?room=CODE` when neither Telegram parameter is present.
export function telegramInviteFromLaunch(
  startParam: string | null,
  search: string,
): TelegramLaunchInvite {
  if (startParam !== null && startParam !== '') {
    return {
      invite: parseTelegramStartParam(startParam),
      rawStartParam: startParam,
    }
  }
  const params = new URLSearchParams(search)
  const queryStartParam = params.get('tgWebAppStartParam')
  if (queryStartParam !== null && queryStartParam !== '') {
    return {
      invite: parseTelegramStartParam(queryStartParam),
      rawStartParam: queryStartParam,
    }
  }
  return {
    invite: inviteFromSearch(search),
    rawStartParam: null,
  }
}

// Removes `tgWebAppStartParam` and `room` from the URL query while preserving
// path, other query parameters, and location.hash.
export function urlWithoutTelegramInvite(href: string): string {
  const url = new URL(href)
  url.searchParams.delete('tgWebAppStartParam')
  url.searchParams.delete('room')
  return url.href
}

function consumedStartParamValue(
  authDate: number | null,
  rawStartParam: string | null,
): string | null {
  if (
    authDate === null ||
    !Number.isFinite(authDate) ||
    rawStartParam === null ||
    rawStartParam === ''
  ) {
    return null
  }
  return `${authDate}:${rawStartParam}`
}

export function isStartParamConsumed(
  authDate: number | null,
  rawStartParam: string | null,
  getStorage: () => Storage = () => window.sessionStorage,
): boolean {
  const expected = consumedStartParamValue(authDate, rawStartParam)
  if (expected === null) {
    return false
  }
  try {
    return getStorage().getItem(ConsumedStartParamStorageKey) === expected
  } catch {
    return false
  }
}

export function markStartParamConsumed(
  authDate: number | null,
  rawStartParam: string | null,
  getStorage: () => Storage = () => window.sessionStorage,
): void {
  const value = consumedStartParamValue(authDate, rawStartParam)
  if (value === null) {
    return
  }
  try {
    getStorage().setItem(ConsumedStartParamStorageKey, value)
  } catch {
    // Restricted WebViews can disable sessionStorage.
  }
}

// Removes only the `room` parameter; path, other parameters, and hash stay.
export function urlWithoutRoom(href: string): string {
  const url = new URL(href)
  url.searchParams.delete('room')
  return url.href
}

export function shareUrl(origin: string, roomCode: string): string {
  return `${origin}/?room=${encodeURIComponent(roomCode)}`
}

export function telegramDirectLink(
  config: TelegramPublicConfig,
  roomCode: string,
): string {
  const code = normalizeRoomCode(roomCode)
  return `https://t.me/${config.botUsername}/${config.appShortName}?startapp=room_${encodeURIComponent(code)}`
}

export function telegramShareFallbackUrl(
  inviteUrl: string,
  roomCode: string,
): string {
  const code = normalizeRoomCode(roomCode)
  const text = `Join my Big 2 Online table (Room ${code})`
  return `https://t.me/share/url?url=${encodeURIComponent(inviteUrl)}&text=${encodeURIComponent(text)}`
}

export type StartupDecision =
  | { kind: 'entry'; roomCode: string | null }
  | { kind: 'restore'; session: StoredSession }
  | { kind: 'conflict'; session: StoredSession; roomCode: string }

export function decideStartup(
  stored: StoredSession | null,
  linkRoom: string | null,
): StartupDecision {
  if (stored === null) {
    return { kind: 'entry', roomCode: linkRoom }
  }
  if (
    linkRoom === null ||
    normalizeRoomCode(linkRoom) === normalizeRoomCode(stored.room_code)
  ) {
    return { kind: 'restore', session: stored }
  }
  return { kind: 'conflict', session: stored, roomCode: linkRoom }
}

export type ClosedView =
  | 'ended'
  | 'replaced'
  | 'outdated'
  | 'unavailable'
  | 'disconnected'
  | 'reconnect'

export function closedView(close: CloseInfo): ClosedView {
  switch (close.reason) {
    case 'left':
      return 'ended'
    case 'replaced':
      return 'replaced'
    case 'incompatible':
      return 'outdated'
    case 'session_rejected':
      return 'unavailable'
    case 'protocol_error':
      return 'disconnected'
    default:
      return 'reconnect'
  }
}

export interface RegistrationMessage {
  field: 'display_name' | null
  text: string
}

export function registrationMessage(
  error: RegistrationFailure,
  roomCode: string | null,
): RegistrationMessage {
  switch (error) {
    case 'invalid_message':
      return {
        field: 'display_name',
        text: 'Enter a name of 1 to 32 characters with no control characters.',
      }
    case 'room_not_found':
      return {
        field: null,
        text: `Room ${roomCode ?? ''} wasn't found. Check the code, or the room may have ended.`,
      }
    case 'room_full':
      return { field: null, text: 'That room already has four players.' }
    case 'room_started':
      return { field: null, text: 'That game has already started.' }
    case 'unsupported_version':
      return {
        field: null,
        text: 'This app is out of date. Reload to update.',
      }
    case 'invalid_telegram_auth':
      return {
        field: null,
        text: 'Your Telegram session expired. Close and reopen Big 2 from Telegram.',
      }
    case 'telegram_unavailable':
      return {
        field: null,
        text: 'Telegram sign-in is currently unavailable. Try again later.',
      }
    case 'already_in_room':
      return {
        field: null,
        text: 'You are already in another room.',
      }
    case 'network':
      return {
        field: null,
        text: "Couldn't reach the server. Check your connection and try again.",
      }
    default:
      return { field: null, text: 'Something went wrong. Try again.' }
  }
}

// Telegram flows omit the manual Display Name field, so an `invalid_message`
// rejection must never display name-entry validation copy.
export function telegramRegistrationMessage(
  error: RegistrationFailure,
  roomCode: string | null,
): string {
  if (error === 'invalid_message') {
    return 'Something went wrong. Try again.'
  }
  return registrationMessage(error, roomCode).text
}
