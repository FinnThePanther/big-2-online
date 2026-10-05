import { useId } from 'react'
import PlayingCard from '../cards/PlayingCard'
import Hand from '../hand/Hand'
import { useHandSelection } from '../hand/useHandSelection'
import type { GameState, Member } from '../protocol/types'
import { seatLabel, tableModel, type OpponentSeat } from './model'
import './GameTable.css'

interface GameTableProps {
  game: GameState
  members: readonly Member[]
}

// The whole started-game screen. Seat and trick geometry is fixed by
// GameTable.css so no game state moves anything.
export default function GameTable({ game, members }: GameTableProps) {
  const model = tableModel(game, members)
  // Selection stays here, local to the view; the game client never sees it.
  const { selectedKeys, toggle } = useHandSelection(game)
  const seat = (position: OpponentSeat['position']) =>
    model.opponents.find((opponent) => opponent.position === position)!
  const trick = game.current_play.cards

  return (
    <div className="game-table">
      <div className="table-surface">
        <Seat seat={seat('top')} />
        <div className="table-middle">
          <Seat seat={seat('left')} />
          <div className="trick-area">
            {trick.length === 0 ? (
              <div className="trick-placeholder" aria-hidden="true" />
            ) : (
              <div className="trick-cards">
                {trick.map((card) => (
                  <div key={`${card.rank}-${card.suit}`} className="trick-card">
                    <PlayingCard card={card} />
                  </div>
                ))}
              </div>
            )}
            <p className="trick-caption" role="status">
              {model.caption}
            </p>
          </div>
          <Seat seat={seat('right')} />
        </div>
        <div className="you-strip">
          <span className="you-label">You</span>
          {model.self.active && <Badge kind="turn" />}
          {model.self.passed && <Badge kind="passed" />}
        </div>
      </div>
      <div className="table-actions" />
      <Hand cards={game.hand} selectedKeys={selectedKeys} onToggle={toggle} />
    </div>
  )
}

// The visible parts are hidden from assistive technology; the label span
// carries the whole seat state, and mobile screen readers can land on it.
function Seat({ seat }: { seat: OpponentSeat }) {
  const labelId = useId()
  return (
    <div
      className={seat.active ? 'seat seat-active' : 'seat'}
      role="group"
      aria-labelledby={labelId}
    >
      <span id={labelId} className="seat-label">
        {seatLabel(seat)}
      </span>
      <div className="seat-cards" aria-hidden="true">
        <div className="seat-back">
          <PlayingCard faceDown />
        </div>
        <span className="seat-count">{seat.count}</span>
      </div>
      <span className="seat-name" aria-hidden="true">
        {seat.name}
      </span>
      <div className="seat-badges" aria-hidden="true">
        {seat.active && <Badge kind="turn" />}
        {seat.passed && <Badge kind="passed" />}
        {seat.offline && <Badge kind="offline" />}
      </div>
    </div>
  )
}

const badges = {
  turn: {
    text: 'Turn',
    // Play triangle.
    icon: <path d="M3 1.5 10 6 3 10.5Z" fill="currentColor" />,
  },
  passed: {
    text: 'Passed',
    // Circled dash.
    icon: (
      <>
        <circle cx="6" cy="6" r="4.5" fill="none" stroke="currentColor" />
        <path d="M3.5 6h5" stroke="currentColor" strokeWidth="1.5" />
      </>
    ),
  },
  offline: {
    text: 'Offline',
    // Circle with a slash.
    icon: (
      <>
        <circle cx="6" cy="6" r="4.5" fill="none" stroke="currentColor" />
        <path d="M2.8 9.2 9.2 2.8" stroke="currentColor" strokeWidth="1.5" />
      </>
    ),
  },
}

function Badge({ kind }: { kind: keyof typeof badges }) {
  const { text, icon } = badges[kind]
  return (
    <span className={`badge-state badge-${kind}`}>
      <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
        {icon}
      </svg>
      {text}
    </span>
  )
}
