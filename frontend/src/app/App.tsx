import { useCallback, useEffect, useRef, useState } from 'react'
import AppShell from './AppShell'
import type { AppearanceController } from '../appearance/controller'
import EntryScreen from './EntryScreen'
import RoomScreen from './RoomScreen'
import {
  decideStartup,
  inviteFromSearch,
  isStartParamConsumed,
  markStartParamConsumed,
  telegramInviteFromLaunch,
  telegramRegistrationMessage,
  urlWithoutRoom,
  urlWithoutTelegramInvite,
  type InviteFromSearch,
  type StartupDecision,
} from './flow'
import {
  ErrAlreadyInRoom,
  ErrInvalidTelegramAuth,
  ErrRoomFull,
  ErrRoomNotFound,
  ErrRoomStarted,
  ErrTelegramUnavailable,
  ErrUnsupportedVersion,
  TypeTelegramCreatePracticeRoom,
  TypeTelegramCreateRoom,
  TypeTelegramJoinRoom,
} from '../protocol/types'
import type { RegistrationFailure } from '../registration/registration'
import {
  telegramLeaveRoom,
  telegramLookupSession,
  telegramRegister,
  type TelegramActionInput,
  type TelegramConflictContext,
  type TelegramLeaveOutcome,
  type TelegramRegistrationOutcome,
  type TelegramSessionLookupOutcome,
} from '../registration/telegram'
import { createSessionStore } from '../session/session'
import type { SessionStore, StoredSession } from '../session/session'
import type { TelegramAdapter } from '../telegram/adapter'
import {
  fetchTelegramConfig,
  type TelegramPublicConfig,
} from '../telegram/config'
import type { AppUpdates } from '../updates/controller'
import UpdateNotice from '../updates/UpdateNotice'

type BackendStatus = 'Checking' | 'Connected' | 'Disconnected'

type TelegramJoinRoomError =
  typeof ErrRoomNotFound | typeof ErrRoomFull | typeof ErrRoomStarted

type Screen =
  | {
      kind: 'entry'
      roomCode: string
      invalidInvite: boolean
      initialAlert?: string | null
    }
  | { kind: 'conflict'; session: StoredSession; roomCode: string }
  | { kind: 'room'; session: StoredSession }
  | { kind: 'telegram-loading'; roomCode: string | null }
  | {
      kind: 'telegram-startup-error'
      roomCode: string | null
      error: RegistrationFailure
    }
  | {
      kind: 'telegram-join-error'
      roomCode: string
      error: TelegramJoinRoomError
      actionError: string | null
      busy: boolean
    }
  | {
      kind: 'telegram-conflict'
      conflict: TelegramConflictContext
      pendingAction: TelegramActionInput
      consumeStartParam: boolean
      errorText: string | null
      busy: boolean
    }

type TelegramBootstrapResult =
  | {
      mode: 'join'
      targetCode: string
      outcome: TelegramRegistrationOutcome
    }
  | {
      mode: 'session'
      outcome: TelegramSessionLookupOutcome
    }

interface StartupContext {
  store: SessionStore
  isTelegram: boolean
  invite: InviteFromSearch
  decision: StartupDecision | null
  telegramRawStartParam: string | null
  telegramAuthDate: number | null
  telegramInviteWasConsumed: boolean
}

function removeRoomParameter() {
  window.history.replaceState(null, '', urlWithoutRoom(window.location.href))
}

function removeTelegramInviteParameters() {
  window.history.replaceState(
    null,
    '',
    urlWithoutTelegramInvite(window.location.href),
  )
}

function isJoinRoomError(
  error: RegistrationFailure,
): error is TelegramJoinRoomError {
  return (
    error === ErrRoomNotFound ||
    error === ErrRoomFull ||
    error === ErrRoomStarted
  )
}

function conflictHeading(
  activeRoomCode: string,
  action: TelegramActionInput,
): string {
  switch (action.type) {
    case TypeTelegramJoinRoom:
      return `You're in room ${activeRoomCode}. Join room ${action.room_code} instead?`
    case TypeTelegramCreateRoom:
      return `You're in room ${activeRoomCode}. Create a new room instead?`
    case TypeTelegramCreatePracticeRoom:
      return `You're in room ${activeRoomCode}. Start a practice game instead?`
  }
}

function conflictSwitchLabel(
  activeRoomCode: string,
  action: TelegramActionInput,
): string {
  switch (action.type) {
    case TypeTelegramJoinRoom:
      return `Leave ${activeRoomCode} & Join ${action.room_code}`
    case TypeTelegramCreateRoom:
      return `Leave ${activeRoomCode} & Create room`
    case TypeTelegramCreatePracticeRoom:
      return `Leave ${activeRoomCode} & Play vs bots`
  }
}

function actionRoomCode(action: TelegramActionInput): string {
  return action.type === TypeTelegramJoinRoom ? action.room_code : ''
}

function startupErrorHeading(error: RegistrationFailure): string {
  switch (error) {
    case ErrInvalidTelegramAuth:
      return 'Telegram session expired'
    case ErrUnsupportedVersion:
      return 'App update needed'
    case ErrTelegramUnavailable:
      return 'Telegram sign-in unavailable'
    default:
      return "Couldn't start session"
  }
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
  const [startupAttempt, setStartupAttempt] = useState(0)
  const bootstrapRef = useRef<{
    attempt: number
    promise: Promise<TelegramBootstrapResult>
  } | null>(null)
  const actionInFlight = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const registrationPending = useCallback((value: boolean) => {
    pendingRef.current.registration = value
    setPending(value || pendingRef.current.mutation)
  }, [])
  const mutationPending = useCallback((value: boolean) => {
    pendingRef.current.mutation = value
    setPending(value || pendingRef.current.registration)
  }, [])
  const [backendStatus, setBackendStatus] = useState<BackendStatus>('Checking')
  const [telegramConfig, setTelegramConfig] =
    useState<TelegramPublicConfig | null>(null)
  const [start] = useState<StartupContext>(() => {
    const store = createSessionStore()
    const isTelegram = telegram?.isTelegram() ?? false
    if (isTelegram) {
      const launch = telegramInviteFromLaunch(
        telegram?.getStartParam() ?? null,
        window.location.search,
      )
      const authDate = telegram?.getAuthDate() ?? null
      const consumed = isStartParamConsumed(authDate, launch.rawStartParam)
      const invite: InviteFromSearch = consumed
        ? { kind: 'none' }
        : launch.invite
      return {
        store,
        isTelegram: true,
        invite,
        decision: null,
        telegramRawStartParam: launch.rawStartParam,
        telegramAuthDate: authDate,
        telegramInviteWasConsumed: consumed,
      }
    }
    const invite = inviteFromSearch(window.location.search)
    const linkRoom = invite.kind === 'join' ? invite.roomCode : null
    return {
      store,
      isTelegram: false,
      invite,
      decision: decideStartup(store.load(), linkRoom),
      telegramRawStartParam: null,
      telegramAuthDate: null,
      telegramInviteWasConsumed: false,
    }
  })
  const { store } = start
  const [screen, setScreen] = useState<Screen>(() => {
    if (start.isTelegram) {
      return {
        kind: 'telegram-loading',
        roomCode: start.invite.kind === 'join' ? start.invite.roomCode : null,
      }
    }
    const decision = start.decision!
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
  const session =
    screen.kind === 'room' || screen.kind === 'conflict' ? screen.session : null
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

  const consumeTelegramLaunchInvite = useCallback(() => {
    removeTelegramInviteParameters()
    markStartParamConsumed(start.telegramAuthDate, start.telegramRawStartParam)
  }, [start.telegramAuthDate, start.telegramRawStartParam])

  useEffect(() => {
    if (!start.isTelegram) {
      return
    }
    let cancelled = false
    void fetchTelegramConfig().then((config) => {
      if (!cancelled) {
        setTelegramConfig(config)
      }
    })
    return () => {
      cancelled = true
    }
  }, [start.isTelegram])

  // Web: any invite parameter — usable or not — is consumed so a reload does
  // not repeat it. A conflicting link is consumed only after the user chooses.
  useEffect(() => {
    if (
      !start.isTelegram &&
      start.invite.kind !== 'none' &&
      start.decision?.kind !== 'conflict'
    ) {
      removeRoomParameter()
    }
  }, [start])

  // Telegram startup: server-authoritative single-call auto-join or session
  // recovery. Deduplicates per startupAttempt so React StrictMode remounts
  // share one token-rotating HTTP POST instead of racing two concurrent ones.
  useEffect(() => {
    if (!start.isTelegram || !telegram) {
      return
    }
    let cancelled = false
    const initData = telegram.getInitData() ?? ''

    if (
      bootstrapRef.current === null ||
      bootstrapRef.current.attempt !== startupAttempt
    ) {
      const promise: Promise<TelegramBootstrapResult> =
        start.invite.kind === 'join'
          ? (() => {
              const targetCode = start.invite.roomCode
              return telegramRegister(initData, {
                type: TypeTelegramJoinRoom,
                room_code: targetCode,
              }).then((outcome) => ({ mode: 'join', targetCode, outcome }))
            })()
          : telegramLookupSession(initData).then((outcome) => ({
              mode: 'session',
              outcome,
            }))
      bootstrapRef.current = { attempt: startupAttempt, promise }
    }

    async function applyBootstrap(result: TelegramBootstrapResult) {
      if (cancelled) return
      if (result.mode === 'join') {
        const { targetCode, outcome } = result
        if (outcome.ok) {
          consumeTelegramLaunchInvite()
          store.save(outcome.session)
          currentSession.current = outcome.session
          setScreen({ kind: 'room', session: outcome.session })
          return
        }
        if (outcome.error === ErrAlreadyInRoom) {
          currentSession.current = null
          setScreen({
            kind: 'telegram-conflict',
            conflict: outcome.conflict,
            pendingAction: {
              type: TypeTelegramJoinRoom,
              room_code: targetCode,
            },
            consumeStartParam: true,
            errorText: null,
            busy: false,
          })
          return
        }
        if (isJoinRoomError(outcome.error)) {
          consumeTelegramLaunchInvite()
          currentSession.current = null
          setScreen({
            kind: 'telegram-join-error',
            roomCode: targetCode,
            error: outcome.error,
            actionError: null,
            busy: false,
          })
          return
        }
        currentSession.current = null
        setScreen({
          kind: 'telegram-startup-error',
          roomCode: targetCode,
          error: outcome.error,
        })
        return
      }

      const { outcome } = result
      if (!outcome.ok) {
        currentSession.current = null
        setScreen({
          kind: 'telegram-startup-error',
          roomCode: null,
          error: outcome.error,
        })
        return
      }
      if (start.invite.kind === 'invalid' || start.telegramInviteWasConsumed) {
        consumeTelegramLaunchInvite()
      }
      if (outcome.session !== null) {
        store.save(outcome.session)
        currentSession.current = outcome.session
        setScreen({ kind: 'room', session: outcome.session })
        return
      }
      store.clear()
      currentSession.current = null
      setScreen({
        kind: 'entry',
        roomCode: '',
        invalidInvite: start.invite.kind === 'invalid',
        initialAlert: null,
      })
    }

    void bootstrapRef.current.promise.then(applyBootstrap)
    return () => {
      cancelled = true
    }
  }, [start, telegram, store, startupAttempt, consumeTelegramLaunchInvite])

  const showEntry = useCallback(
    (roomCode = '', initialAlert: string | null = null) => {
      currentSession.current = null
      setScreen({
        kind: 'entry',
        roomCode,
        invalidInvite: false,
        initialAlert,
      })
    },
    [],
  )

  const handleRegistered = useCallback(
    (nextSession: StoredSession) => {
      store.save(nextSession)
      currentSession.current = nextSession
      setScreen({ kind: 'room', session: nextSession })
    },
    [store],
  )

  const handleSessionCleared = useCallback(() => {
    store.clear()
    currentSession.current = null
  }, [store])

  const handleMembershipEnded = useCallback(() => {
    store.clear()
    showEntry()
  }, [store, showEntry])

  const handleTelegramConflict = useCallback(
    (conflict: TelegramConflictContext, pendingAction: TelegramActionInput) => {
      currentSession.current = null
      setScreen({
        kind: 'telegram-conflict',
        conflict,
        pendingAction,
        consumeStartParam: false,
        errorText: null,
        busy: false,
      })
    },
    [],
  )

  const handleJoinErrorCreateRoom = useCallback(async () => {
    if (!telegram || actionInFlight.current) {
      return
    }
    actionInFlight.current = true
    registrationPending(true)
    setScreen((prev) =>
      prev.kind === 'telegram-join-error'
        ? { ...prev, busy: true, actionError: null }
        : prev,
    )
    const initData = telegram.getInitData() ?? ''
    let outcome: TelegramRegistrationOutcome
    try {
      outcome = await telegramRegister(initData, {
        type: TypeTelegramCreateRoom,
      })
    } catch {
      outcome = { ok: false, error: 'internal_error' }
    } finally {
      actionInFlight.current = false
      if (mounted.current) {
        registrationPending(false)
      }
    }
    if (!mounted.current) return
    if (outcome.ok) {
      handleRegistered(outcome.session)
      return
    }
    if (outcome.error === ErrAlreadyInRoom) {
      handleTelegramConflict(outcome.conflict, {
        type: TypeTelegramCreateRoom,
      })
      return
    }
    setScreen((prev) =>
      prev.kind === 'telegram-join-error'
        ? {
            ...prev,
            busy: false,
            actionError: telegramRegistrationMessage(outcome.error, null),
          }
        : prev,
    )
  }, [telegram, registrationPending, handleRegistered, handleTelegramConflict])

  const handleConflictBack = useCallback(
    async (
      conflictRoomCode: string,
      pendingAction: TelegramActionInput,
      consumeStartParam: boolean,
    ) => {
      if (!telegram || actionInFlight.current) {
        return
      }
      actionInFlight.current = true
      registrationPending(true)
      setScreen((prev) =>
        prev.kind === 'telegram-conflict'
          ? { ...prev, busy: true, errorText: null }
          : prev,
      )
      const initData = telegram.getInitData() ?? ''
      let outcome: TelegramSessionLookupOutcome
      try {
        outcome = await telegramLookupSession(initData)
      } catch {
        outcome = { ok: false, error: 'internal_error' }
      } finally {
        actionInFlight.current = false
        if (mounted.current) {
          registrationPending(false)
        }
      }
      if (!mounted.current) return
      if (!outcome.ok) {
        setScreen((prev) =>
          prev.kind === 'telegram-conflict'
            ? {
                ...prev,
                busy: false,
                errorText: telegramRegistrationMessage(
                  outcome.error,
                  conflictRoomCode,
                ),
              }
            : prev,
        )
        return
      }
      if (consumeStartParam) {
        consumeTelegramLaunchInvite()
      }
      if (outcome.session !== null) {
        handleRegistered(outcome.session)
        return
      }
      store.clear()
      showEntry(
        actionRoomCode(pendingAction),
        `Room ${conflictRoomCode} is no longer active.`,
      )
    },
    [
      telegram,
      registrationPending,
      consumeTelegramLaunchInvite,
      handleRegistered,
      store,
      showEntry,
    ],
  )

  const handleConflictSwitch = useCallback(
    async (
      conflictRoomCode: string,
      pendingAction: TelegramActionInput,
      consumeStartParam: boolean,
    ) => {
      if (!telegram || actionInFlight.current) {
        return
      }
      actionInFlight.current = true
      registrationPending(true)
      setScreen((prev) =>
        prev.kind === 'telegram-conflict'
          ? { ...prev, busy: true, errorText: null }
          : prev,
      )
      const initData = telegram.getInitData() ?? ''
      try {
        let leave: TelegramLeaveOutcome
        try {
          leave = await telegramLeaveRoom(initData, conflictRoomCode)
        } catch {
          leave = { ok: false, error: 'internal_error' }
        }
        if (!mounted.current) {
          return
        }
        if (!leave.ok && leave.error !== ErrRoomNotFound) {
          setScreen((prev) =>
            prev.kind === 'telegram-conflict'
              ? {
                  ...prev,
                  busy: false,
                  errorText: telegramRegistrationMessage(
                    leave.error,
                    conflictRoomCode,
                  ),
                }
              : prev,
          )
          return
        }
        store.clear()
        currentSession.current = null
        if (consumeStartParam) {
          consumeTelegramLaunchInvite()
        }
        let outcome: TelegramRegistrationOutcome
        try {
          outcome = await telegramRegister(initData, pendingAction)
        } catch {
          outcome = { ok: false, error: 'internal_error' }
        }
        if (!mounted.current) return
        if (outcome.ok) {
          handleRegistered(outcome.session)
          return
        }
        if (outcome.error === ErrAlreadyInRoom) {
          setScreen({
            kind: 'telegram-conflict',
            conflict: outcome.conflict,
            pendingAction,
            consumeStartParam: false,
            errorText: null,
            busy: false,
          })
          return
        }
        if (
          pendingAction.type === TypeTelegramJoinRoom &&
          isJoinRoomError(outcome.error)
        ) {
          setScreen({
            kind: 'telegram-join-error',
            roomCode: pendingAction.room_code,
            error: outcome.error,
            actionError: null,
            busy: false,
          })
          return
        }
        const code = actionRoomCode(pendingAction)
        showEntry(code, telegramRegistrationMessage(outcome.error, code))
      } finally {
        actionInFlight.current = false
        if (mounted.current) {
          registrationPending(false)
        }
      }
    },
    [
      telegram,
      registrationPending,
      store,
      consumeTelegramLaunchInvite,
      handleRegistered,
      showEntry,
    ],
  )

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
    case 'telegram-loading':
      content = (
        <section className="panel">
          <p role="status">
            {screen.roomCode !== null
              ? `Joining room ${screen.roomCode}…`
              : 'Checking for an active game…'}
          </p>
        </section>
      )
      break
    case 'telegram-startup-error':
      content = (
        <section className="panel">
          <h2>{startupErrorHeading(screen.error)}</h2>
          <p role="alert">
            {telegramRegistrationMessage(screen.error, screen.roomCode)}
          </p>
          {screen.error === ErrUnsupportedVersion && (
            <div className="actions">
              <button type="button" onClick={() => window.location.reload()}>
                Reload
              </button>
            </div>
          )}
          {screen.error !== ErrInvalidTelegramAuth &&
            screen.error !== ErrUnsupportedVersion && (
              <div className="actions">
                <button
                  type="button"
                  onClick={() => {
                    setScreen({
                      kind: 'telegram-loading',
                      roomCode: screen.roomCode,
                    })
                    setStartupAttempt((value) => value + 1)
                  }}
                >
                  Try again
                </button>
              </div>
            )}
        </section>
      )
      break
    case 'telegram-join-error':
      content = (
        <section className="panel">
          <h2>Couldn&apos;t join room {screen.roomCode}</h2>
          <p role="alert">
            {telegramRegistrationMessage(screen.error, screen.roomCode)}
          </p>
          <div className="actions">
            <button
              type="button"
              disabled={screen.busy}
              onClick={() => void handleJoinErrorCreateRoom()}
            >
              Create room
            </button>
            <button
              type="button"
              className="secondary"
              disabled={screen.busy}
              onClick={() => {
                if (!actionInFlight.current) {
                  showEntry()
                }
              }}
            >
              Open entry screen
            </button>
          </div>
          {screen.busy && <p className="note">Working…</p>}
          {screen.actionError !== null && (
            <p className="form-error" role="alert">
              {screen.actionError}
            </p>
          )}
        </section>
      )
      break
    case 'telegram-conflict':
      content = (
        <section className="panel">
          <h2>
            {conflictHeading(screen.conflict.room_code, screen.pendingAction)}
          </h2>
          {screen.conflict.game_id !== null && (
            <p className="note">
              Leaving a started game hands your seat to a bot permanently.
            </p>
          )}
          <div className="actions">
            <button
              type="button"
              disabled={screen.busy}
              onClick={() =>
                void handleConflictBack(
                  screen.conflict.room_code,
                  screen.pendingAction,
                  screen.consumeStartParam,
                )
              }
            >
              Back to {screen.conflict.room_code}
            </button>
            <button
              type="button"
              className="secondary"
              disabled={screen.busy}
              onClick={() =>
                void handleConflictSwitch(
                  screen.conflict.room_code,
                  screen.pendingAction,
                  screen.consumeStartParam,
                )
              }
            >
              {conflictSwitchLabel(
                screen.conflict.room_code,
                screen.pendingAction,
              )}
            </button>
          </div>
          {screen.busy && <p className="note">Working…</p>}
          {screen.errorText !== null && (
            <p className="form-error" role="alert">
              {screen.errorText}
            </p>
          )}
        </section>
      )
      break
    case 'entry':
      content = (
        <EntryScreen
          key={`${screen.roomCode}:${screen.initialAlert ?? ''}:${screen.invalidInvite}`}
          initialRoomCode={screen.roomCode}
          invalidInvite={screen.invalidInvite}
          initialAlert={screen.initialAlert}
          telegram={telegram}
          onRegistered={handleRegistered}
          onConflict={handleTelegramConflict}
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
          onSessionRefreshed={handleRegistered}
          onSessionCleared={handleSessionCleared}
          onConflict={handleTelegramConflict}
          onPendingChange={mutationPending}
          onActiveGameChange={setActiveGame}
          telegram={telegram}
          telegramConfig={telegramConfig}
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
