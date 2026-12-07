import { difficultyLabels } from '../protocol/types'
import type { Difficulty, GameState, Member } from '../protocol/types'

export type SeatPosition = 'right' | 'top' | 'left'

export interface OpponentSeat {
  seat: number
  position: SeatPosition
  name: string
  count: number
  placement: number | null
  active: boolean
  passed: boolean
  // Always false for a bot: bots have no connection to lose.
  offline: boolean
  // The bot's difficulty; null for a human.
  bot: Difficulty | null
  // A bot is playing for this offline human; the seat stays offline.
  standIn: boolean
  // Ready for a rematch; only ever set once the game is complete.
  ready: boolean
}

export interface StandingRow {
  seat: number
  place: number
  name: string
  self: boolean
  cardsLeft: number
}

export interface TableModel {
  opponents: readonly OpponentSeat[]
  self: {
    active: boolean
    passed: boolean
    ready: boolean
    placement: number | null
  }
  // Ordered 1st–4th standings once the game is complete; empty during play.
  standings: readonly StandingRow[]
  // "You win" / "{Name} wins" once the game is complete.
  result: string | null
  caption: string
}

const ordinals = ['1st', '2nd', '3rd', '4th'] as const

export function placementLabel(place: number): string {
  return ordinals[place - 1] ?? `${place}th`
}

function placementOf(game: GameState, seat: number): number | null {
  const index = game.placements.indexOf(seat)
  return index >= 0 ? index + 1 : null
}

// Play runs clockwise: the next seat in turn order sits on the left, then
// across the table, then on the right.
const positions: readonly SeatPosition[] = ['left', 'top', 'right']

// Seat i is members[i]. Positions are relative to the local seat, so they never
// change during a game.
export function tableModel(
  game: GameState,
  members: readonly Member[],
  rematchPending = false,
): TableModel {
  const opponents = positions.map((position, index): OpponentSeat => {
    const seat = (game.seat + index + 1) % 4
    const placement = placementOf(game, seat)
    return {
      seat,
      position,
      name: members[seat].display_name,
      count: game.hand_counts[seat],
      placement,
      active: game.turn === seat,
      passed: placement === null && game.passed[seat],
      offline: members[seat].kind === 'human' && !members[seat].connected,
      bot: members[seat].kind === 'bot' ? members[seat].difficulty : null,
      standIn: members[seat].kind === 'human' && members[seat].stand_in,
      ready: isReady(game, members, seat),
    }
  })
  const selfPlacement = placementOf(game, game.seat)
  const standings: StandingRow[] = game.complete
    ? game.placements
        .filter((seat) => members[seat] !== undefined)
        .map((seat, index) => ({
          seat,
          place: index + 1,
          name: seat === game.seat ? 'You' : members[seat].display_name,
          self: seat === game.seat,
          cardsLeft: game.hand_counts[seat],
        }))
    : []
  return {
    opponents,
    self: {
      active: game.turn === game.seat,
      passed: selfPlacement === null && game.passed[game.seat],
      ready: isReady(game, members, game.seat),
      placement: selfPlacement,
    },
    standings,
    result: result(game, members),
    caption: caption(game, members, rematchPending),
  }
}

// During an active game `ready` is cleared by the server, but it is only
// meaningful as rematch readiness once the game is complete.
function isReady(
  game: GameState,
  members: readonly Member[],
  seat: number,
): boolean {
  return game.complete && members[seat].ready
}

function result(game: GameState, members: readonly Member[]): string | null {
  const winner = members[game.winner]
  if (!game.complete || winner === undefined) {
    return null
  }
  return game.winner === game.seat ? 'You win' : `${winner.display_name} wins`
}

function caption(
  game: GameState,
  members: readonly Member[],
  rematchPending: boolean,
): string {
  if (game.complete) {
    return rematchCaption(game, members, rematchPending)
  }
  const { turn } = game
  if (turn !== -1 && members[turn].kind === 'human') {
    if (members[turn].stand_in) {
      return `Bot playing for ${members[turn].display_name}`
    }
    if (!members[turn].connected) {
      return `Waiting for ${members[turn].display_name} to reconnect`
    }
  }
  if (game.current_play.cards.length > 0) {
    return game.last_player === game.seat
      ? 'You played'
      : `${members[game.last_player].display_name} played`
  }
  if (turn !== -1) {
    return turn === game.seat
      ? 'Your lead'
      : `${members[turn].display_name} to lead`
  }
  return ''
}

// The local player counts as ready while their request is pending. The server
// never reports everyone ready in a completed game (the fourth ready starts the
// next one), so nobody waiting is the same moment seen from the client.
function rematchCaption(
  game: GameState,
  members: readonly Member[],
  rematchPending: boolean,
): string {
  const names: string[] = []
  members.forEach((member, seat) => {
    if (seat === game.seat || member.ready) {
      return
    }
    names.push(member.display_name)
  })
  if (!members[game.seat].ready && !rematchPending) {
    names.unshift('you')
  }
  if (names.length === 0) {
    return 'Starting new game\u2026'
  }
  const last = names.length > 1 ? ` and ${names.pop()}` : ''
  return `Waiting for ${names.join(', ')}${last}`
}

// The accessible name of a seat; the visible text repeats it.
export function seatLabel(seat: OpponentSeat): string {
  const parts = [seat.name]
  if (seat.placement !== null) {
    parts.push(placementLabel(seat.placement))
    if (seat.count > 0) {
      parts.push(`${seat.count} ${seat.count === 1 ? 'card' : 'cards'}`)
    }
  } else {
    parts.push(`${seat.count} ${seat.count === 1 ? 'card' : 'cards'}`)
  }
  if (seat.bot !== null) parts.push(`${difficultyLabels[seat.bot]} bot`)
  if (seat.active) parts.push('their turn')
  if (seat.passed) parts.push('passed')
  if (seat.standIn) parts.push('bot playing')
  if (seat.offline) parts.push('offline')
  if (seat.ready) parts.push('ready for rematch')
  return parts.join(', ')
}
