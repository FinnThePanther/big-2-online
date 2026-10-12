import { difficultyLabels } from '../protocol/types'
import type { Difficulty, GameState, Member } from '../protocol/types'

export type SeatPosition = 'right' | 'top' | 'left'

export interface OpponentSeat {
  seat: number
  position: SeatPosition
  name: string
  count: number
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

export interface TableModel {
  opponents: readonly OpponentSeat[]
  self: { active: boolean; passed: boolean; ready: boolean }
  // "You win" / "{Name} wins" once the game is complete.
  result: string | null
  caption: string
}

// Play runs anticlockwise: the next seat in turn order sits on the right, then
// across the table, then on the left.
const positions: readonly SeatPosition[] = ['right', 'top', 'left']

// Seat i is members[i]. Positions are relative to the local seat, so they never
// change during a game.
export function tableModel(
  game: GameState,
  members: readonly Member[],
  rematchPending = false,
): TableModel {
  const opponents = positions.map((position, index): OpponentSeat => {
    const seat = (game.seat + index + 1) % 4
    return {
      seat,
      position,
      name: members[seat].display_name,
      count: game.hand_counts[seat],
      active: game.turn === seat,
      passed: game.passed[seat],
      offline: members[seat].kind === 'human' && !members[seat].connected,
      bot: members[seat].kind === 'bot' ? members[seat].difficulty : null,
      standIn: members[seat].kind === 'human' && members[seat].stand_in,
      ready: isReady(game, members, seat),
    }
  })
  return {
    opponents,
    self: {
      active: game.turn === game.seat,
      passed: game.passed[game.seat],
      ready: isReady(game, members, game.seat),
    },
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
  const parts = [
    seat.name,
    `${seat.count} ${seat.count === 1 ? 'card' : 'cards'}`,
  ]
  if (seat.bot !== null) parts.push(`${difficultyLabels[seat.bot]} bot`)
  if (seat.active) parts.push('their turn')
  if (seat.passed) parts.push('passed')
  if (seat.standIn) parts.push('bot playing')
  if (seat.offline) parts.push('offline')
  if (seat.ready) parts.push('ready for rematch')
  return parts.join(', ')
}
