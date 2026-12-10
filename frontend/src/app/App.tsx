import { useCallback, useEffect, useRef, useState } from 'react'
import AppShell from './AppShell'
import type { AppearanceController } from '../appearance/controller'
import EntryScreen from './EntryScreen'
import RoomScreen from './RoomScreen'
import { decideStartup, inviteFromSearch, urlWithoutRoom } from './flow'
import { createSessionStore } from '../session/session'
import type { StoredSession } from '../session/session'
import type { TelegramAdapter } from '../telegram/adapter'
import type { AppUpdates } from '../updates/controller'
import UpdateNotice from '../updates/UpdateNotice'

type BackendStatus = 'Checking' | 'Connected' | 'Disconnected'

type Screen =
  | { kind: 'entry'; roomCode: string; invalidInvite: boolean }
  | { kind: 'conflict'; session: StoredSession; roomCode: string }
  | { kind: 'room'; session: StoredSession }

function removeRoomParameter() {
  window.history.replaceState(null, '', urlWithoutRoom(window.location.href))
}

export default function App({
  updates = null,
  appearance,
  telegram,
}: {
  updates?: AppUpdates | null
  appearance?: AppearanceController
  telegram?: TelegramAdapter
}) {
  const pendingRef = useRef({ registration: false, mutation: false })
  const [pending, setPending] = useState(false)
  const [activeGame, setActiveGame] = useState(false)
  const registrationPending = useCallback((value: boolean) => {
    pendingRef.current.registration = value
    setPending(value || pendingRef.current.mutation)
  }, [])
  const mutationPending = useCallback((value: boolean) => {
    pendingRef.current.mutation = value
    setPending(value || pendingRef.current.registration)
  }, [])
  const [backendStatus, setBackendStatus] = useState<BackendStatus>('Checking')
  const [start] = useState(() => {
    const store = createSessionStore()
    const invite = inviteFromSearch(window.location.search)
    const linkRoom = invite.kind === 'join' ? invite.roomCode : null
    return { store, invite, decision: decideStartup(store.load(), linkRoom) }
  })
  const { store } = start
  const [screen, setScreen] = useState<Screen>(() => {
    const { decision } = start
    switch (decision.kind) {
      case 'restore':
        return { kind: 'room', session: decision.session }
      case 'conflict':
        return {
          kind: 'conflict',
          session: decision.session,
          roomCode: decision.roomCode,
        }
      case 'entry':
        return {
          kind: 'entry',
          roomCode: decision.roomCode ?? '',
          invalidInvite: start.invite.kind === 'invalid',
        }
    }
  })
  const session = screen.kind === 'entry' ? null : screen.session
  const currentSession = useRef(session)
  // Consent belongs to this membership. Registration can finish before worker
  // activation, so pending flags alone cannot protect a newly acquired seat.
  const canReload = useCallback(
    () =>
      currentSession.current === session &&
      !pendingRef.current.registration &&
      !pendingRef.current.mutation,
    [session],
  )

  const confirmClosing = screen.kind === 'room' && activeGame
  useEffect(() => {
    telegram?.setClosingConfirmation(confirmClosing)
  }, [telegram, confirmClosing])
  useEffect(() => {
    return () => {
      telegram?.setClosingConfirmation(false)
    }
  }, [telegram])

  // Any invite parameter — usable or not — is consumed so a reload does not
  // repeat it. A conflicting link is consumed only after the user chooses.
  useEffect(() => {
    if (start.invite.kind !== 'none' && start.decision.kind !== 'conflict') {
      removeRoomParameter()
    }
  }, [start])

  const showEntry = useCallback((roomCode = '') => {
    currentSession.current = null
    setScreen({ kind: 'entry', roomCode, invalidInvite: false })
  }, [])

  const handleRegistered = useCallback(
    (session: StoredSession) => {
      store.save(session)
      currentSession.current = session
      setScreen({ kind: 'room', session })
    },
    [store],
  )

  const handleMembershipEnded = useCallback(() => {
    store.clear()
    showEntry()
  }, [store, showEntry])

  useEffect(() => {
    const controller = new AbortController()

    async function checkBackend() {
      try {
        const response = await fetch('/api/health', {
          signal: controller.signal,
        })
        if (!response.ok) {
          throw new Error(`Health request failed: ${response.status}`)
        }

        const health: unknown = await response.json()
        if (
          typeof health !== 'object' ||
          health === null ||
          !('status' in health) ||
          health.status !== 'ok'
        ) {
          throw new Error('Unexpected health response')
        }

        setBackendStatus('Connected')
      } catch (error) {
        if (!controller.signal.aborted) {
          console.error('Backend health check failed', error)
          setBackendStatus('Disconnected')
        }
      }
    }

    void checkBackend()
    return () => controller.abort()
  }, [])

  let content
  switch (screen.kind) {
    case 'entry':
      content = (
        <EntryScreen
          key={screen.roomCode}
          initialRoomCode={screen.roomCode}
          invalidInvite={screen.invalidInvite}
          onRegistered={handleRegistered}
          onPendingChange={registrationPending}
        />
      )
      break
    case 'conflict':
      content = (
        <section className="panel">
          <h2>
            You&apos;re in room {screen.session.room_code}. Join room{' '}
            {screen.roomCode} instead?
          </h2>
          <div className="actions">
            <button
              type="button"
              onClick={() => {
                removeRoomParameter()
                setScreen({ kind: 'room', session: screen.session })
              }}
            >
              Back to {screen.session.room_code}
            </button>
            <button
              type="button"
              className="secondary"
              onClick={() => {
                removeRoomParameter()
                store.clear()
                showEntry(screen.roomCode)
              }}
            >
              Join {screen.roomCode}
            </button>
          </div>
        </section>
      )
      break
    case 'room':
      content = (
        <RoomScreen
          session={screen.session}
          onMembershipEnded={handleMembershipEnded}
          onStartOver={handleMembershipEnded}
          onPendingChange={mutationPending}
          onActiveGameChange={setActiveGame}
          telegram={telegram}
        />
      )
      break
  }

  return (
    <AppShell
      appearance={appearance}
      telegram={telegram}
      status={`Backend: ${backendStatus}`}
      notice={
        updates && (
          <UpdateNotice
            updates={updates}
            blocked={pending}
            memoryOnly={screen.kind !== 'entry' && !store.persistent}
            canReload={canReload}
          />
        )
      }
    >
      {content}
    </AppShell>
  )
}
