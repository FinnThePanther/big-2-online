import type { CSSProperties } from 'react'
import PlayingCard from '../cards/PlayingCard'
import { cardLabel } from '../cards/cards'
import { cardKey, sortHand, type CardKey } from './model'
import type { Card } from '../protocol/types'
import './Hand.css'

interface HandProps {
  cards: readonly Card[]
  selectedKeys: ReadonlySet<CardKey>
  onToggle: (card: Card) => void
}

// Controlled: selection lives in the caller. Slots are keyed by card so they
// persist; Hand.css places each one from --i and --n.
export default function Hand({ cards, selectedKeys, onToggle }: HandProps) {
  const sorted = sortHand(cards)
  return (
    <div
      className="hand"
      role="group"
      aria-label={sorted.length === 0 ? 'Your hand, 0 cards' : 'Your hand'}
    >
      <div
        className="hand-row"
        style={{ '--n': sorted.length } as CSSProperties}
      >
        {sorted.map((card, index) => {
          const key = cardKey(card)
          const selected = selectedKeys.has(key)
          return (
            <button
              key={key}
              type="button"
              className="hand-card"
              style={{ '--i': index } as CSSProperties}
              aria-pressed={selected}
              aria-label={cardLabel(card)}
              onClick={() => onToggle(card)}
            >
              <PlayingCard card={card} selected={selected} />
            </button>
          )
        })}
      </div>
    </div>
  )
}
