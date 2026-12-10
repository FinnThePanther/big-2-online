import {
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react'
import {
  closedView,
  shareUrl,
  telegramDirectLink,
  telegramRegistrationMessage,
  telegramShareFallbackUrl,
} from './flow'
import { departureNotice, lobbyErrorMessage } from './lobby'
import LobbyPanel from './LobbyPanel'
import ReconnectStrip from './ReconnectStrip'
import { preloadCardImages } from '../cards/cards'
import { createGameClient } from '../net/client'
import type { GameClient } from '../net/client'
import {
  ErrAlreadyInRoom,
  ErrRoomFull,
  ErrRoomNotFound,
  ErrRoomStarted,
  TypeTelegramJoinRoom,
  type RoomState,
} from '../protocol/types'
import {
  telegramPrepareInvite,
  telegramRegister,
  type TelegramActionInput,
  type TelegramConflictContext,
  type TelegramPrepareInviteOutcome,
  type TelegramRegistrationOutcome,
} from '../registration/telegram'
import type { StoredSession } from '../session/session'
import GameTable from '../table/GameTable'
import {
  isActiveIncompleteGame,
  type TelegramAdapter,
} from '../telegram/adapter'
import {
  fetchTelegramConfig,
  type TelegramPublicConfig,
} from '../telegram/config'
import { createTelegramPageLifecycle } from '../telegram/lifecycle'

interface RoomScreenProps {
  session: StoredSession
  onMembershipEnded: () => void
  onStartOver: () => void
  onSessionRefreshed?: (session: StoredSession) => void
  onSessionCleared?: () => void
  onConflict?: (
    conflict: TelegramConflictContext,
    pendingAction: TelegramActionInput,
  ) => void
  onPendingChange?: (pending: boolean) => void
  onActiveGameChange?: (active: boolean) => void
  telegram?: TelegramAdapter
  telegramConfig?: TelegramPublicConfig | null
}

// Owns one game client per connection. The client reconnects by itself after a
// loss; Try again before the first connection and Use here start a new client.
export default function RoomScreen({
  session,
  onMembershipEnded,
  onStartOver,
  onSessionRefreshed,
  onSessionCleared,
  onConflict,
  onPendingChange,
  onActiveGameChange,
  telegram,
  telegramConfig,
}: RoomScreenProps) {
  const [attempt, setAttempt] = useState(0)
  const [client, setClient] = useState<GameClient | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [refreshError, setRefreshError] = useState<string | null>(null)
  const [seatEnded, setSeatEnded] = useState(false)
  const mounted = useRef(true)
  const refreshingRef = useRef(false)
  const endedRef = useRef(onMembershipEnded)
  endedRef.current = onMembershipEnded
  const pendingRef = useRef(onPendingChange)
  pendingRef.current = onPendingChange
  const activeGameRef = useRef(onActiveGameChange)
  activeGameRef.current = onActiveGameChange

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  useEffect(() => {
    void preloadCardImages()
  }, [])

  useEffect(() => {
    setRefreshing(false)
    setRefreshError(null)
    setSeatEnded(false)
    refreshingRef.current = false
    let current = true
    const created = createGameClient({
      sessionToken: session.session_token,
      lifecycle: telegram ? createTelegramPageLifecycle(telegram) : undefined,
      onMembershipEnded: () => endedRef.current(),
      onPendingMutationsChange: (pending) => {
        if (current) pendingRef.current?.(pending)
      },
    })
    created.connect()
    setClient(created)
    return () => {
      current = false
      created.close()
      pendingRef.current?.(false)
      activeGameRef.current?.(false)
    }
  }, [session.session_token, attempt, telegram])

  async function handleUseHere() {
    if (!telegram?.isTelegram()) {
      setAttempt((value) => value + 1)
      return
    }
    if (refreshingRef.current) {
      return
    }
    refreshingRef.current = true
    setRefreshing(true)
    setRefreshError(null)
    const initData = telegram.getInitData() ?? ''
    const joinAction: TelegramActionInput = {
      type: TypeTelegramJoinRoom,
      room_code: session.room_code,
    }
    let outcome: TelegramRegistrationOutcome
    try {
      outcome = await telegramRegister(initData, joinAction)
    } catch {
      outcome = { ok: false, error: 'internal_error' }
    } finally {
      refreshingRef.current = false
      if (mounted.current) {
        setRefreshing(false)
      }
    }
    if (!mounted.current) {
      return
    }
    if (outcome.ok) {
      if (outcome.session.session_token === session.session_token) {
        setAttempt((value) => value + 1)
      }
      onSessionRefreshed?.(outcome.session)
      return
    }
    if (outcome.error === ErrAlreadyInRoom) {
      if (onConflict) {
        onConflict(outcome.conflict, joinAction)
      } else {
        onSessionCleared?.()
        setSeatEnded(true)
      }
      return
    }
    if (
      outcome.error === ErrRoomNotFound ||
      outcome.error === ErrRoomStarted ||
      outcome.error === ErrRoomFull
    ) {
      onSessionCleared?.()
      setSeatEnded(true)
      return
    }
    setRefreshError(
      telegramRegistrationMessage(outcome.error, session.room_code),
    )
  }

  if (client === null) {
    return <ConnectionNote roomCode={session.room_code} />
  }
  return (
    <RoomView
      client={client}
      session={session}
      onRetry={() => setAttempt((value) => value + 1)}
      onUseHere={() => void handleUseHere()}
      useHereBusy={refreshing}
      useHereError={refreshError}
      seatEnded={seatEnded}
      onStartOver={onStartOver}
      onActiveGameChange={onActiveGameChange}
      telegram={telegram}
      telegramConfig={telegramConfig}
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
  onUseHere: () => void
  useHereBusy: boolean
  useHereError: string | null
  seatEnded: boolean
  onStartOver: () => void
  onActiveGameChange?: (active: boolean) => void
  telegram?: TelegramAdapter
  telegramConfig?: TelegramPublicConfig | null
}

function RoomView({
  client,
  session,
  onRetry,
  onUseHere,
  useHereBusy,
  useHereError,
  seatEnded,
  onStartOver,
  onActiveGameChange,
  telegram,
  telegramConfig,
}: RoomViewProps) {
  const snapshot = useSyncExternalStore(client.subscribe, client.getSnapshot)
  const activeGame = isActiveIncompleteGame(snapshot)

  useEffect(() => {
    onActiveGameChange?.(activeGame)
  }, [activeGame, onActiveGameChange])

  // A started game only falls back to the lobby when members leave or the host
  // sends a finished game back. The notice saying so is kept through later
  // lobby updates and cleared by the next game. Compared during render so the
  // lobby never shows without it.
  const [seen, setSeen] = useState<RoomState | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  if (snapshot.room !== null && snapshot.room !== seen) {
    const next = seen === null ? null : departureNotice(seen, snapshot.room)
    if (snapshot.room.started) {
      setNotice(null)
    } else if (next !== null) {
      setNotice(next)
    }
    setSeen(snapshot.room)
  }

  if (snapshot.status === 'closed' && snapshot.close !== null) {
    // A close caused by this app unmounting or switching clients is not shown.
    if (snapshot.close.reason === 'client_closed') {
      return null
    }
    const view = closedView(snapshot.close)
    if (view === 'replaced') {
      if (seatEnded) {
        return (
          <section className="panel">
            <h2>This game is no longer available</h2>
            <div className="actions">
              <button type="button" onClick={onStartOver}>
                Start over
              </button>
            </div>
          </section>
        )
      }
      return (
        <section className="panel">
          <h2>Opened in another tab or device</h2>
          <p>Room {session.room_code} is open somewhere else.</p>
          <div className="actions">
            <button type="button" disabled={useHereBusy} onClick={onUseHere}>
              Use here
            </button>
          </div>
          {useHereBusy && <p className="note">Working…</p>}
          {useHereError !== null && (
            <p className="form-error" role="alert">
              {useHereError}
            </p>
          )}
        </section>
      )
    }
    if (view === 'outdated') {
      return (
        <section className="panel">
          <h2>App update needed</h2>
          <p>This app is out of date. Reload to update.</p>
          <div className="actions">
            <button type="button" onClick={() => window.location.reload()}>
              Reload
            </button>
          </div>
        </section>
      )
    }
    if (view === 'unavailable') {
      return (
        <section className="panel">
          <h2>This game is no longer available</h2>
          <div className="actions">
            <button type="button" onClick={onStartOver}>
              Start over
            </button>
          </div>
        </section>
      )
    }
    if (view === 'reconnect' || view === 'disconnected') {
      return (
        <section className="panel">
          <h2>
            {view === 'reconnect'
              ? `Couldn't connect to room ${session.room_code}`
              : `Disconnected from room ${session.room_code}`}
          </h2>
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

  if (
    (snapshot.status !== 'ready' && snapshot.status !== 'reconnecting') ||
    snapshot.room === null
  ) {
    return <ConnectionNote roomCode={session.room_code} />
  }
  const connected = snapshot.status === 'ready'
  const strip = (
    <ReconnectStrip
      onTryAgain={() => client.reconnectNow()}
      onStartOver={onStartOver}
    />
  )
  if (snapshot.room.started && snapshot.room.game !== null) {
    return (
      <GameTable
        game={snapshot.room.game}
        members={snapshot.room.members}
        client={client}
        connected={connected}
        connectionNotice={strip}
        telegram={telegram}
      />
    )
  }
  return (
    <InRoom
      client={client}
      room={snapshot.room}
      connected={connected}
      strip={strip}
      notice={notice}
      telegram={telegram}
      telegramConfig={telegramConfig}
    />
  )
}

function InRoom({
  client,
  room,
  connected,
  strip,
  notice,
  telegram,
  telegramConfig,
}: {
  client: GameClient
  room: RoomState
  connected: boolean
  strip: ReactNode
  notice: string | null
  telegram?: TelegramAdapter
  telegramConfig?: TelegramPublicConfig | null
}) {
  const roomCode = room.room_code
  const isTelegram = telegram?.isTelegram() ?? false
  const [loadedConfig, setLoadedConfig] = useState<TelegramPublicConfig | null>(
    null,
  )
  const effectiveConfig =
    telegramConfig !== undefined ? telegramConfig : loadedConfig
  const webLink = shareUrl(window.location.origin, roomCode)
  const link =
    isTelegram && effectiveConfig !== null
      ? telegramDirectLink(effectiveConfig, roomCode)
      : webLink
  const linkField = useRef<HTMLInputElement>(null)
  const inRoomMounted = useRef(true)
  const invitingRef = useRef(false)
  const [copyNote, setCopyNote] = useState('')
  const [inviting, setInviting] = useState(false)
  const [shareStatus, setShareStatus] = useState<string | null>(null)
  const [shareError, setShareError] = useState<string | null>(null)

  useEffect(() => {
    inRoomMounted.current = true
    return () => {
      inRoomMounted.current = false
    }
  }, [])

  useEffect(() => {
    if (!isTelegram || telegramConfig !== undefined) {
      return
    }
    let cancelled = false
    void fetchTelegramConfig().then((config) => {
      if (!cancelled) {
        setLoadedConfig(config)
      }
    })
    return () => {
      cancelled = true
    }
  }, [isTelegram, telegramConfig])

  async function copyWeb() {
    try {
      await navigator.clipboard.writeText(webLink)
      setCopyNote('Link copied.')
    } catch {
      linkField.current?.select()
      setCopyNote('Copy the link above.')
    }
  }

  async function copyTelegram() {
    setShareError(null)
    try {
      await navigator.clipboard.writeText(link)
      if (inRoomMounted.current) {
        setShareStatus('Link copied.')
      }
    } catch {
      if (inRoomMounted.current) {
        setShareStatus(`Couldn't copy link. Share room code ${roomCode}.`)
      }
    }
  }

  function openShareFallback() {
    if (
      telegram?.openTelegramLink(telegramShareFallbackUrl(link, roomCode)) !==
      true
    ) {
      setShareError("Couldn't open Telegram share. Use Copy link instead.")
    }
  }

  async function invite() {
    if (!telegram || invitingRef.current) {
      return
    }
    setShareStatus(null)
    setShareError(null)
    if (!telegram.canShareMessage()) {
      openShareFallback()
      return
    }
    invitingRef.current = true
    setInviting(true)
    const initData = telegram.getInitData() ?? ''
    let outcome: TelegramPrepareInviteOutcome
    try {
      outcome = await telegramPrepareInvite(initData, roomCode)
    } catch {
      outcome = { ok: false, error: 'internal_error' }
    }
    if (!inRoomMounted.current) {
      invitingRef.current = false
      return
    }
    if (!outcome.ok) {
      invitingRef.current = false
      setInviting(false)
      if (outcome.error === ErrRoomStarted || outcome.error === ErrRoomFull) {
        setShareError(lobbyErrorMessage(outcome.error))
        return
      }
      openShareFallback()
      return
    }
    let shareOutcome: 'sent' | 'cancelled' | 'failed'
    try {
      shareOutcome = await telegram.shareMessage(outcome.prepared_message_id)
    } catch {
      shareOutcome = 'failed'
    } finally {
      invitingRef.current = false
    }
    if (!inRoomMounted.current) {
      return
    }
    setInviting(false)
    if (shareOutcome === 'sent') {
      setShareStatus('Invite sent.')
      return
    }
    if (shareOutcome === 'failed') {
      openShareFallback()
    }
  }

  const inviteDisabled = inviting || !connected || room.members.length >= 4

  return (
    <section className="panel">
      <h2>
        Room <span className="room-code">{roomCode}</span>
      </h2>
      {connected ? <p role="status">Connection: Connected</p> : strip}
      {notice !== null && <p role="status">{notice}</p>}
      {isTelegram ? (
        <>
          <div className="actions">
            <button
              type="button"
              disabled={inviteDisabled}
              onClick={() => void invite()}
            >
              Invite friends
            </button>
            <button
              type="button"
              className="secondary"
              onClick={() => void copyTelegram()}
            >
              Copy link
            </button>
          </div>
          {inviting && <p role="status">Preparing invite…</p>}
          {!inviting && shareStatus !== null && (
            <p role="status">{shareStatus}</p>
          )}
          {shareError !== null && (
            <p className="form-error" role="alert">
              {shareError}
            </p>
          )}
        </>
      ) : (
        <>
          <label className="field">
            Share link
            <input
              ref={linkField}
              type="text"
              readOnly
              value={webLink}
              onFocus={(event) => event.currentTarget.select()}
            />
          </label>
          <div className="actions">
            <button type="button" onClick={() => void copyWeb()}>
              Copy link
            </button>
          </div>
          {copyNote !== '' && <p role="status">{copyNote}</p>}
        </>
      )}
      <LobbyPanel
        client={client}
        room={room}
        connected={connected}
        telegram={telegram}
      />
    </section>
  )
}
