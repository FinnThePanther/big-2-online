import { difficultyLabels, difficulties } from '../protocol/types'
import type { Difficulty } from '../protocol/types'

// The bot difficulty choice shared by the lobby, the entry screen and the solo
// game-over screen. A null value presses no option.
export default function DifficultyPicker({
  value,
  onChange,
  disabled,
}: {
  // Null presses neither option.
  value: Difficulty | null
  onChange: (difficulty: Difficulty) => void
  disabled: boolean
}) {
  return (
    <fieldset className="bot-picker">
      <legend>Bot difficulty</legend>
      {difficulties.map((option) => (
        <button
          key={option}
          type="button"
          className="secondary toggle"
          aria-pressed={option === value}
          disabled={disabled}
          onClick={() => onChange(option)}
        >
          {option === value && (
            <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
              <path
                d="M2.5 6.5 5 9l4.5-6"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.75"
              />
            </svg>
          )}
          {difficultyLabels[option]}
        </button>
      ))}
    </fieldset>
  )
}
