import type { Card, GameState } from '../protocol/types'

// What changed between two consecutive authoritative states. The board animates
// only a same-game +1 revision, whose actor is known to be the previous turn,
// or a rematch's first state, which deals; anything else snaps straight to the
// newest state.
export type TableTransition =
  | { kind: 'snap' }
  | { kind: 'deal' }
  | { kind: 'play'; seat: number; replaced: boolean; turn: number }
  | { kind: 'pass'; seat: number; turn: number }
  | { kind: 'reset'; seat: number; winner: number; turn: number }

// Motion's durations, in ms; all motion on the board reads them from here.
export const motionMs = { fast: 150, base: 250, slow: 350 } as const

const snap: TableTransition = { kind: 'snap' }

// `turn` is the seat to act after the transition, or -1 once the game is won.
export function planTransition(
  prev: GameState | null,
  next: GameState,
): TableTransition {
  if (prev === null) {
    return next.game_revision === 1 ? { kind: 'deal' } : snap
  }
  if (prev.game_id !== next.game_id) {
    return next.game_revision === 1 ? { kind: 'deal' } : snap
  }
  if (next.game_revision !== prev.game_revision + 1) {
    return snap
  }
  const actor = prev.turn
  if (actor < 0 || actor > 3) {
    return snap
  }
  const turn = next.turn
  if (
    prev.current_play.cards.length > 0 &&
    next.current_play.cards.length === 0
  ) {
    // A play that leaves no other active unpassed responder resets immediately
    // with the actor as winner; a pass-triggered reset keeps prev.last_player.
    const winner =
      next.hand_counts[actor] < prev.hand_counts[actor]
        ? actor
        : prev.last_player
    return { kind: 'reset', seat: actor, winner, turn }
  }
  if (
    next.current_play.cards.length > 0 &&
    next.last_player === actor &&
    next.hand_counts[actor] < prev.hand_counts[actor]
  ) {
    return {
      kind: 'play',
      seat: actor,
      replaced: prev.current_play.cards.length > 0,
      turn,
    }
  }
  if (
    next.passed[actor] &&
    next.hand_counts[actor] === prev.hand_counts[actor] &&
    sameCards(prev.current_play.cards, next.current_play.cards)
  ) {
    return { kind: 'pass', seat: actor, turn }
  }
  return snap
}

function sameCards(a: readonly Card[], b: readonly Card[]): boolean {
  return (
    a.length === b.length &&
    a.every((card, i) => card.rank === b[i].rank && card.suit === b[i].suit)
  )
}
