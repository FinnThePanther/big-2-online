import type { GameState, Member } from '../protocol/types'

export type SeatPosition = 'right' | 'top' | 'left'

export interface OpponentSeat {
  seat: number
  position: SeatPosition
  name: string
  count: number
  active: boolean
  passed: boolean
  offline: boolean
}

export interface TableModel {
  opponents: readonly OpponentSeat[]
  self: { active: boolean; passed: boolean }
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
      offline: !members[seat].connected,
    }
  })
  return {
    opponents,
    self: {
      active: game.turn === game.seat,
      passed: game.passed[game.seat],
    },
    caption: caption(game, members),
  }
}

function caption(game: GameState, members: readonly Member[]): string {
  const { turn } = game
  if (turn !== -1 && !members[turn].connected) {
    return `Waiting for ${members[turn].display_name} to reconnect`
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

// The accessible name of a seat; the visible text repeats it.
export function seatLabel(seat: OpponentSeat): string {
  const parts = [
    seat.name,
    `${seat.count} ${seat.count === 1 ? 'card' : 'cards'}`,
  ]
  if (seat.active) parts.push('their turn')
  if (seat.passed) parts.push('passed')
  if (seat.offline) parts.push('offline')
  return parts.join(', ')
}
