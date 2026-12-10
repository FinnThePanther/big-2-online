import { useEffect, useReducer, useRef } from 'react'
import type { GameClient, OutgoingCommand } from '../net/client'
import type { Card, Difficulty, GameState, Member } from '../protocol/types'
import type { TelegramAdapter } from '../telegram/adapter'
import {
  actionReducer,
  initialActionState,
  PendingNoticeMs,
  type GameAction,
} from './actions'

// Sends Play, Pass, Rematch, Back to lobby and Leave and follows the server's answer. The game and members an
// event carries come from the client snapshot, so they are never older than the
// event itself.
export function useGameActions(
  client: GameClient,
  game: GameState,
  members: readonly Member[],
  telegram?: TelegramAdapter,
) {
  // The mount members are the baseline the first state is compared against.
  const [state, dispatch] = useReducer(actionReducer, null, () =>
    initialActionState(game.game_id, members),
  )
  // Set the moment a command is sent, before any re-render, so a second tap in
  // the same batch is a no-op.
  const inFlight = useRef(false)
  const pendingCommandRef = useRef<{
    action: GameAction
    commandId: string
    gameId: string
    settled: boolean
  } | null>(null)
  const telegramRef = useRef(telegram)
  telegramRef.current = telegram
  const gameRef = useRef(game)
  gameRef.current = game
  const latestGame = () => client.getSnapshot().room?.game ?? gameRef.current

  useEffect(() => {
    return client.subscribe((event) => {
      const { room } = client.getSnapshot()
      if (event === null || room?.game == null) {
        return
      }
      if (event.type === 'command_result') {
        const current = pendingCommandRef.current
        if (
          current !== null &&
          !current.settled &&
          event.command_id === current.commandId
        ) {
          current.settled = true
          if (current.action === 'play') {
            if (event.status === 'accepted') {
              telegramRef.current?.hapticImpact('medium')
            } else {
              telegramRef.current?.hapticNotification('error')
            }
          } else if (current.action === 'pass') {
            if (event.status === 'accepted') {
              telegramRef.current?.hapticImpact('light')
            } else {
              telegramRef.current?.hapticNotification('error')
            }
          }
        }
        dispatch({
          kind: 'result',
          result: event,
          game: room.game,
          members: room.members,
        })
      } else {
        if (
          pendingCommandRef.current !== null &&
          room.game.game_id !== pendingCommandRef.current.gameId
        ) {
          pendingCommandRef.current = null
        }
        dispatch({ kind: 'state', game: room.game, members: room.members })
      }
    })
  }, [client])

  const commandId = state.pending?.commandId
  useEffect(() => {
    if (commandId === undefined) {
      inFlight.current = false
      pendingCommandRef.current = null
      return
    }
    const timer = setTimeout(
      () =>
        dispatch({
          kind: 'timeout',
          commandId,
          game: client.getSnapshot().room?.game ?? gameRef.current,
        }),
      PendingNoticeMs,
    )
    return () => clearTimeout(timer)
  }, [client, commandId])

  // `difficulty` is only for a rematch that also changes the bots.
  function submit(
    action: GameAction,
    cards: readonly Card[],
    difficulty?: Difficulty,
  ) {
    if (inFlight.current) {
      return
    }
    const live = latestGame()
    const target = {
      game_id: live.game_id,
      expected_game_revision: live.game_revision,
    }
    const room = client.getSnapshot().room
    let command: OutgoingCommand | null
    switch (action) {
      case 'rematch':
        command =
          difficulty === undefined
            ? { type: 'request_rematch', game_id: live.game_id }
            : {
                type: 'rematch_with_difficulty',
                game_id: live.game_id,
                difficulty,
              }
        break
      case 'lobby':
        command = { type: 'return_to_lobby', game_id: live.game_id }
        break
      case 'play':
        command = { type: 'play', ...target, cards }
        break
      case 'pass':
        command = { type: 'pass', ...target }
        break
      case 'leave':
        // The room revision at send time, not when the confirmation opened.
        command =
          room === null
            ? null
            : { type: 'leave_room', expected_room_revision: room.room_revision }
        break
    }
    const id = command === null ? null : client.send(command)
    if (id === null) {
      if (action === 'play' || action === 'pass') {
        telegramRef.current?.hapticNotification('error')
      }
      dispatch({ kind: 'send_failed', game: live })
      return
    }
    inFlight.current = true
    pendingCommandRef.current = {
      action,
      commandId: id,
      gameId: live.game_id,
      settled: false,
    }
    dispatch({ kind: 'sent', action, commandId: id })
  }

  return {
    pending: state.pending,
    feedback: state.feedback,
    submit,
    handTap: () => dispatch({ kind: 'hand_tap' }),
  }
}
