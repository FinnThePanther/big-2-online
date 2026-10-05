import { useState } from 'react'
import {
  reconcileSelection,
  selectedCards,
  toggleSelection,
  type HandSelection,
} from './model'
import type { Card, GameState } from '../protocol/types'

// Selection is local to the player and never part of the authoritative game
// state. It is always derived against the current hand, so a removed card or a
// new game never shows as selected, even on the render that delivers it.
export function useHandSelection(game: Pick<GameState, 'game_id' | 'hand'>) {
  const [stored, setStored] = useState<HandSelection>(() => ({
    gameId: game.game_id,
    keys: new Set(),
  }))
  const selection = reconcileSelection(stored, game.game_id, game.hand)
  if (selection !== stored) {
    // Prune stored keys now, during render, so they cannot return later.
    setStored(selection)
  }

  function toggle(card: Card) {
    // Updater form: taps in one batch each build on the previous result.
    const { game_id: gameId, hand } = game
    setStored((prev) =>
      toggleSelection(reconcileSelection(prev, gameId, hand), gameId, card),
    )
  }

  return {
    selectedKeys: selection.keys,
    selectedCards: selectedCards(selection, game.hand),
    toggle,
  }
}
