import type { Card } from '../protocol/types'

export type CardKey = string

export interface HandSelection {
  readonly gameId: string
  readonly keys: ReadonlySet<CardKey>
}

export function cardKey(card: Card): CardKey {
  return `${card.rank}-${card.suit}`
}

// The wire enums already ascend in game order, so rank then suit is low to high.
export function sortHand(cards: readonly Card[]): Card[] {
  return [...cards].sort((a, b) => a.rank - b.rank || a.suit - b.suit)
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
