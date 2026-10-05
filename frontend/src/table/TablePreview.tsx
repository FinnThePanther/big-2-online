import { useEffect, useState, type CSSProperties } from 'react'
import GameTable from './GameTable'
import { preloadCardImages } from '../cards/cards'
import type { Card, GameState, Member, Rank, Suit } from '../protocol/types'

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit })

const names = ['You', 'Ann', 'Bea', 'Cy']
const longNames = [
  'You',
  'Maximilian the Magnificent Mouse',
  'Bartholomew Jedediah Featherston',
  'Wilhelmina Alexandrina Montague!',
]

// Deliberately unsorted deal order, like the hand preview.
const dealt: readonly Card[] = [
  c(13, 4),
  c(5, 3),
  c(1, 2),
  c(12, 1),
  c(8, 4),
  c(3, 2),
  c(10, 3),
  c(1, 1),
  c(9, 2),
  c(6, 1),
  c(11, 2),
  c(10, 1),
  c(13, 1),
]

const none = { type: 0 as const, cards: [] }
const pair = { type: 2 as const, cards: [c(6, 1), c(6, 2)] }
const straight = {
  type: 4 as const,
  cards: [c(2, 1), c(3, 2), c(4, 4), c(5, 3), c(6, 1)],
}
const single = { type: 1 as const, cards: [c(12, 3)] }

// The local player is seat 0, so seat 1 is right, 2 is top and 3 is left.
function game(overrides: Partial<GameState>): GameState {
  return {
    game_id: 'preview-game',
    game_revision: 1,
    seat: 0,
    hand: dealt,
    hand_counts: [13, 13, 13, 13],
    rules: { allow_triplets: false },
    turn: 0,
    current_play: none,
    last_player: -1,
    opening: false,
    passed: [false, false, false, false],
    pass_count: 0,
    complete: false,
    winner: -1,
    ...overrides,
  }
}

interface Fixture {
  label: string
  game: GameState
  offline?: number
}

const fixtures: readonly Fixture[] = [
  {
    label: '1 Start of game, local to lead',
    game: game({ opening: true }),
  },
  {
    label: '2 Trick in progress',
    game: game({
      hand: dealt.slice(0, 9),
      hand_counts: [9, 11, 8, 13],
      turn: 3,
      current_play: straight,
      last_player: 2,
    }),
  },
  {
    label: '3 Two opponents passed',
    game: game({
      hand: dealt.slice(0, 10),
      hand_counts: [10, 9, 8, 13],
      turn: 3,
      current_play: pair,
      last_player: 0,
      passed: [false, true, true, false],
      pass_count: 2,
    }),
  },
  {
    label: '4 Local turn, cards on the table',
    game: game({
      hand: dealt.slice(0, 7),
      hand_counts: [7, 3, 5, 2],
      turn: 0,
      current_play: single,
      last_player: 3,
      passed: [false, true, false, false],
      pass_count: 1,
    }),
  },
  {
    label: '5 Another player to act',
    game: game({
      hand: dealt.slice(0, 8),
      hand_counts: [8, 1, 4, 6],
      turn: 2,
      current_play: pair,
      last_player: 0,
    }),
  },
  {
    label: '6a Opponent offline',
    game: game({
      hand_counts: [13, 12, 10, 11],
      turn: 3,
      current_play: single,
      last_player: 0,
    }),
    offline: 1,
  },
  {
    label: '6b Opponent offline, their turn',
    game: game({
      hand_counts: [13, 12, 10, 11],
      turn: 1,
      current_play: single,
      last_player: 0,
    }),
    offline: 1,
  },
  {
    label: '7 Empty trick after reset',
    game: game({
      hand: dealt.slice(0, 6),
      hand_counts: [6, 4, 5, 3],
      turn: 1,
      passed: [false, false, false, false],
    }),
  },
  {
    label: '8 Game complete',
    game: game({
      hand: [],
      hand_counts: [0, 4, 5, 3],
      turn: -1,
      current_play: pair,
      last_player: 0,
      complete: true,
      winner: 0,
    }),
  },
]

const switcher: CSSProperties = {
  position: 'fixed',
  top: 0,
  left: 0,
  zIndex: 10,
  display: 'flex',
  flexDirection: 'column',
  gap: '0.25rem',
  padding: '0.25rem',
  font: '0.6875rem system-ui, sans-serif',
  background: 'rgb(255 255 255 / 0.85)',
}

// Review tooling: renders the real board from fixed room states. The switcher
// floats over the board so it adds no document height.
export default function TablePreview() {
  const [index, setIndex] = useState(0)
  const [long, setLong] = useState(false)
  const { game: state, offline } = fixtures[index]
  const members: Member[] = (long ? longNames : names).map((name, seat) => ({
    player_id: `preview-player-${seat}`,
    display_name: name,
    ready: true,
    connected: seat !== offline,
  }))

  useEffect(() => {
    void preloadCardImages()
  }, [])

  return (
    <div className="app-shell">
      <main>
        <GameTable game={state} members={members} />
      </main>
      <div style={switcher}>
        <select
          aria-label="State"
          value={index}
          onChange={(event) => setIndex(Number(event.target.value))}
        >
          {fixtures.map((fixture, i) => (
            <option key={fixture.label} value={i}>
              {fixture.label}
            </option>
          ))}
        </select>
        <label>
          <input
            type="checkbox"
            checked={long}
            onChange={(event) => setLong(event.target.checked)}
          />{' '}
          Long names
        </label>
      </div>
    </div>
  )
}
