import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import {
  AnimatePresence,
  LayoutGroup,
  MotionConfig,
  motion,
  type TargetAndTransition,
} from 'motion/react'
import { HeaderAction } from '../app/AppShell'
import {
  useMotionLayoutRef,
  useReducedMotionPreference,
} from '../appearance/MotionPreferences'
import DifficultyPicker from '../app/DifficultyPicker'
import PlayingCard from '../cards/PlayingCard'
import Hand from '../hand/Hand'
import { useHandSelection } from '../hand/useHandSelection'
import type { GameClient } from '../net/client'
import type { Card, Difficulty, GameState, Member } from '../protocol/types'
import type { TelegramAdapter } from '../telegram/adapter'
import { useTelegramBackButton } from '../telegram/backButton'
import { actionAvailability, type FeedbackGroup } from './actions'
import {
  placementLabel,
  seatLabel,
  tableModel,
  type OpponentSeat,
  type StandingRow,
} from './model'
import { motionMs, planTransition } from './motion'
import { useGameActions } from './useGameActions'
import './GameTable.css'

interface GameTableProps {
  game: GameState
  members: readonly Member[]
  client: GameClient
  // False while the client reconnects: the board stays, but nothing can be sent.
  connected: boolean
  // Shown in place of the action feedback while not connected.
  connectionNotice?: ReactNode
  telegram?: TelegramAdapter
}

// Where a card can come from or go to: an opponent seat's card back, or the
// local player's strip.
type Place = OpponentSeat['position'] | 'self'

const seconds = (ms: number) => ms / 1000
// Enters never run under reduced motion, so only the base duration exists.
const enterMs = motionMs.base

// The whole started-game screen. Seat and trick geometry is fixed by
// GameTable.css so no game state moves anything.
export default function GameTable({
  game,
  members,
  client,
  connected,
  connectionNotice,
  telegram,
}: GameTableProps) {
  const reduce = useReducedMotionPreference()
  // The previous state is stored during render, not read from a mutated ref.
  // `epoch` changes whenever motion must end at once (a snap, or the page
  // returning to the foreground): the motion containers remount and every
  // layoutId is renamed, so nothing flies from or lingers on the old board.
  const [tracked, setTracked] = useState(() => ({
    game,
    prev: null as GameState | null,
    transition: planTransition(null, game),
    step: 0,
    epoch: 0,
  }))
  if (
    tracked.game.game_id !== game.game_id ||
    tracked.game.game_revision !== game.game_revision
  ) {
    const transition = planTransition(tracked.game, game)
    setTracked({
      game,
      prev: tracked.game,
      transition,
      step: tracked.step + 1,
      // A rematch deals onto a new game, so the old board must not linger.
      epoch:
        tracked.epoch +
        (transition.kind === 'snap' ||
        (transition.kind === 'deal' && tracked.game.game_id !== game.game_id)
          ? 1
          : 0),
    })
  }
  const { prev, transition, step, epoch } = tracked
  // Animation frames pause in the background, so motion that was running (or
  // that began while hidden) is ended on return. A page that was idle keeps its
  // board, and its focus. Written only in effects and handlers, never in render.
  const settling = useRef({ startedAt: 0, unsettled: false })
  useEffect(() => {
    settling.current.startedAt =
      reduce || transition.kind === 'snap' ? 0 : performance.now()
    settling.current.unsettled =
      !reduce &&
      transition.kind !== 'snap' &&
      document.visibilityState === 'hidden'
    // Keyed on the step: a visibility snap does not restart the clock.
  }, [step])
  useEffect(() => {
    function onVisibility() {
      const state = settling.current
      if (document.visibilityState === 'hidden') {
        const running =
          state.startedAt > 0 &&
          performance.now() - state.startedAt < 2 * motionMs.slow
        state.unsettled = state.unsettled || running
      } else if (state.unsettled) {
        state.unsettled = false
        state.startedAt = 0
        setTracked((t) => ({
          ...t,
          transition: { kind: 'snap' },
          epoch: t.epoch + 1,
        }))
      }
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])
  const [exitedStep, setExitedStep] = useState(-1)
  useLayoutEffect(() => {
    if (reduce) {
      setExitedStep(step)
      settling.current = { startedAt: 0, unsettled: false }
    }
  }, [reduce, step])

  // Selection stays here, local to the view; the game client never sees it.
  const { selectedKeys, selectedCards, toggle } = useHandSelection(game)
  const { pending, feedback, submit, handTap } = useGameActions(
    client,
    game,
    members,
    telegram,
  )
  const telegramRef = useRef(telegram)
  telegramRef.current = telegram
  const prevWinGameRef = useRef<GameState | null>(null)
  const celebratedGameIdRef = useRef<string | null>(null)
  useEffect(() => {
    const prevGame = prevWinGameRef.current
    prevWinGameRef.current = game
    if (
      prevGame !== null &&
      prevGame.game_id === game.game_id &&
      prevGame.placements[0] !== game.seat &&
      game.placements[0] === game.seat &&
      celebratedGameIdRef.current !== game.game_id
    ) {
      celebratedGameIdRef.current = game.game_id
      telegramRef.current?.hapticNotification('success')
    }
  }, [game])
  const model = tableModel(game, members, pending?.action === 'rematch')
  // Leaving is confirmed inline, in place of the Play and Pass row.
  const [confirmingLeave, setConfirmingLeave] = useState(false)
  const stayButton = useRef<HTMLButtonElement>(null)
  const leaveQuestionId = useId()
  useTelegramBackButton(telegram, confirmingLeave, () =>
    setConfirmingLeave(false),
  )
  useEffect(() => {
    if (confirmingLeave) {
      stayButton.current?.focus()
    }
  }, [confirmingLeave])
  const room = client.getSnapshot().room
  const roomCode = room?.room_code
  // Only the host can send a finished game back to the lobby.
  const isHost = room !== null && room.host_id === room.self_player_id
  // Alone with bots, leaving deletes the room; no one is left to go anywhere.
  const practice =
    members.filter((member) => member.kind !== 'bot').length === 1
  // The bots' difficulty when they all share one; null when they differ.
  const botDifficulties = new Set(
    members.filter((member) => member.kind === 'bot').map((m) => m.difficulty),
  )
  const botDifficulty =
    botDifficulties.size === 1 ? ([...botDifficulties][0] ?? null) : null
  // A choice belongs to the game it was made in, so each game-over starts
  // again from the bots' own difficulty.
  const [choice, setChoice] = useState<{
    gameId: string
    difficulty: Difficulty
  } | null>(null)
  const selectedDifficulty =
    choice?.gameId === game.game_id ? choice.difficulty : botDifficulty
  const leaveConsequence = practice
    ? game.complete
      ? 'This closes the room.'
      : 'This ends the practice game.'
    : game.complete
      ? 'The others will go back to the lobby.'
      : 'A bot will take your seat.'
  const { canPlay, canPass } = actionAvailability(
    game,
    selectedCards.length,
    pending !== null,
  )
  const feedbackShown =
    feedback !== null && !(!connected && feedback.group === 'not_sent')
  const seat = (position: OpponentSeat['position']) =>
    model.opponents.find((opponent) => opponent.position === position)!
  const placeOf = (seatIndex: number): Place | null =>
    seatIndex === game.seat
      ? 'self'
      : (model.opponents.find((o) => o.seat === seatIndex)?.position ?? null)
  const trick = game.current_play.cards
  const scope = String(epoch)
  // Badges and rings enter only for an animated step, never on a snap or
  // mount — and never under reduced motion, where they appear statically.
  const enter = !reduce && ['play', 'pass', 'reset'].includes(transition.kind)
  // The old trick stays only as an inert exit copy, for this step alone.
  const exiting =
    !reduce &&
    prev !== null &&
    exitedStep !== step &&
    (transition.kind === 'reset' ||
      (transition.kind === 'play' && transition.replaced))
      ? prev.current_play.cards
      : []
  const from =
    transition.kind === 'play' && transition.seat !== game.seat
      ? placeOf(transition.seat)
      : null
  const seatProps = { enter }
  // The seat that won; -1 while the game is on.
  const winner = game.complete ? game.winner : -1

  return (
    <MotionConfig reducedMotion="never">
      <LayoutGroup>
        <div className="game-table">
          {roomCode !== undefined && (
            <HeaderAction>
              <button
                type="button"
                className="secondary header-leave"
                aria-label={`Leave room ${roomCode}`}
                disabled={!connected || pending !== null || confirmingLeave}
                onClick={() => setConfirmingLeave(true)}
              >
                Leave
              </button>
            </HeaderAction>
          )}
          <div className="table-surface" key={`surface-${epoch}`}>
            <Seat seat={seat('top')} {...seatProps} winner={winner} />
            <div className="table-middle">
              <Seat seat={seat('left')} {...seatProps} winner={winner} />
              <div className="trick-area">
                {game.complete && model.standings.length > 0 ? (
                  <>
                    {model.result !== null && (
                      <TrickResult text={model.result} enter={enter} />
                    )}
                    <Standings rows={model.standings} enter={enter} />
                    <p className="trick-caption" role="status">
                      {model.caption}
                    </p>
                  </>
                ) : (
                  <>
                    <div className="trick-stage">
                      {exiting.length > 0 && (
                        <div className="trick-exit">
                          {exiting.map((card) => (
                            <ExitCard
                              key={`${step}-${card.rank}-${card.suit}`}
                              card={card}
                              slideTo={
                                transition.kind === 'reset'
                                  ? placeOf(transition.winner)
                                  : null
                              }
                              onDone={() => setExitedStep(step)}
                            />
                          ))}
                        </div>
                      )}
                      {trick.length === 0 ? (
                        <div className="trick-placeholder" aria-hidden="true" />
                      ) : (
                        <div className="trick-cards">
                          {trick.map((card) => (
                            <TrickCard
                              key={`${card.rank}-${card.suit}`}
                              card={card}
                              scope={scope}
                              from={from}
                              crossfade={transition.kind === 'play'}
                            />
                          ))}
                        </div>
                      )}
                    </div>
                    {model.result !== null && (
                      <TrickResult text={model.result} enter={enter} />
                    )}
                    <p className="trick-caption" role="status">
                      {model.caption}
                    </p>
                  </>
                )}
              </div>
              <Seat seat={seat('right')} {...seatProps} winner={winner} />
            </div>
            <div className="you-strip" data-anchor="self">
              <span className="you-label">
                {winner === game.seat && <Ring enter={enter} kind="result" />}
                You
              </span>
              {model.self.placement !== null && (
                <PlacementBadge place={model.self.placement} enter={enter} />
              )}
              {model.self.active && <Badge kind="turn" enter={enter} />}
              <AnimatePresence>
                {model.self.passed && (
                  <Badge key="passed" kind="passed" enter={enter} />
                )}
              </AnimatePresence>
              {model.self.ready && <Badge kind="ready" />}
            </div>
          </div>
          <div className="table-actions" aria-busy={pending !== null}>
            {!connected && connectionNotice ? (
              connectionNotice
            ) : confirmingLeave ? (
              <p
                id={leaveQuestionId}
                className="action-feedback leave-question"
              >
                {`Leave room ${roomCode}? ${leaveConsequence}`}
              </p>
            ) : (
              <p
                className="action-feedback"
                role="alert"
                data-group={feedbackShown ? feedback.group : undefined}
              >
                {feedbackShown && (
                  <>
                    <FeedbackIcon group={feedback.group} />
                    <span className="action-feedback-text">
                      {feedback.text}
                    </span>
                  </>
                )}
              </p>
            )}
            {game.complete && practice && (
              <div className={confirmingLeave ? 'picker-hidden' : undefined}>
                <DifficultyPicker
                  value={selectedDifficulty}
                  onChange={(difficulty) =>
                    setChoice({ gameId: game.game_id, difficulty })
                  }
                  disabled={model.self.ready || pending !== null || !connected}
                />
              </div>
            )}
            <div className="action-row">
              {confirmingLeave ? (
                <>
                  <button
                    type="button"
                    disabled={!connected}
                    aria-describedby={leaveQuestionId}
                    onClick={() => {
                      setConfirmingLeave(false)
                      submit('leave', [])
                    }}
                  >
                    Leave
                  </button>
                  <button
                    ref={stayButton}
                    type="button"
                    aria-describedby={leaveQuestionId}
                    className="secondary"
                    onClick={() => setConfirmingLeave(false)}
                  >
                    Stay
                  </button>
                </>
              ) : game.complete ? (
                <>
                  {isHost && (
                    <ActionButton
                      label="Back to lobby"
                      busyLabel={'Returning\u2026'}
                      busy={pending?.action === 'lobby'}
                      className="secondary"
                      disabled={pending !== null || !connected}
                      onClick={() => submit('lobby', [])}
                    />
                  )}
                  <ActionButton
                    label={model.self.ready ? 'Ready \u2713' : 'Rematch'}
                    busyLabel={'Waiting\u2026'}
                    busy={!model.self.ready && pending?.action === 'rematch'}
                    // Alone in the row, Rematch fills it; beside Back to lobby it shares it.
                    className={`${isHost ? '' : 'rematch'} ${model.self.ready ? 'ready' : ''}`.trim()}
                    disabled={
                      model.self.ready || pending !== null || !connected
                    }
                    onClick={() =>
                      submit(
                        'rematch',
                        [],
                        practice &&
                          selectedDifficulty !== null &&
                          selectedDifficulty !== botDifficulty
                          ? selectedDifficulty
                          : undefined,
                      )
                    }
                  />
                </>
              ) : model.self.placement !== null ? (
                <button type="button" className="passed" disabled>
                  {`Finished ${placementLabel(model.self.placement)}, waiting`}
                </button>
              ) : model.self.passed && !model.self.active ? (
                <button type="button" className="passed" disabled>
                  Passed until next round
                </button>
              ) : (
                <>
                  <ActionButton
                    label="Pass"
                    busyLabel={'Passing\u2026'}
                    busy={pending?.action === 'pass'}
                    className="secondary"
                    disabled={!canPass || !connected}
                    onClick={() => submit('pass', [])}
                  />
                  <ActionButton
                    label="Play"
                    busyLabel={'Playing\u2026'}
                    busy={pending?.action === 'play'}
                    disabled={!canPlay || !connected}
                    onClick={() => submit('play', selectedCards)}
                  />
                </>
              )}
            </div>
          </div>
          <Hand
            key={`hand-${epoch}`}
            cards={game.hand}
            selectedKeys={selectedKeys}
            scope={scope}
            deal={transition.kind === 'deal'}
            disabled={game.complete || model.self.placement !== null}
            onToggle={(card) => {
              toggle(card)
              handTap()
              telegram?.hapticSelectionChanged()
            }}
          />
        </div>
      </LayoutGroup>
    </MotionConfig>
  )
}

// Distance from `el`'s centre to the centre of the anchor at `place`.
function offsetTo(el: HTMLElement, place: Place) {
  const anchor = el
    .closest('.game-table')
    ?.querySelector<HTMLElement>(`[data-anchor="${place}"]`)
  if (!anchor) return null
  const a = anchor.getBoundingClientRect()
  const b = el.getBoundingClientRect()
  if (b.width === 0) return null
  return {
    x: a.left + a.width / 2 - (b.left + b.width / 2),
    y: a.top + a.height / 2 - (b.top + b.height / 2),
    scale: a.width / b.width,
  }
}

// A live trick card. A local play shares its layoutId with the hand card, so
// Motion flies it from the hand. An opponent's card has no partner; it grows
// out of the seat's card back instead.
function TrickCard({
  card,
  scope,
  from,
  crossfade,
}: {
  card: Card
  scope: string
  from: Place | null
  crossfade: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  const inner = useRef<HTMLDivElement>(null)
  const registerLayout = useMotionLayoutRef()
  const layoutRef = useCallback(
    (element: HTMLDivElement | null) => {
      ref.current = element
      return registerLayout(element)
    },
    [registerLayout],
  )
  const reduce = useReducedMotionPreference()
  const entered = useRef(false)
  const [entrance, setEntrance] = useState<TargetAndTransition>()
  useLayoutEffect(() => {
    if (reduce) {
      entered.current = true
      inner.current!.style.transform = 'none'
      setEntrance({ x: 0, y: 0, scale: 1, opacity: 1 })
      return
    }
    if (entered.current) return
    entered.current = true
    const start = from && offsetTo(ref.current!, from)
    if (start) {
      // Motion starts its keyframes on the next frame, so pose the card at the
      // seat now, before the first paint, to avoid a flash at the trick.
      const el = inner.current!
      el.style.transform = `translate(${start.x}px, ${start.y}px) scale(${start.scale})`
      setEntrance({
        x: [start.x, 0],
        y: [start.y, 0],
        scale: [start.scale, 1],
      })
    }
  }, [from, reduce])
  // Reduced motion drops movement, so a new play fades in instead.
  const fadeIn = reduce && crossfade
  return (
    <motion.div
      ref={layoutRef}
      className="trick-card"
      layoutId={`${scope}-card-${card.rank}-${card.suit}`}
      initial={fadeIn ? { opacity: 0 } : undefined}
      animate={fadeIn ? { opacity: 1 } : undefined}
      transition={{
        layout: {
          duration: reduce ? 0 : seconds(motionMs.slow),
          ease: 'easeOut',
        },
        opacity: { duration: seconds(motionMs.fast), ease: 'easeOut' },
      }}
    >
      <motion.div
        ref={inner}
        animate={entrance}
        transition={{
          duration: seconds(reduce ? motionMs.fast : motionMs.slow),
          ease: 'easeOut',
          x: { duration: reduce ? 0 : seconds(motionMs.slow) },
          y: { duration: reduce ? 0 : seconds(motionMs.slow) },
          scale: { duration: reduce ? 0 : seconds(motionMs.slow) },
        }}
      >
        <PlayingCard card={card} />
      </motion.div>
    </motion.div>
  )
}

// A card that has left the trick. It is a copy: hidden from assistive
// technology and untappable, and it goes after one animation or when the next
// state arrives. A cleared trick slides toward `slideTo` while fading; a
// replaced one only fades under the new play.
function ExitCard({
  card,
  slideTo,
  onDone,
}: {
  card: Card
  slideTo: Place | null
  onDone: () => void
}) {
  const ref = useRef<HTMLDivElement>(null)
  const reduce = useReducedMotionPreference()
  // Unset until measured, so the only animation that runs is the exit itself.
  const [target, setTarget] = useState<TargetAndTransition>()
  useLayoutEffect(() => {
    // Reduced motion fades in place; the slide would otherwise jump.
    const shift = slideTo && !reduce && offsetTo(ref.current!, slideTo)
    setTarget({ opacity: 0, ...(shift && { x: shift.x, y: shift.y }) })
  }, [slideTo, reduce])
  const ms = reduce
    ? motionMs.fast
    : slideTo === null
      ? motionMs.base
      : motionMs.slow
  return (
    <motion.div
      ref={ref}
      className="trick-card"
      aria-hidden="true"
      style={{ pointerEvents: 'none' }}
      initial={{ opacity: 1 }}
      animate={target}
      transition={{ duration: seconds(ms), ease: 'easeOut' }}
      onAnimationComplete={onDone}
    >
      <PlayingCard card={card} />
    </motion.div>
  )
}

// The visible parts are hidden from assistive technology; the label span
// carries the whole seat state, and mobile screen readers can land on it.
function Seat({
  seat,
  enter,
  winner,
}: {
  seat: OpponentSeat
  enter: boolean
  winner: number
}) {
  const labelId = useId()
  return (
    <div
      className={`seat${seat.position === 'top' ? ' seat-top' : ''}`}
      role="group"
      aria-labelledby={labelId}
    >
      {(seat.active || seat.seat === winner) && (
        <Ring enter={enter} kind={seat.seat === winner ? 'result' : 'turn'} />
      )}
      <span id={labelId} className="seat-label">
        {seatLabel(seat)}
      </span>
      <div
        className={`seat-cards${seat.placement !== null && seat.count === 0 ? ' seat-cards-finished' : ''}`}
        aria-hidden="true"
      >
        <div className="seat-back" data-anchor={seat.position}>
          <PlayingCard faceDown />
        </div>
        <span className="seat-count">{seat.count}</span>
        {seat.placement !== null && seat.count === 0 && (
          <SeatMedallion place={seat.placement} enter={enter} />
        )}
      </div>
      <span
        className={`seat-name${seat.bot !== null ? ' seat-name-bot' : ''}`}
        aria-hidden="true"
      >
        {seat.name}
      </span>
      <div className="seat-badges" aria-hidden="true">
        {seat.bot !== null && <Badge kind="bot" />}
        {seat.placement !== null && seat.count > 0 && (
          <PlacementBadge place={seat.placement} enter={enter} />
        )}
        {seat.active && <Badge kind="turn" enter={enter} />}
        <AnimatePresence>
          {seat.passed && <Badge key="passed" kind="passed" enter={enter} />}
        </AnimatePresence>
        {seat.standIn && <Badge kind="standIn" />}
        {seat.offline && <Badge kind="offline" />}
        {seat.ready && <Badge kind="ready" />}
      </div>
    </div>
  )
}

// Outlines the seat to act, and after the game the winner, which is also
// named in the result text. It fades and scales in when `enter`.
function Ring({ enter, kind }: { enter: boolean; kind: 'turn' | 'result' }) {
  const reduce = useReducedMotionPreference()
  return (
    <motion.span
      className={`seat-ring${kind === 'result' ? ' seat-ring-result' : ''}`}
      aria-hidden="true"
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.9 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    />
  )
}

// The game result, above the final trick. Text carries it; the entrance only
// draws the eye, and reduced motion keeps the fade. The accessible text is one
// string; the visible copy shortens a long winner name but never the verb.
function TrickResult({ text, enter }: { text: string; enter: boolean }) {
  const reduce = useReducedMotionPreference()
  const verb = text.endsWith(' wins') ? ' wins' : ''
  return (
    <motion.div
      className="trick-result"
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.9 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    >
      <p className="trick-result-text">{text}</p>
      <span className="trick-result-visible" aria-hidden="true">
        <span className="trick-result-name">
          {text.slice(0, text.length - verb.length)}
        </span>
        {verb && <span className="trick-result-verb">{verb}</span>}
      </span>
    </motion.div>
  )
}

const badges = {
  // Fixed identity, first in the stack, so it never animates or moves.
  bot: {
    text: 'Bot',
    // Robot head: antenna, face, eyes.
    icon: (
      <>
        <path d="M6 1v2" stroke="currentColor" />
        <rect
          x="1.5"
          y="3"
          width="9"
          height="7"
          rx="1.5"
          fill="none"
          stroke="currentColor"
        />
        <circle cx="4.25" cy="6.5" r="1" fill="currentColor" />
        <circle cx="7.75" cy="6.5" r="1" fill="currentColor" />
      </>
    ),
  },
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
  ready: {
    text: 'Ready',
    // Check mark.
    icon: (
      <path
        d="M2.5 6.5 5 9l4.5-6"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
      />
    ),
  },
  // Text only: the icon would not fit the seat's width beside the full label.
  standIn: { text: 'Bot playing', icon: null },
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

// Turn and Passed fade and scale in when `enter`; Ready just appears. The server clears Passed only
// when the trick resets, so its exit is the fade that goes with the trick.
function Badge({
  kind,
  enter = false,
}: {
  kind: keyof typeof badges
  enter?: boolean
}) {
  const { text, icon } = badges[kind]
  const reduce = useReducedMotionPreference()
  return (
    <motion.span
      className={`badge-state badge-${kind}`}
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.8 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      exit={{
        opacity: 0,
        transition: {
          duration: seconds(reduce ? motionMs.fast : motionMs.slow),
        },
      }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    >
      {icon && (
        <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
          {icon}
        </svg>
      )}
      {text}
    </motion.span>
  )
}

function Standings({
  rows,
  enter,
}: {
  rows: readonly StandingRow[]
  enter: boolean
}) {
  const reduce = useReducedMotionPreference()
  return (
    <motion.ol
      className="standings"
      aria-label="Final rankings"
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.94 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    >
      {rows.map((row) => (
        <li
          key={row.seat}
          className={`standing-row${row.place === 1 ? ' standing-row-first' : ''}${row.self ? ' standing-row-self' : ''}`}
        >
          <span
            className={`standing-rank${row.place === 1 ? ' standing-rank-first' : ''}`}
          >
            {row.place === 1 && (
              <svg
                viewBox="0 0 12 12"
                width="11"
                height="11"
                aria-hidden="true"
              >
                <path
                  d="M6 1.25 7.45 4.2l3.25.47-2.35 2.29.56 3.24L6 8.67 3.09 10.2l.56-3.24L1.3 4.67l3.25-.47Z"
                  fill="currentColor"
                />
              </svg>
            )}
            {placementLabel(row.place)}
          </span>
          <span className="standing-name">{row.name}</span>
          {row.cardsLeft > 0 && (
            <span className="standing-cards">{`${row.cardsLeft} left`}</span>
          )}
        </li>
      ))}
    </motion.ol>
  )
}

function SeatMedallion({ place, enter }: { place: number; enter: boolean }) {
  const reduce = useReducedMotionPreference()
  const first = place === 1
  return (
    <motion.span
      className={`seat-medallion${first ? ' seat-medallion-first' : ''}`}
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.85 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    >
      {first && (
        <svg viewBox="0 0 12 12" width="13" height="13" aria-hidden="true">
          <path
            d="M6 1.25 7.45 4.2l3.25.47-2.35 2.29.56 3.24L6 8.67 3.09 10.2l.56-3.24L1.3 4.67l3.25-.47Z"
            fill="currentColor"
          />
        </svg>
      )}
      {placementLabel(place)}
    </motion.span>
  )
}

function PlacementBadge({
  place,
  enter = false,
}: {
  place: number
  enter?: boolean
}) {
  const reduce = useReducedMotionPreference()
  const first = place === 1
  return (
    <motion.span
      className={`badge-state badge-place${first ? ' badge-place-first' : ''}`}
      initial={enter ? { opacity: 0, scale: reduce ? 1 : 0.8 } : false}
      animate={{ opacity: 1, scale: reduce ? [1, 1] : 1 }}
      transition={{
        duration: seconds(enterMs),
        ease: 'easeOut',
        scale: { duration: reduce ? 0 : seconds(motionMs.base) },
      }}
    >
      <svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true">
        {first ? (
          <path
            d="M6 1.25 7.45 4.2l3.25.47-2.35 2.29.56 3.24L6 8.67 3.09 10.2l.56-3.24L1.3 4.67l3.25-.47Z"
            fill="currentColor"
          />
        ) : (
          <circle
            cx="6"
            cy="6"
            r="4.25"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
          />
        )}
      </svg>
      {placementLabel(place)}
    </motion.span>
  )
}

// A distinct shape per group, so the four never rely on color or wording alone.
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
  // Circled "i": information, not a problem.
  seat_taken: (
    <>
      <circle cx="6" cy="6" r="4.5" fill="none" stroke="currentColor" />
      <path d="M6 5.5v3" stroke="currentColor" strokeWidth="1.5" />
      <circle cx="6" cy="3.75" r="0.9" fill="currentColor" />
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
