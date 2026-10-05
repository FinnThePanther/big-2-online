import { useEffect } from 'react'
import PlayingCard from './PlayingCard'
import { preloadCardImages } from './cards'
import type { Card } from '../protocol/types'
import './CardsPreview.css'

// Fixed review data; deliberately not sorted by any game rule.
const hand: readonly Card[] = [
  { rank: 1, suit: 2 },
  { rank: 3, suit: 4 },
  { rank: 4, suit: 1 },
  { rank: 6, suit: 3 },
  { rank: 7, suit: 4 },
  { rank: 8, suit: 1 },
  { rank: 8, suit: 3 },
  { rank: 9, suit: 2 },
  { rank: 10, suit: 3 },
  { rank: 11, suit: 4 },
  { rank: 12, suit: 1 },
  { rank: 12, suit: 4 },
  { rank: 13, suit: 2 },
]
const selectedIndexes = new Set([2, 7, 10])
const trick: readonly Card[] = [
  { rank: 8, suit: 4 },
  { rank: 8, suit: 3 },
  { rank: 8, suit: 2 },
  { rank: 8, suit: 1 },
  { rank: 13, suit: 3 },
]
const sample: Card = { rank: 10, suit: 3 }

export default function CardsPreview() {
  useEffect(() => {
    void preloadCardImages()
  }, [])

  return (
    <main className="app-shell cards-preview">
      <section>
        <h2>Hand: 13 cards, 3 selected</h2>
        <div className="preview-fan">
          {hand.map((card, index) => (
            <PlayingCard
              key={`${card.rank}-${card.suit}`}
              card={card}
              selected={selectedIndexes.has(index)}
            />
          ))}
        </div>
      </section>
      <section>
        <h2>Face-down: 3 cards</h2>
        <div className="preview-fan">
          <PlayingCard faceDown />
          <PlayingCard faceDown />
          <PlayingCard faceDown />
        </div>
      </section>
      <section>
        <h2>Trick: 5 cards</h2>
        <div className="preview-trick">
          {trick.map((card) => (
            <PlayingCard key={`${card.rank}-${card.suit}`} card={card} />
          ))}
        </div>
      </section>
      <section>
        <h2>Three widths</h2>
        <div className="preview-widths">
          {['3rem', '5rem', '7.5rem'].map((width) => (
            <div key={width} style={{ width }}>
              <PlayingCard card={sample} />
            </div>
          ))}
        </div>
      </section>
      <section>
        <h2>Under a parent transform</h2>
        <div className="preview-transformed">
          <PlayingCard card={sample} />
        </div>
      </section>
    </main>
  )
}
