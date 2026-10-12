import {
  ErrForbidden,
  ErrRoomFull,
  ErrRoomNotReady,
  ErrRoomStarted,
  ErrStaleRoomRevision,
  StatusRejected,
} from '../protocol/types'
import type {
  CommandResult,
  Difficulty,
  ErrorCode,
  RoomState,
} from '../protocol/types'

const SeatCount = 4

export type LobbyRow =
  | {
      kind: 'member'
      playerId: string
      displayName: string
      isSelf: boolean
      isHost: boolean
      ready: boolean
      connected: boolean
      // The bot's difficulty; null for a human.
      bot: Difficulty | null
    }
  | { kind: 'empty' }

export interface LobbyView {
  heading: string
  rows: LobbyRow[]
  isHost: boolean
  selfReady: boolean
  allowTriplets: boolean
  rulesText: string
  canStart: boolean
  // Only the host adds bots, and only while a seat is open.
  canAddBot: boolean
  startNote: string | null
}

function startNote(
  isHost: boolean,
  memberCount: number,
  allReady: boolean,
): string | null {
  const full = memberCount === SeatCount
  if (!isHost) {
    return full && allReady ? 'Waiting for the host to start' : null
  }
  if (!full) {
    const missing = SeatCount - memberCount
    return `Add bots or wait for ${missing} more ${missing === 1 ? 'player' : 'players'}`
  }
  return allReady ? null : 'Waiting for everyone to be ready'
}

// Derives what the lobby shows from the room state. Presence never affects
// whether the host can start; the server decides that from readiness alone.
export function lobbyView(room: RoomState): LobbyView {
  const members = room.members
  const isHost = room.self_player_id === room.host_id
  const allReady = members.every((member) => member.ready)
  const canStart = isHost && members.length === SeatCount && allReady
  const rows: LobbyRow[] = members.map((member) => ({
    kind: 'member',
    playerId: member.player_id,
    displayName: member.display_name,
    isSelf: member.player_id === room.self_player_id,
    isHost: member.player_id === room.host_id,
    ready: member.ready,
    connected: member.connected,
    bot: member.kind === 'bot' ? member.difficulty : null,
  }))
  while (rows.length < SeatCount) {
    rows.push({ kind: 'empty' })
  }
  const allowTriplets = room.rules.allow_triplets
  return {
    heading: `Players (${members.length}/${SeatCount})`,
    rows,
    isHost,
    selfReady:
      members.find((member) => member.player_id === room.self_player_id)
        ?.ready ?? false,
    allowTriplets,
    rulesText: `Standalone triplets: ${allowTriplets ? 'Allowed' : 'Not allowed'}`,
    canStart,
    canAddBot: isHost && members.length < SeatCount,
    startNote: startNote(isHost, members.length, allReady),
  }
}

// What the lobby says after a started game falls back to the lobby: either
// members left, so the notice names whoever is missing from the new member
// list, or the host sent a finished game's table back, which only the others
// are told.
export function departureNotice(
  previous: RoomState,
  next: RoomState,
): string | null {
  if (!previous.started || previous.game === null || next.started) {
    return null
  }
  const remaining = new Set(next.members.map((member) => member.player_id))
  const names = previous.members
    .filter((member) => !remaining.has(member.player_id))
    .map((member) => member.display_name)
  if (names.length === 0) {
    if (!previous.game.complete || next.self_player_id === next.host_id) {
      return null
    }
    const host = next.members.find(
      (member) => member.player_id === next.host_id,
    )
    return host === undefined
      ? null
      : `${host.display_name} sent everyone back to the lobby.`
  }
  const list =
    names.length === 1
      ? names[0]
      : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
  return previous.game.complete
    ? `${list} left the room.`
    : `${list} left, so the game ended. Share the link to fill the seat.`
}

export function lobbyErrorMessage(code: ErrorCode): string {
  switch (code) {
    case ErrStaleRoomRevision:
      return 'The room changed before that went through. Check and try again.'
    case ErrRoomNotReady:
      return 'Everyone must be ready before starting.'
    case ErrForbidden:
      return 'Only the host can do that.'
    case ErrRoomFull:
      return 'The room is full.'
    case ErrRoomStarted:
      return 'The game has already started.'
    default:
      return 'Something went wrong. Try again.'
  }
}

export interface CommandState {
  pending: string | null
  error: string | null
}

export const initialCommandState: CommandState = { pending: null, error: null }

export type CommandAction =
  | { kind: 'sent'; commandId: string }
  | { kind: 'result'; result: CommandResult }
  | { kind: 'closed' }
  | { kind: 'interact' }

export function commandReducer(
  state: CommandState,
  action: CommandAction,
): CommandState {
  switch (action.kind) {
    case 'sent':
      return { pending: action.commandId, error: null }
    case 'result': {
      const { result } = action
      if (state.pending === null || result.command_id !== state.pending) {
        return state
      }
      return {
        pending: null,
        error:
          result.status === StatusRejected
            ? lobbyErrorMessage(result.error.code)
            : null,
      }
    }
    case 'closed':
      return { pending: null, error: state.error }
    case 'interact':
      return { pending: state.pending, error: null }
  }
}
