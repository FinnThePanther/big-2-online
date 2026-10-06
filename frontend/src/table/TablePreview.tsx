import {
  useEffect,
  useState,
  useSyncExternalStore,
  type CSSProperties,
} from 'react'
import GameTable from './GameTable'
import { createPreviewClient, type PreviewAnswer } from './previewClient'
import { preloadCardImages } from '../cards/cards'
import type { OutgoingCommand } from '../net/client'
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
// No fixture trick holds a card from the dealt hand: the same card in the hand
// and the trick would share a layout id.
const pair = { type: 2 as const, cards: [c(7, 1), c(7, 2)] }
const straight = {
  type: 4 as const,
  cards: [c(2, 1), c(3, 3), c(4, 4), c(5, 1), c(6, 2)],
}
const single = { type: 1 as const, cards: [c(12, 3)] }

// The local player is seat 0, so seat 1 is right, 2 is top and 3 is left. Only
// the start of the game is at revision 1, which plays the deal; every other
// fixture mounts mid-game and shows without motion.
function game(overrides: Partial<GameState>): GameState {
  return {
    game_id: 'preview-game',
    game_revision: 7,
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
    game: game({ game_revision: 1, opening: true }),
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

// Collapsed by default so the controls leave the board visible at phone width.
const corner: CSSProperties = {
  position: 'fixed',
  top: 0,
  zIndex: 10,
  display: 'flex',
  flexDirection: 'column',
  gap: '0.25rem',
}
const panel: CSSProperties = {
  padding: '0.25rem',
  font: '0.6875rem system-ui, sans-serif',
  background: 'rgb(255 255 255 / 0.85)',
}
const panelBody: CSSProperties = {
  display: 'flex',
  flexDirection: 'column',
  gap: '0.25rem',
}

const answers: readonly { label: string; answer: PreviewAnswer }[] = [
  {
    label: 'invalid_play',
    answer: { kind: 'rejected', code: 'invalid_play' },
  },
  {
    label: 'invalid_pass',
    answer: { kind: 'rejected', code: 'invalid_pass' },
  },
  { label: 'stale + snapshot', answer: { kind: 'stale' } },
  {
    label: 'internal_error',
    answer: { kind: 'rejected', code: 'internal_error' },
  },
  { label: 'accepted + state', answer: { kind: 'accepted' } },
]

// Review tooling: renders the real board from fixed room states. The control
// panels float over the board so they add no document height. Play and Pass go
// to a fake client that stays silent (pending) until an answer is injected; the
// waiting notice appears on its own after the real 10 s.
export default function TablePreview() {
  const [index, setIndex] = useState(0)
  const [long, setLong] = useState(false)
  // Bumping this restarts the fixture with a fresh fake client.
  const [reset, setReset] = useState(0)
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
        <PreviewBoard
          key={`${index}-${long}-${reset}`}
          initial={state}
          members={members}
        />
      </main>
      <div style={{ ...corner, left: 0 }}>
        <details style={panel} data-preview-controls>
          <summary>State</summary>
          <div style={panelBody}>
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
            <button
              type="button"
              onClick={() => setReset((value) => value + 1)}
            >
              Reset
            </button>
            <button
              type="button"
              onClick={() => {
                // Fixture 1 is revision 1 with a full hand.
                setIndex(0)
                setReset((value) => value + 1)
              }}
            >
              Replay deal
            </button>
          </div>
        </details>
      </div>
    </div>
  )
}

function PreviewBoard({
  initial,
  members,
}: {
  initial: GameState
  members: readonly Member[]
}) {
  const [sent, setSent] = useState<readonly OutgoingCommand[]>([])
  const [preview] = useState(() =>
    createPreviewClient(initial, members, setSent),
  )
  const { client, answer, opponent, burst, jump } = preview
  const room = useSyncExternalStore(client.subscribe, client.getSnapshot).room!
  const game = room.game!
  const opponentOnTurn =
    !game.complete && game.turn >= 0 && game.turn !== game.seat
  // A seat that passed cannot play until the trick resets.
  const passedOnTurn = opponentOnTurn && game.passed[game.turn]

  return (
    <>
      <GameTable game={game} members={room.members} client={client} />
      <div style={{ ...corner, right: 0, alignItems: 'flex-end' }}>
        <details style={panel} data-preview-controls>
          <summary>Answers</summary>
          <div style={panelBody}>
            <span>
              Sent:{' '}
              {sent.length === 0
                ? 'nothing'
                : sent.map((c) => c.type).join(', ')}
            </span>
            <span>Answer the last command:</span>
            {answers.map(({ label, answer: reply }) => (
              <button key={label} type="button" onClick={() => answer(reply)}>
                {label}
              </button>
            ))}
            <span>No answer: pending, then a notice after 10 s.</span>
          </div>
        </details>
        <details style={panel} data-preview-controls>
          <summary>Opponents</summary>
          <div style={panelBody}>
            <span>
              Opponent on turn (seat {opponentOnTurn ? game.turn : 'none'}):
            </span>
            {(
              [
                ['Plays', () => opponent('play')],
                ['Passes', () => opponent('pass')],
                ['Burst of 3', burst],
                ['Jump 2 revisions', jump],
              ] as const
            ).map(([label, act]) => (
              <button
                key={label}
                type="button"
                disabled={
                  !opponentOnTurn || (label === 'Plays' && passedOnTurn)
                }
                onClick={act}
              >
                {label}
              </button>
            ))}
          </div>
        </details>
      </div>
    </>
  )
}
