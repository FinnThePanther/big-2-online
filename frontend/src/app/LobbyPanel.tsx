import { useEffect, useReducer, useState } from 'react'
import { commandReducer, initialCommandState, lobbyView } from './lobby'
import type { GameClient, OutgoingCommand } from '../net/client'
import {
  TypeAddBot,
  TypeCommandResult,
  TypeLeaveRoom,
  TypeRemoveBot,
  TypeSetReady,
  TypeSetRules,
  TypeStartGame,
  difficultyLabels,
  difficulties,
} from '../protocol/types'
import type { Difficulty, RoomState } from '../protocol/types'

// A lobby command with no result keeps the controls disabled. The client
// re-sends it after a reconnect, and the controls stay disabled until its
// result arrives or the connection closes. They are also disabled whenever the
// client is not connected.
export default function LobbyPanel({
  client,
  room,
  connected,
}: {
  client: GameClient
  room: RoomState
  connected: boolean
}) {
  const [state, dispatch] = useReducer(commandReducer, initialCommandState)
  const [confirmingLeave, setConfirmingLeave] = useState(false)
  const [difficulty, setDifficulty] = useState<Difficulty>(difficulties[0])
  const view = lobbyView(room)
  const locked = state.pending !== null || !connected

  useEffect(
    () =>
      client.subscribe((event) => {
        if (event !== null && event.type === TypeCommandResult) {
          dispatch({ kind: 'result', result: event })
        } else if (event === null && client.getSnapshot().status === 'closed') {
          dispatch({ kind: 'closed' })
        }
      }),
    [client],
  )

  // The revision is read at send time so the command names the state the
  // server last confirmed to this client.
  function send(build: (expectedRoomRevision: number) => OutgoingCommand) {
    const current = client.getSnapshot().room
    if (current === null) {
      return
    }
    const commandId = client.send(build(current.room_revision))
    if (commandId !== null) {
      dispatch({ kind: 'sent', commandId })
    }
  }

  return (
    <div className="panel">
      <h3>{view.heading}</h3>
      {view.canAddBot && (
        <fieldset className="bot-picker">
          <legend>Bot difficulty</legend>
          {difficulties.map((option) => (
            <button
              key={option}
              type="button"
              className="secondary toggle"
              aria-pressed={option === difficulty}
              disabled={locked}
              onClick={() => setDifficulty(option)}
            >
              {option === difficulty && (
                <svg
                  viewBox="0 0 12 12"
                  width="12"
                  height="12"
                  aria-hidden="true"
                >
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
      )}
      <ul className="members">
        {view.rows.map((row, index) =>
          row.kind === 'empty' ? (
            <li
              key={`empty-${index}`}
              className={view.canAddBot ? 'note has-action' : 'note'}
            >
              <span>Waiting for player…</span>
              {view.canAddBot && (
                <button
                  type="button"
                  className="secondary"
                  disabled={locked}
                  onClick={() =>
                    send((expected) => ({
                      type: TypeAddBot,
                      difficulty,
                      expected_room_revision: expected,
                    }))
                  }
                >
                  Add bot
                </button>
              )}
            </li>
          ) : row.bot !== null ? (
            <li key={row.playerId} className={view.isHost ? 'has-action' : ''}>
              <div className="member-body">
                <span className="member-name">{row.displayName}</span>
                <span className="badge">
                  {' '}
                  Bot · {difficultyLabels[row.bot]}
                </span>
                <span className="member-state">Ready</span>
              </div>
              {view.isHost && (
                <button
                  type="button"
                  className="secondary"
                  aria-label={`Remove ${row.displayName}`}
                  disabled={locked}
                  onClick={() =>
                    send((expected) => ({
                      type: TypeRemoveBot,
                      player_id: row.playerId,
                      expected_room_revision: expected,
                    }))
                  }
                >
                  Remove
                </button>
              )}
            </li>
          ) : (
            <li key={row.playerId}>
              <span className="member-name">{row.displayName}</span>
              {row.isSelf && ' (you)'}
              {row.isHost && <span className="badge"> Host</span>}
              <span className="member-state">
                {row.ready ? 'Ready' : 'Not ready'} ·{' '}
                {row.connected ? 'Connected' : 'Disconnected'}
              </span>
            </li>
          ),
        )}
      </ul>

      {view.isHost ? (
        <div>
          <label className="checkbox">
            <input
              type="checkbox"
              checked={view.allowTriplets}
              disabled={locked}
              onChange={(event) => {
                const checked = event.currentTarget.checked
                send((expected) => ({
                  type: TypeSetRules,
                  rules: { allow_triplets: checked },
                  expected_room_revision: expected,
                }))
              }}
            />
            Allow standalone triplets
          </label>
          <p className="note">
            Changing this resets everyone&apos;s ready status.
          </p>
        </div>
      ) : (
        <p>{view.rulesText}</p>
      )}

      {view.startNote !== null && <p className="note">{view.startNote}</p>}

      <div className="actions">
        <button
          type="button"
          disabled={locked}
          onClick={() =>
            send((expected) => ({
              type: TypeSetReady,
              ready: !view.selfReady,
              expected_room_revision: expected,
            }))
          }
        >
          {view.selfReady ? 'Mark not ready' : 'Mark ready'}
        </button>
        {view.isHost && (
          <button
            type="button"
            disabled={locked || !view.canStart}
            onClick={() =>
              send((expected) => ({
                type: TypeStartGame,
                expected_room_revision: expected,
              }))
            }
          >
            Start game
          </button>
        )}
        {!confirmingLeave && (
          <button
            type="button"
            className="secondary"
            disabled={locked}
            onClick={() => {
              dispatch({ kind: 'interact' })
              setConfirmingLeave(true)
            }}
          >
            Leave room
          </button>
        )}
      </div>

      {confirmingLeave && (
        <div className="panel">
          <p>Leave room {room.room_code}? Your seat will be given up.</p>
          <div className="actions">
            <button
              type="button"
              disabled={locked}
              onClick={() => {
                setConfirmingLeave(false)
                send((expected) => ({
                  type: TypeLeaveRoom,
                  expected_room_revision: expected,
                }))
              }}
            >
              Leave
            </button>
            <button
              type="button"
              className="secondary"
              disabled={locked}
              onClick={() => {
                dispatch({ kind: 'interact' })
                setConfirmingLeave(false)
              }}
            >
              Stay
            </button>
          </div>
        </div>
      )}

      {state.error !== null && (
        <p role="alert" className="form-error">
          {state.error}
        </p>
      )}
    </div>
  )
}
