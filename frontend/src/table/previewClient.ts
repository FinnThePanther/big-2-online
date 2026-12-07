import type { ClientSnapshot, GameClient, OutgoingCommand } from '../net/client'
import { Version } from '../protocol/types'
import type {
  Card,
  CommandResult,
  ErrorCode,
  GameState,
  Member,
  PlayRejectionReason,
  Rank,
  RoomState,
  ServerEvent,
  StateEvent,
} from '../protocol/types'

// Review tooling for ?table-preview only. A fake client that records what the
// board sends and answers only when a reviewer injects an answer, so pending,
// rejected and accepted states can be staged without a server.

export type PreviewAnswer =
  | { kind: 'rejected'; code: ErrorCode; reason?: PlayRejectionReason }
  | { kind: 'stale' }
  | { kind: 'accepted' }

export type OpponentAction = 'play' | 'pass'

export interface PreviewClient {
  client: GameClient
  answer: (answer: PreviewAnswer) => void
  // The opponent whose turn it is acts. Burst runs up to three actions about
  // 40 ms apart; jump applies up to two and emits only the final state, two
  // revisions on.
  opponent: (action: OpponentAction) => void
  burst: () => void
  jump: () => void
  // Completed game: an opponent asks for a rematch, or drops or rejoins. The
  // last of the four to be ready starts the next game, as the server does.
  readyOpponent: (seat: number) => void
  toggleOffline: (seat: number) => void
}

// Delay between an accepted result and its state, like a real round trip.
const stateDelayMs = 300

export function createPreviewClient(
  initial: GameState,
  members: readonly Member[],
  onSend: (sent: readonly OutgoingCommand[]) => void,
): PreviewClient {
  let room: RoomState = {
    room_code: 'PREVIEW',
    host_id: members[0].player_id,
    self_player_id: members[initial.seat].player_id,
    members,
    rules: initial.rules,
    started: true,
    room_revision: 1,
    game: initial,
  }
  // Replaced only when the room changes, so useSyncExternalStore sees a stable
  // snapshot between events.
  let snapshot: ClientSnapshot = { status: 'ready', room, close: null }
  const listeners = new Set<(event: ServerEvent | null) => void>()
  const sent: OutgoingCommand[] = []
  const ids: string[] = []
  let rematches = 0
  const game = () => room.game!
  // Cards already on the table, which opponents must not play again.
  const used = new Set(game().current_play.cards.map(key))

  function resultEvent(
    commandId: string,
    revision: number,
    error: ErrorCode | null,
    reason: PlayRejectionReason | null = null,
  ): CommandResult {
    const context = {
      version: Version as typeof Version,
      type: 'command_result' as const,
      room_code: room.room_code,
      room_revision: room.room_revision,
      game_id: game().game_id,
      game_revision: revision,
    }
    return error === null
      ? { ...context, command_id: commandId, status: 'accepted', error: null }
      : {
          ...context,
          command_id: commandId,
          status: 'rejected',
          error: { code: error, message: 'Preview rejection', reason },
        }
  }

  function emit(event: CommandResult | StateEvent) {
    if (event.type !== 'command_result') {
      room = event.state
      snapshot = { ...snapshot, room }
    }
    for (const listener of [...listeners]) {
      listener(event)
    }
  }

  function emitState(
    next: GameState,
    type: 'state_snapshot' | 'state_updated',
  ) {
    emit({
      version: Version,
      type,
      state: { ...room, room_revision: room.room_revision + 1, game: next },
    })
  }

  function setMembers(change: (member: Member, seat: number) => Member) {
    emit({
      version: Version,
      type: 'room_updated',
      state: {
        ...room,
        room_revision: room.room_revision + 1,
        members: room.members.map(change),
      },
    })
  }

  // Marks `seat` ready for a rematch; the fourth ready deals a fresh game for
  // the same seats, with every flag cleared.
  function ready(seat: number) {
    if (room.members.every((member, i) => member.ready || i === seat)) {
      const current = game()
      used.clear()
      rematches += 1
      emit({
        version: Version,
        type: 'game_started',
        state: {
          ...room,
          room_revision: room.room_revision + 1,
          members: room.members.map((member) => ({ ...member, ready: false })),
          game: {
            ...current,
            game_id: `preview-rematch-${rematches}`,
            game_revision: 1,
            // A different hand from the one just played.
            hand: deck.filter((_, i) => i % 4 === rematches % 4),
            hand_counts: [13, 13, 13, 13],
            turn: current.seat,
            current_play: { type: 0, cards: [] },
            last_player: -1,
            opening: true,
            passed: [false, false, false, false],
            pass_count: 0,
            complete: false,
            winner: -1,
            placements: [],
          },
        },
      })
      return
    }
    setMembers((member, i) =>
      i === seat ? { ...member, ready: true } : member,
    )
  }

  const client: GameClient = {
    connect() {},
    reconnectNow() {},
    close() {},
    send(command) {
      sent.push(command)
      ids.push(`preview-command-${sent.length}`)
      onSend([...sent])
      return ids[ids.length - 1]
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    getSnapshot: () => snapshot,
  }

  function answer(reply: PreviewAnswer) {
    const command = sent[sent.length - 1]
    if (command === undefined) {
      return
    }
    const id = ids[ids.length - 1]
    const current = game()
    if (reply.kind === 'rejected') {
      emit(resultEvent(id, current.game_revision, reply.code, reply.reason))
    } else if (reply.kind === 'stale') {
      // The rejection names the newer revision; its snapshot follows at once.
      const next = { ...current, game_revision: current.game_revision + 1 }
      emit(resultEvent(id, next.game_revision, 'stale_game_revision'))
      emitState(next, 'state_snapshot')
    } else if (command.type === 'request_rematch') {
      // Acceptance changes no game revision; the readiness arrives after it.
      emit(resultEvent(id, current.game_revision, null))
      setTimeout(() => ready(current.seat), stateDelayMs)
    } else {
      const cards = command.type === 'play' ? command.cards : null
      cards?.forEach((card) => used.add(key(card)))
      const next = apply(current, current.seat, cards)
      emit(resultEvent(id, next.game_revision, null))
      setTimeout(() => emitState(next, 'state_updated'), stateDelayMs)
    }
  }

  // The next state if the opponent on turn did `action`, or null when it
  // cannot: no opponent to act, a pass on a lead, or too few cards to match.
  function opponentNext(
    current: GameState,
    action: OpponentAction,
  ): GameState | null {
    const seat = current.turn
    if (current.complete || seat < 0 || seat === current.seat) {
      return null
    }
    const led = current.current_play.cards.length
    if (action === 'pass') {
      return led > 0 ? apply(current, seat, null) : null
    }
    if (current.passed[seat]) {
      return null
    }
    const size = led > 0 ? led : leadSizes[current.game_revision % 3]
    if (current.hand_counts[seat] < size) {
      return null
    }
    const hand = new Set(current.hand.map(key))
    const pool = deck.filter(
      (card) => !hand.has(key(card)) && !used.has(key(card)),
    )
    const start = (current.game_revision * 7) % pool.length
    const cards = Array.from(
      { length: size },
      (_, i) => pool[(start + i) % pool.length],
    )
    cards.forEach((card) => used.add(key(card)))
    return apply(current, seat, cards)
  }

  // A play on an empty trick, otherwise a pass, so repeated actions run a trick
  // to its reset.
  const auto = (current: GameState): OpponentAction =>
    current.current_play.cards.length > 0 ? 'pass' : 'play'

  function opponent(action: OpponentAction) {
    const next = opponentNext(game(), action)
    if (next !== null) {
      emitState(next, 'state_updated')
    }
  }

  function burst() {
    for (let i = 0; i < 3; i++) {
      setTimeout(() => opponent(auto(game())), i * 40)
    }
  }

  function jump() {
    const start = game()
    let next = opponentNext(start, auto(start))
    if (next === null) {
      return
    }
    next = opponentNext(next, auto(next)) ?? next
    emitState(
      { ...next, game_revision: start.game_revision + 2 },
      'state_snapshot',
    )
  }

  return {
    client,
    answer,
    opponent,
    burst,
    jump,
    readyOpponent: ready,
    toggleOffline: (seat) =>
      setMembers((member, i) =>
        i === seat ? { ...member, connected: !member.connected } : member,
      ),
  }
}

const leadSizes = [1, 2, 5]

// The whole deck in game order, for choosing opponent cards.
const deck: readonly Card[] = ([1, 2, 3, 4] as const).flatMap((suit) =>
  Array.from({ length: 13 }, (_, i) => ({ rank: (i + 1) as Rank, suit })),
)

// What the server's next state would show after `seat` plays `cards` (null
// for a pass). Play continues until three seats empty their hands.
function apply(
  current: GameState,
  seat: number,
  cards: readonly Card[] | null,
): GameState {
  const next = { ...current, game_revision: current.game_revision + 1 }
  if (cards !== null) {
    const played = new Set(cards.map(key))
    const counts = [...current.hand_counts] as [number, number, number, number]
    counts[seat] -= cards.length
    const placements = [...current.placements]
    if (counts[seat] === 0) {
      placements.push(seat)
      if (placements.length === 3) {
        placements.push(nextActiveSeat(seat, counts))
        return {
          ...next,
          hand:
            seat === current.seat
              ? current.hand.filter((card) => !played.has(key(card)))
              : current.hand,
          hand_counts: counts,
          turn: -1,
          current_play: {
            type: cards.length === 5 ? 4 : (cards.length as 1),
            cards,
          },
          last_player: seat,
          pass_count: 0,
          complete: true,
          winner: placements[0],
          placements,
        }
      }
    }
    const responder = nextResponder(seat, seat, counts, current.passed)
    const hand =
      seat === current.seat
        ? current.hand.filter((card) => !played.has(key(card)))
        : current.hand
    if (responder < 0) {
      return {
        ...next,
        hand,
        hand_counts: counts,
        turn: counts[seat] > 0 ? seat : nextActiveSeat(seat, counts),
        current_play: { type: 0, cards: [] },
        last_player: seat,
        passed: [false, false, false, false],
        pass_count: 0,
        placements,
      }
    }
    return {
      ...next,
      hand,
      hand_counts: counts,
      turn: responder,
      current_play: {
        type: cards.length === 5 ? 4 : (cards.length as 1),
        cards,
      },
      last_player: seat,
      pass_count: 0,
      placements,
    }
  }
  const passed = [...current.passed] as [boolean, boolean, boolean, boolean]
  passed[seat] = true
  const responder = nextResponder(
    seat,
    current.last_player,
    current.hand_counts,
    passed,
  )
  if (responder < 0) {
    const leader =
      current.hand_counts[current.last_player] > 0
        ? current.last_player
        : nextActiveSeat(current.last_player, current.hand_counts)
    return {
      ...next,
      turn: leader,
      current_play: { type: 0, cards: [] },
      passed: [false, false, false, false],
      pass_count: 0,
    }
  }
  return {
    ...next,
    turn: responder,
    passed,
    pass_count: current.pass_count + 1,
  }
}

function nextResponder(
  seat: number,
  lastPlayer: number,
  counts: readonly number[],
  passed: readonly boolean[],
): number {
  for (let offset = 1; offset <= 4; offset++) {
    const candidate = (seat + offset) % 4
    if (
      candidate === lastPlayer ||
      counts[candidate] === 0 ||
      passed[candidate]
    ) {
      continue
    }
    return candidate
  }
  return -1
}

function nextActiveSeat(seat: number, counts: readonly number[]): number {
  for (let offset = 1; offset <= 4; offset++) {
    const candidate = (seat + offset) % 4
    if (counts[candidate] > 0) {
      return candidate
    }
  }
  return -1
}

const key = (card: Card) => `${card.rank}-${card.suit}`
