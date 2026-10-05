import { useId, type ReactNode } from 'react'
import PlayingCard from '../cards/PlayingCard'
import Hand from '../hand/Hand'
import { useHandSelection } from '../hand/useHandSelection'
import type { GameClient } from '../net/client'
import type { GameState, Member } from '../protocol/types'
import { actionAvailability, type FeedbackGroup } from './actions'
import { seatLabel, tableModel, type OpponentSeat } from './model'
import { useGameActions } from './useGameActions'
import './GameTable.css'

interface GameTableProps {
  game: GameState
  members: readonly Member[]
  client: GameClient
}

// The whole started-game screen. Seat and trick geometry is fixed by
// GameTable.css so no game state moves anything.
export default function GameTable({ game, members, client }: GameTableProps) {
  const model = tableModel(game, members)
  // Selection stays here, local to the view; the game client never sees it.
  const { selectedKeys, selectedCards, toggle } = useHandSelection(game)
  const { pending, feedback, submit, handTap } = useGameActions(client, game)
  const { canPlay, canPass } = actionAvailability(
    game,
    selectedCards.length,
    pending !== null,
  )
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
      <div className="table-actions" aria-busy={pending !== null}>
        <p
          className="action-feedback"
          role="alert"
          data-group={feedback?.group}
        >
          {feedback !== null && (
            <>
              <FeedbackIcon group={feedback.group} />
              <span className="action-feedback-text">{feedback.text}</span>
            </>
          )}
        </p>
        <div className="action-row">
          <ActionButton
            label="Pass"
            busyLabel={'Passing\u2026'}
            busy={pending?.action === 'pass'}
            className="secondary"
            disabled={!canPass}
            onClick={() => submit('pass', [])}
          />
          <ActionButton
            label="Play"
            busyLabel={'Playing\u2026'}
            busy={pending?.action === 'play'}
            disabled={!canPlay}
            onClick={() => submit('play', selectedCards)}
          />
        </div>
      </div>
      <Hand
        cards={game.hand}
        selectedKeys={selectedKeys}
        onToggle={(card) => {
          toggle(card)
          handTap()
        }}
      />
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

// A distinct shape per group, so the three never rely on color or wording alone.
const feedbackIcons: Record<FeedbackGroup, ReactNode> = {
  // Circled cross.
  not_allowed: (
    <>
      <circle cx="6" cy="6" r="4.5" fill="none" stroke="currentColor" />
      <path d="M4 4l4 4M8 4 4 8" stroke="currentColor" strokeWidth="1.5" />
    </>
  ),
  // Circular arrow.
  out_of_date: (
    <>
      <path
        d="M10 6a4 4 0 1 1-1.2-2.8"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
      />
      <path d="M10.5 1v3.5H7Z" fill="currentColor" />
    </>
  ),
  // Signal bars with a slash.
  not_sent: (
    <>
      <path
        d="M1.5 10V8M5 10V6M8.5 10V3"
        stroke="currentColor"
        strokeWidth="2"
      />
      <path d="M1 1.5 11 11" stroke="currentColor" strokeWidth="1.5" />
    </>
  ),
}

function FeedbackIcon({ group }: { group: FeedbackGroup }) {
  return (
    <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
      {feedbackIcons[group]}
    </svg>
  )
}

interface ActionButtonProps {
  label: string
  busyLabel: string
  busy: boolean
  className?: string
  disabled: boolean
  onClick: () => void
}

function ActionButton({
  label,
  busyLabel,
  busy,
  className,
  disabled,
  onClick,
}: ActionButtonProps) {
  return (
    <button
      type="button"
      className={className}
      disabled={disabled}
      onClick={onClick}
    >
      {busy && <Hourglass />}
      {busy ? busyLabel : label}
    </button>
  )
}

// Static on purpose: the pending state adds no motion.
function Hourglass() {
  return (
    <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
      <path
        d="M2.5 1h7M2.5 11h7M3.5 1c0 3 2.5 3.5 2.5 5S3.5 8 3.5 11M8.5 1c0 3-2.5 3.5-2.5 5S8.5 8 8.5 11"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.25"
      />
    </svg>
  )
}
