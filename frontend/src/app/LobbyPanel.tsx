import { useEffect, useId, useReducer, useRef, useState } from 'react'
import DifficultyPicker from './DifficultyPicker'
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
import type { TelegramAdapter } from '../telegram/adapter'
import { useTelegramBackButton } from '../telegram/backButton'

// A lobby command with no result keeps the controls disabled. The client
// re-sends it after a reconnect, and the controls stay disabled until its
// result arrives or the connection closes. They are also disabled whenever the
// client is not connected.
export default function LobbyPanel({
  client,
  room,
  connected,
  telegram,
}: {
  client: GameClient
  room: RoomState
  connected: boolean
  telegram?: TelegramAdapter
}) {
  const [state, dispatch] = useReducer(commandReducer, initialCommandState)
  // Leaving is confirmed in a dialog, so the question never moves the lobby.
  const leaveDialog = useRef<HTMLDialogElement>(null)
  const leaveButton = useRef<HTMLButtonElement>(null)
  const stayButton = useRef<HTMLButtonElement>(null)
  const [leaveOpen, setLeaveOpen] = useState(false)
  const leaveTitleId = useId()
  useTelegramBackButton(telegram, leaveOpen, () => leaveDialog.current?.close())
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
        <DifficultyPicker
          value={difficulty}
          onChange={setDifficulty}
          disabled={locked}
        />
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
        <button
          ref={leaveButton}
          type="button"
          className="secondary"
          disabled={locked}
          onClick={() => {
            dispatch({ kind: 'interact' })
            const dialog = leaveDialog.current
            if (dialog) {
              if (!dialog.open) {
                dialog.showModal()
              }
              setLeaveOpen(true)
            }
            stayButton.current?.focus()
          }}
        >
          Leave room
        </button>
      </div>

      <dialog
        ref={leaveDialog}
        className="appearance-dialog"
        aria-labelledby={leaveTitleId}
        onClose={() => {
          setLeaveOpen(false)
          leaveButton.current?.focus()
        }}
      >
        <h2 id={leaveTitleId}>Leave room {room.room_code}?</h2>
        <p>Your seat will be given up.</p>
        <div className="actions">
          <button
            type="button"
            disabled={locked}
            onClick={() => {
              leaveDialog.current?.close()
              send((expected) => ({
                type: TypeLeaveRoom,
                expected_room_revision: expected,
              }))
            }}
          >
            Leave
          </button>
          <button
            ref={stayButton}
            type="button"
            className="secondary"
            onClick={() => leaveDialog.current?.close()}
          >
            Stay
          </button>
        </div>
      </dialog>

      {state.error !== null && (
        <p role="alert" className="form-error">
          {state.error}
        </p>
      )}
    </div>
  )
}
