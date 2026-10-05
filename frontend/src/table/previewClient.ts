import type { ClientSnapshot, GameClient, OutgoingCommand } from '../net/client'
import type {
  Card,
  CommandResult,
  ErrorCode,
  GameState,
  Member,
  RoomState,
  ServerEvent,
} from '../protocol/types'

// Review tooling for ?table-preview only. A fake client that records what the
// board sends and answers only when a reviewer injects an answer, so pending,
// rejected and accepted states can be staged without a server.

export type PreviewAnswer =
  | { kind: 'rejected'; code: ErrorCode }
  | { kind: 'stale' }
  | { kind: 'accepted' }

export interface PreviewClient {
  client: GameClient
  answer: (answer: PreviewAnswer) => void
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
  const game = () => room.game!

  function resultEvent(
    commandId: string,
    revision: number,
    error: ErrorCode | null,
  ): CommandResult {
    const context = {
      version: 1 as const,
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
          error: { code: error, message: 'Preview rejection' },
        }
  }

  function emit(event: ServerEvent) {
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
      version: 1,
      type,
      state: { ...room, room_revision: room.room_revision + 1, game: next },
    })
  }

  const client: GameClient = {
    connect() {},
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
      emit(resultEvent(id, current.game_revision, reply.code))
    } else if (reply.kind === 'stale') {
      // The rejection names the newer revision; its snapshot follows at once.
      const next = { ...current, game_revision: current.game_revision + 1 }
      emit(resultEvent(id, next.game_revision, 'stale_game_revision'))
      emitState(next, 'state_snapshot')
    } else {
      const next = advance(current, command)
      emit(resultEvent(id, next.game_revision, null))
      setTimeout(() => emitState(next, 'state_updated'), stateDelayMs)
    }
  }

  return { client, answer }
}

// What the server's next state would show after the local player's command.
function advance(current: GameState, command: OutgoingCommand): GameState {
  const next = {
    ...current,
    game_revision: current.game_revision + 1,
    turn: (current.seat + 1) % 4,
  }
  if (command.type === 'play') {
    const played = new Set(command.cards.map(key))
    const counts = [...current.hand_counts] as [number, number, number, number]
    counts[current.seat] -= command.cards.length
    return {
      ...next,
      hand: current.hand.filter((card) => !played.has(key(card))),
      hand_counts: counts,
      current_play: {
        type: command.cards.length === 5 ? 4 : (command.cards.length as 1),
        cards: command.cards,
      },
      last_player: current.seat,
      passed: [false, false, false, false],
      pass_count: 0,
    }
  }
  const passed = [...current.passed] as [boolean, boolean, boolean, boolean]
  passed[current.seat] = true
  return { ...next, passed, pass_count: current.pass_count + 1 }
}

const key = (card: Card) => `${card.rank}-${card.suit}`
