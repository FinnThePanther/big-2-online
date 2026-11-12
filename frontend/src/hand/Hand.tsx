import { useId, useState, type CSSProperties } from 'react'
import { motion } from 'motion/react'
import {
  useMotionLayoutRef,
  useReducedMotionPreference,
} from '../appearance/MotionPreferences'
import PlayingCard from '../cards/PlayingCard'
import { cardLabel } from '../cards/cards'
import { cardKey, sortHand, type CardKey, type HandSortMode } from './model'
import { useHandSortMode } from './sortPreference'
import type { Card } from '../protocol/types'
import { motionMs } from '../table/motion'
import './Hand.css'

interface HandProps {
  cards: readonly Card[]
  selectedKeys: ReadonlySet<CardKey>
  onToggle: (card: Card) => void
  // Prefixes each card's layoutId, so a trick card with the same scope and key
  // flies from here. A new scope detaches cards that must not animate.
  scope?: string
  // Rise the cards in from below, once, on mount.
  deal?: boolean
  // The cards stay visible but cannot be tapped, focused or shown selected.
  // The sort chips hide, which gives their height back to the table.
  disabled?: boolean
}

const dealStaggerS = 0.02

// Controlled: selection lives in the caller. Slots are keyed by card so they
// persist; Hand.css places each one from --i and --n, and Motion animates the
// layout change.
export default function Hand({
  cards,
  selectedKeys,
  onToggle,
  scope = 'hand',
  deal = false,
  disabled = false,
}: HandProps) {
  const [sortMode, setSortMode] = useHandSortMode()
  const sortGroupName = useId()
  const sorted = sortHand(cards, sortMode)
  const reduce = useReducedMotionPreference()
  const registerLayout = useMotionLayoutRef()
  // A lift is quick; the reflow after cards leave is slower. The slower value
  // lasts until the next tap.
  const [layout, setLayout] = useState<{ count: number; ms: number }>({
    count: sorted.length,
    ms: motionMs.fast,
  })
  if (layout.count !== sorted.length) {
    setLayout({ count: sorted.length, ms: motionMs.base })
  }
  return (
    <div
      className="hand"
      role="group"
      aria-label={sorted.length === 0 ? 'Your hand, 0 cards' : 'Your hand'}
    >
      {!disabled && sorted.length > 1 && (
        <div className="hand-sort" role="radiogroup" aria-label="Sort hand">
          {(['rank', 'suit'] as readonly HandSortMode[]).map((value) => (
            <label key={value} className="hand-sort-option">
              <input
                type="radio"
                name={sortGroupName}
                value={value}
                checked={sortMode === value}
                onChange={() => setSortMode(value)}
              />
              <span>{value === 'rank' ? 'Rank' : 'Suit'}</span>
            </label>
          ))}
        </div>
      )}
      <div
        className="hand-row"
        style={{ '--n': sorted.length } as CSSProperties}
      >
        {sorted.map((card, index) => {
          const key = cardKey(card)
          const selected = !disabled && selectedKeys.has(key)
          return (
            <motion.button
              key={key}
              ref={registerLayout}
              layout
              layoutId={`${scope}-card-${key}`}
              transition={{
                layout: {
                  duration: reduce ? 0 : layout.ms / 1000,
                  ease: 'easeOut',
                },
              }}
              type="button"
              className="hand-card"
              style={{ '--i': index } as CSSProperties}
              disabled={disabled}
              aria-pressed={selected}
              aria-label={cardLabel(card)}
              onClick={() => {
                if (layout.ms !== motionMs.fast) {
                  setLayout({ count: layout.count, ms: motionMs.fast })
                }
                onToggle(card)
              }}
            >
              <motion.div
                initial={deal && !reduce ? { y: '110%', opacity: 0 } : false}
                animate={{ y: reduce ? [0, 0] : 0, opacity: 1 }}
                transition={{
                  duration: (reduce ? motionMs.fast : motionMs.base) / 1000,
                  delay: reduce ? 0 : index * dealStaggerS,
                  ease: 'easeOut',
                  y: {
                    duration: reduce ? 0 : motionMs.base / 1000,
                    delay: reduce ? 0 : index * dealStaggerS,
                  },
                }}
              >
                <PlayingCard card={card} selected={selected} />
              </motion.div>
            </motion.button>
          )
        })}
      </div>
    </div>
  )
}
