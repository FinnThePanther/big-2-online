import type { Card } from '../protocol/types'

export type CardKey = string

export interface HandSelection {
  readonly gameId: string
  readonly keys: ReadonlySet<CardKey>
}

export function cardKey(card: Card): CardKey {
  return `${card.rank}-${card.suit}`
}

export type HandSortMode = 'rank' | 'suit'

// The wire enums already ascend in game order, so ascending compares are low
// to high in either mode. 'rank' keeps the classic order (rank, then suit on
// ties). 'suit' groups by suit — diamonds, clubs, hearts, spades — then ranks
// ascending within each suit. One deck has no duplicate cards, so both
// orders are total and no tie rule is needed.
export function sortHand(
  cards: readonly Card[],
  mode: HandSortMode = 'rank',
): Card[] {
  const compare =
    mode === 'suit'
      ? (a: Card, b: Card) => a.suit - b.suit || a.rank - b.rank
      : (a: Card, b: Card) => a.rank - b.rank || a.suit - b.suit
  return [...cards].sort(compare)
}

export function toggleSelection(
  selection: HandSelection,
  gameId: string,
  card: Card,
): HandSelection {
  const keys = new Set(selection.gameId === gameId ? selection.keys : [])
  const key = cardKey(card)
  if (!keys.delete(key)) {
    keys.add(key)
  }
  return { gameId, keys }
}

// Keeps only selected cards still in the hand. Returns the same object when
// nothing changes so callers can skip a state update.
export function reconcileSelection(
  selection: HandSelection,
  gameId: string,
  hand: readonly Card[],
): HandSelection {
  if (selection.gameId !== gameId) {
    return { gameId, keys: new Set() }
  }
  const present = new Set(hand.map(cardKey))
  const kept = [...selection.keys].filter((key) => present.has(key))
  return kept.length === selection.keys.size
    ? selection
    : { gameId, keys: new Set(kept) }
}

export function selectedCards(
  selection: HandSelection,
  hand: readonly Card[],
): Card[] {
  return sortHand(hand).filter((card) => selection.keys.has(cardKey(card)))
}
