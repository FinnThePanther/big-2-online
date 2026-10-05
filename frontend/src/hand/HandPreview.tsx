import { useEffect, useState } from 'react'
import Hand from './Hand'
import { cardKey } from './model'
import { useHandSelection } from './useHandSelection'
import { preloadCardImages } from '../cards/cards'
import type { Card } from '../protocol/types'

// Fixed review data in deliberately unsorted deal order.
const dealt: readonly Card[] = [
  { rank: 13, suit: 4 },
  { rank: 5, suit: 3 },
  { rank: 1, suit: 2 },
  { rank: 12, suit: 1 },
  { rank: 8, suit: 4 },
  { rank: 3, suit: 2 },
  { rank: 10, suit: 3 },
  { rank: 1, suit: 1 },
  { rank: 9, suit: 2 },
  { rank: 6, suit: 1 },
  { rank: 11, suit: 2 },
  { rank: 10, suit: 1 },
  { rank: 13, suit: 1 },
]

// Review tooling: simulates authoritative updates the way a game event would
// deliver them, as new hand arrays under one opaque game id.
export default function HandPreview() {
  const [hand, setHand] = useState(dealt)
  const { selectedKeys, selectedCards, toggle } = useHandSelection({
    game_id: 'preview-game',
    hand,
  })

  useEffect(() => {
    void preloadCardImages()
  }, [])

  return (
    <main className="app-shell">
      <p role="status">Selected: {selectedCards.length}</p>
      <div className="actions">
        <button
          type="button"
          onClick={() =>
            setHand(hand.filter((card) => !selectedKeys.has(cardKey(card))))
          }
        >
          Remove selected
        </button>
        <button type="button" onClick={() => setHand(hand.slice(1))}>
          Remove one card
        </button>
        <button
          type="button"
          onClick={() => setHand(hand.map((card) => ({ ...card })))}
        >
          Same hand, new array
        </button>
        <button type="button" onClick={() => setHand(dealt)}>
          Reset
        </button>
      </div>
      <div className="hand-dock">
        <Hand cards={hand} selectedKeys={selectedKeys} onToggle={toggle} />
      </div>
    </main>
  )
}
