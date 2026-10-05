import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { closedView, shareUrl } from './flow'
import LobbyPanel from './LobbyPanel'
import { preloadCardImages } from '../cards/cards'
import { createGameClient } from '../net/client'
import type { GameClient } from '../net/client'
import Hand from '../hand/Hand'
import { useHandSelection } from '../hand/useHandSelection'
import type { GameState, RoomState } from '../protocol/types'
import type { StoredSession } from '../session/session'

interface RoomScreenProps {
  session: StoredSession
  onMembershipEnded: () => void
  onStartOver: () => void
}

// Owns one game client per connection attempt. Try again and Use here start a
// new attempt; nothing reconnects automatically.
export default function RoomScreen({
  session,
  onMembershipEnded,
  onStartOver,
}: RoomScreenProps) {
  const [attempt, setAttempt] = useState(0)
  const [client, setClient] = useState<GameClient | null>(null)
  const endedRef = useRef(onMembershipEnded)
  endedRef.current = onMembershipEnded

  useEffect(() => {
    void preloadCardImages()
  }, [])

  useEffect(() => {
    const created = createGameClient({
      sessionToken: session.session_token,
      onMembershipEnded: () => endedRef.current(),
    })
    created.connect()
    setClient(created)
    return () => created.close()
  }, [session.session_token, attempt])

  if (client === null) {
    return <ConnectionNote roomCode={session.room_code} />
  }
  return (
    <RoomView
      client={client}
      session={session}
      onRetry={() => setAttempt((value) => value + 1)}
      onStartOver={onStartOver}
    />
  )
}

function ConnectionNote({ roomCode }: { roomCode: string }) {
  return <p role="status">Connecting to room {roomCode}…</p>
}

interface RoomViewProps {
  client: GameClient
  session: StoredSession
  onRetry: () => void
  onStartOver: () => void
}

function RoomView({ client, session, onRetry, onStartOver }: RoomViewProps) {
  const snapshot = useSyncExternalStore(client.subscribe, client.getSnapshot)

  if (snapshot.status === 'closed' && snapshot.close !== null) {
    // A close caused by this app unmounting or switching clients is not shown.
    if (snapshot.close.reason === 'client_closed') {
      return null
    }
    const view = closedView(snapshot.close)
    if (view === 'replaced') {
      return (
        <section className="panel">
          <h2>Opened in another tab or device</h2>
          <p>Room {session.room_code} is open somewhere else.</p>
          <div className="actions">
            <button type="button" onClick={onRetry}>
              Use here
            </button>
          </div>
        </section>
      )
    }
    if (view === 'reconnect') {
      return (
        <section className="panel">
          <h2>Couldn&apos;t reconnect to room {session.room_code}</h2>
          <div className="actions">
            <button type="button" onClick={onRetry}>
              Try again
            </button>
            <button type="button" className="secondary" onClick={onStartOver}>
              Start over
            </button>
          </div>
        </section>
      )
    }
    return null
  }

  if (snapshot.status !== 'ready' || snapshot.room === null) {
    return <ConnectionNote roomCode={session.room_code} />
  }
  return <InRoom client={client} room={snapshot.room} />
}

function InRoom({ client, room }: { client: GameClient; room: RoomState }) {
  const roomCode = room.room_code
  const link = shareUrl(window.location.origin, roomCode)
  const linkField = useRef<HTMLInputElement>(null)
  const [copyNote, setCopyNote] = useState('')

  async function copy() {
    try {
      await navigator.clipboard.writeText(link)
      setCopyNote('Link copied.')
    } catch {
      linkField.current?.select()
      setCopyNote('Copy the link above.')
    }
  }

  return (
    <section className={room.started ? 'panel room-started' : 'panel'}>
      <h2>
        Room <span className="room-code">{roomCode}</span>
      </h2>
      <p role="status">Connection: Connected</p>
      <label className="field">
        Share link
        <input
          ref={linkField}
          type="text"
          readOnly
          value={link}
          onFocus={(event) => event.currentTarget.select()}
        />
      </label>
      <div className="actions">
        <button type="button" onClick={() => void copy()}>
          Copy link
        </button>
      </div>
      {copyNote !== '' && <p role="status">{copyNote}</p>}
      {room.started ? (
        <div className="panel">
          <h3>Game started</h3>
          <p>The game in room {roomCode} has started.</p>
        </div>
      ) : (
        <LobbyPanel client={client} room={room} />
      )}
      {room.started && room.game !== null && <PlayerHand game={room.game} />}
    </section>
  )
}

// Selection stays here, local to the view; the game client never sees it.
function PlayerHand({ game }: { game: GameState }) {
  const { selectedKeys, toggle } = useHandSelection(game)
  return (
    <div className="hand-dock">
      <Hand cards={game.hand} selectedKeys={selectedKeys} onToggle={toggle} />
    </div>
  )
}
