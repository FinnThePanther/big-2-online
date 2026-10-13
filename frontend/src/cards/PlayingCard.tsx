import { cardFaceUrl, cardLabel, faceDownLabel } from './cards'
import type { Card } from '../protocol/types'

// The face-down form cannot receive card data, so a hidden card cannot leak.
type PlayingCardProps =
  | { card: Card; selected?: boolean; faceDown?: never }
  | { faceDown: true; card?: never; selected?: never }

// Presentational only. The parent sets the width; the height follows 5:7.
export default function PlayingCard(props: PlayingCardProps) {
  if (props.faceDown) {
    return (
      <div className="playing-card" role="img" aria-label={faceDownLabel}>
        <svg
          className="playing-card-back"
          aria-hidden="true"
          focusable="false"
          viewBox="-120 -168 240 336"
          preserveAspectRatio="none"
        >
          <rect
            width="239"
            height="335"
            x="-119.5"
            y="-167.5"
            rx="12"
            ry="12"
          />
        </svg>
      </div>
    )
  }
  return (
    <div
      className={
        props.selected ? 'playing-card playing-card-selected' : 'playing-card'
      }
      role="img"
      aria-label={cardLabel(props.card)}
    >
      <img src={cardFaceUrl(props.card)} alt="" draggable={false} />
    </div>
  )
}
