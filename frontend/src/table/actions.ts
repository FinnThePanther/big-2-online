import type {
  CommandResult,
  Error as ProtocolError,
  GameState,
  Member,
  PlayRejectionReason,
} from '../protocol/types'

export type GameAction = 'play' | 'pass' | 'rematch' | 'lobby' | 'leave'
export type FeedbackGroup =
  'not_allowed' | 'out_of_date' | 'not_sent' | 'seat_taken'

export interface Feedback {
  group: FeedbackGroup
  text: string
  // The game revision the message was about; a state past it clears the message.
  anchor: number
}

export interface Pending {
  action: GameAction
  commandId: string
  // Set once the server accepted the command but its state has not arrived.
  acceptedRevision: number | null
}

export interface ActionState {
  gameId: string
  pending: Pending | null
  feedback: Feedback | null
  // The members the last state showed, to spot a bot taking over a seat.
  members?: readonly Member[]
}

export const PendingNoticeMs = 10_000

const notSentText = "Couldn't send that. Try again."
const staleText =
  'The table changed before that went through. Check it and try again.'
const serverFailedText = "The server couldn't process that. Try again."
const waitingText = 'Still waiting for the server. Check your connection.'

export function initialActionState(
  gameId: string,
  members?: readonly Member[],
): ActionState {
  return { gameId, pending: null, feedback: null, members }
}

export type ActionEvent =
  | { kind: 'sent'; action: GameAction; commandId: string }
  | { kind: 'send_failed'; game: GameState }
  | {
      kind: 'result'
      result: CommandResult
      game: GameState
      members: readonly Member[]
    }
  | { kind: 'state'; game: GameState; members?: readonly Member[] }
  | { kind: 'timeout'; commandId: string; game: GameState }
  | { kind: 'hand_tap' }

// The `game` an event carries is the latest authoritative game at that moment.
export function actionReducer(
  state: ActionState,
  event: ActionEvent,
): ActionState {
  switch (event.kind) {
    case 'sent':
      return {
        ...state,
        pending: {
          action: event.action,
          commandId: event.commandId,
          acceptedRevision: null,
        },
        feedback: null,
      }
    case 'send_failed':
      return {
        ...state,
        feedback: {
          group: 'not_sent',
          text: notSentText,
          anchor: event.game.game_revision,
        },
      }
    case 'result':
      return applyResult(state, event.result, event.game, event.members)
    case 'state':
      return applyState(state, event.game, event.members)
    case 'timeout':
      if (state.pending?.commandId !== event.commandId) {
        return state
      }
      return {
        ...state,
        feedback: {
          group: 'not_sent',
          text: waitingText,
          anchor: event.game.game_revision,
        },
      }
    case 'hand_tap':
      return state.feedback === null ? state : { ...state, feedback: null }
  }
}

function applyResult(
  state: ActionState,
  result: CommandResult,
  game: GameState,
  members: readonly Member[],
): ActionState {
  const { pending } = state
  if (pending === null || result.command_id !== pending.commandId) {
    return state
  }
  if (result.status === 'accepted') {
    if (pending.action === 'rematch') {
      // Acceptance only records the request; the game revision never moves, so
      // the wait ends when a state shows the member ready, or a new game.
      return state
    }
    if (pending.action === 'leave') {
      // Acceptance ends this membership: the connection closes next, so the
      // board stays unavailable until then.
      return state
    }
    const revision = result.game_revision
    if (revision === null || game.game_revision >= revision) {
      return { ...state, pending: null, feedback: null }
    }
    return { ...state, pending: { ...pending, acceptedRevision: revision } }
  }
  const { group, text } = rejection(result.error, game, members)
  return {
    ...state,
    pending: null,
    feedback: {
      group,
      text,
      anchor: Math.max(
        result.game_revision ?? game.game_revision,
        game.game_revision,
      ),
    },
  }
}

function rematchRecorded(
  game: GameState,
  members: readonly Member[] | undefined,
): boolean {
  return game.complete && members?.[game.seat]?.ready === true
}

function applyState(
  state: ActionState,
  game: GameState,
  members?: readonly Member[],
): ActionState {
  if (game.game_id !== state.gameId) {
    return initialActionState(game.game_id, members)
  }
  const { pending } = state
  const accepted =
    pending?.action === 'rematch'
      ? rematchRecorded(game, members)
      : pending?.acceptedRevision != null &&
        game.game_revision >= pending.acceptedRevision
  const stale =
    state.feedback !== null && game.game_revision > state.feedback.anchor
  const takenText = seatsTaken(state.members, members)
  const feedback =
    takenText === null
      ? stale
        ? null
        : state.feedback
      : {
          group: 'seat_taken' as const,
          text: takenText,
          anchor: game.game_revision,
        }
  const nextMembers = members ?? state.members
  if (
    !accepted &&
    feedback === state.feedback &&
    nextMembers === state.members
  ) {
    return state
  }
  return {
    ...state,
    pending: accepted ? null : pending,
    feedback,
    members: nextMembers,
  }
}

// A leaver's seat is refilled in place by a bot, so the same game shows a new
// bot where a human was.
function seatsTaken(
  before: readonly Member[] | undefined,
  after: readonly Member[] | undefined,
): string | null {
  const sentences: string[] = []
  after?.forEach((member, seat) => {
    const left = before?.[seat]
    if (
      left !== undefined &&
      left.kind !== 'bot' &&
      member.kind === 'bot' &&
      member.player_id !== left.player_id
    ) {
      sentences.push(
        `${left.display_name} left. ${member.display_name} took their seat.`,
      )
    }
  })
  return sentences.length === 0 ? null : sentences.join(' ')
}

function rejection(
  error: ProtocolError,
  game: GameState,
  members: readonly Member[],
): Pick<Feedback, 'group' | 'text'> {
  switch (error.code) {
    case 'invalid_play':
      return {
        group: 'not_allowed',
        text: invalidPlayText(error.reason, game, members),
      }
    case 'internal_error':
      return { group: 'not_sent', text: serverFailedText }
    case 'invalid_pass':
      return {
        group: 'not_allowed',
        text: "Not allowed. You can't pass right now.",
      }
    case 'not_your_turn':
      return { group: 'not_allowed', text: "It's not your turn." }
    case 'game_complete':
      return { group: 'not_allowed', text: 'The game is over.' }
    case 'game_not_complete':
      return { group: 'not_allowed', text: "The game isn't over yet." }
    case 'stale_game_revision':
    case 'stale_room_revision':
    case 'game_mismatch':
      return { group: 'out_of_date', text: staleText }
    default:
      return { group: 'not_sent', text: notSentText }
  }
}

// The server names the failed check; a missing or unknown reason (an older or
// newer server) gets the generic line.
function invalidPlayText(
  reason: PlayRejectionReason | null | undefined,
  game: GameState,
  members: readonly Member[],
): string {
  const name = members[game.last_player]?.display_name ?? 'the last player'
  const count = game.current_play.cards.length
  switch (reason) {
    case 'already_passed':
      return 'Not allowed. You already passed this trick.'
    case 'invalid_card_count':
      return 'Not allowed. Play 1, 2, 3 or 5 cards.'
    case 'triplets_disabled':
      return 'Not allowed. Triplets are off in this game.'
    case 'not_a_combination':
      return "Not allowed. Those cards aren't a valid combination."
    case 'card_not_in_hand':
      return "Not allowed. Those cards aren't in your hand."
    case 'missing_three_of_diamonds':
      return 'Not allowed. The first play must include the 3♦.'
    case 'card_count_mismatch':
      return `Not allowed. Play ${count === 1 ? '1 card' : `${count} cards`} to match ${name}'s play.`
    case 'does_not_beat':
      return `Not allowed. That doesn't beat ${name}'s play.`
    default:
      return "Not allowed. That play isn't legal right now."
  }
}

export function actionAvailability(
  game: GameState,
  selectedCount: number,
  pending: boolean,
): { canPlay: boolean; canPass: boolean } {
  const mine = !pending && !game.complete && game.turn === game.seat
  return {
    // A seat that passed cannot play again until the trick resets.
    canPlay: mine && selectedCount > 0 && !game.passed[game.seat],
    canPass: mine && game.current_play.cards.length > 0,
  }
}
