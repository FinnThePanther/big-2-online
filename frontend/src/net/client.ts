import {
  StatusAccepted,
  StatusRejected,
  TypeAuthenticate,
  TypeCommandResult,
  TypeGameCompleted,
  TypeGameStarted,
  TypeHeartbeat,
  TypeLeaveRoom,
  TypeRoomUpdated,
  TypeStateSnapshot,
  TypeStateUpdated,
  TypeSyncState,
  Version,
} from '../protocol/types'
import type {
  AuthenticateCommand,
  ClientCommand,
  RoomState,
  ServerEvent,
} from '../protocol/types'

// 'reconnecting' covers every attempt after the client has been ready once:
// waiting, opening and authenticating. The room stays the last authoritative one.
export type ConnectionStatus =
  'idle' | 'connecting' | 'authenticating' | 'ready' | 'reconnecting' | 'closed'

export type CloseReason =
  | 'left'
  | 'server_shutdown'
  | 'protocol_error'
  | 'overflow'
  | 'replaced'
  | 'incompatible'
  | 'session_rejected'
  | 'lost'
  | 'client_closed'

export interface CloseInfo {
  code: number
  reason: CloseReason
  retryable: boolean
}

export interface ClientSnapshot {
  status: ConnectionStatus
  room: RoomState | null
  close: CloseInfo | null
}

export interface WebSocketLike {
  send(data: string): void
  close(code?: number, reason?: string): void
  onopen: ((event: unknown) => void) | null
  onmessage: ((event: { data: unknown }) => void) | null
  onclose: ((event: { code: number }) => void) | null
  onerror: ((event: unknown) => void) | null
}

type WithoutEnvelopeIDs<C> = C extends AuthenticateCommand
  ? never
  : Omit<C, 'version' | 'command_id'>
export type OutgoingCommand = WithoutEnvelopeIDs<ClientCommand>

export type LifecycleTrigger = 'visible' | 'online' | 'pageshow' | 'activated'

// The page events that make a connection worth checking or retrying now.
export interface PageLifecycle {
  visible(): boolean
  subscribe(listener: (trigger: LifecycleTrigger) => void): () => void
}

export interface ClientOptions {
  sessionToken: string
  url?: string
  createSocket?: (url: string) => WebSocketLike
  lifecycle?: PageLifecycle
  // Used only for retry jitter.
  random?: () => number
  onInvalidMessage?: (problem: string) => void
  onMembershipEnded?: () => void
  onPendingMutationsChange?: (pending: boolean) => void
}

export interface GameClient {
  connect(): void
  send(command: OutgoingCommand): string | null
  subscribe(listener: (event: ServerEvent | null) => void): () => void
  getSnapshot(): ClientSnapshot
  // Starts an attempt now while reconnecting; otherwise does nothing.
  reconnectNow(): void
  close(): void
}

const NormalClosure = 1000
const RetryBaseMs = [500, 1000, 2000, 4000, 8000, 10000]
const ProbeTimeoutMs = 5000
const UnansweredMs = 5000
const SilenceMs = 30000

const stateEventTypes: ReadonlySet<string> = new Set([
  TypeStateSnapshot,
  TypeRoomUpdated,
  TypeGameStarted,
  TypeStateUpdated,
  TypeGameCompleted,
])

export function classifyClose(code: number): Omit<CloseInfo, 'code'> {
  switch (code) {
    case 1000:
      return { reason: 'left', retryable: false }
    case 1001:
      return { reason: 'server_shutdown', retryable: true }
    case 1003:
    case 1009:
      return { reason: 'protocol_error', retryable: false }
    case 1013:
      return { reason: 'overflow', retryable: true }
    case 4001:
      return { reason: 'replaced', retryable: false }
    case 4002:
      return { reason: 'incompatible', retryable: false }
    case 4003:
      return { reason: 'session_rejected', retryable: false }
    default:
      return { reason: 'lost', retryable: true }
  }
}

export function defaultSocketUrl(location: {
  protocol: string
  host: string
}): string {
  const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${scheme}//${location.host}/api/ws`
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

// Checks only the outer shape. The problem text never includes the payload.
function parseServerEvent(
  data: unknown,
): { event: ServerEvent } | { problem: string } {
  if (typeof data !== 'string') {
    return { problem: 'frame is not text' }
  }
  let frame: unknown
  try {
    frame = JSON.parse(data)
  } catch {
    return { problem: 'frame is not valid JSON' }
  }
  if (!isObject(frame)) {
    return { problem: 'frame is not a JSON object' }
  }
  if (frame.version !== Version) {
    return { problem: 'unsupported frame version' }
  }
  if (frame.type === TypeCommandResult) {
    if (frame.status !== StatusAccepted && frame.status !== StatusRejected) {
      return { problem: 'command result has an unknown status' }
    }
  } else if (frame.type === TypeHeartbeat) {
    if (typeof frame.payload !== 'string') {
      return { problem: 'heartbeat has no payload' }
    }
  } else if (
    typeof frame.type !== 'string' ||
    !stateEventTypes.has(frame.type)
  ) {
    return { problem: 'unknown frame type' }
  } else if (!isObject(frame.state)) {
    return { problem: 'state event has no state object' }
  }
  return { event: frame as unknown as ServerEvent }
}

export function browserLifecycle(): PageLifecycle {
  return {
    visible: () => document.visibilityState !== 'hidden',
    subscribe(listener) {
      const onVisibility = () => {
        if (document.visibilityState !== 'hidden') {
          listener('visible')
        }
      }
      const onOnline = () => listener('online')
      const onPageShow = () => listener('pageshow')
      document.addEventListener('visibilitychange', onVisibility)
      window.addEventListener('online', onOnline)
      window.addEventListener('pageshow', onPageShow)
      return () => {
        document.removeEventListener('visibilitychange', onVisibility)
        window.removeEventListener('online', onOnline)
        window.removeEventListener('pageshow', onPageShow)
      }
    },
  }
}

type Timer = ReturnType<typeof setTimeout>

export function createGameClient(options: ClientOptions): GameClient {
  const lifecycle = options.lifecycle ?? browserLifecycle()
  const random = options.random ?? Math.random
  const listeners = new Set<(event: ServerEvent | null) => void>()
  const leaveIDs = new Set<string>()
  // Mutation frames with no result yet, by command ID, in send order. They are
  // re-sent unchanged after a reconnect.
  const unanswered = new Map<string, { frame: string; timer: Timer | null }>()
  let snapshot: ClientSnapshot = { status: 'idle', room: null, close: null }
  let socket: WebSocketLike | null = null
  let started = false
  let authID = ''
  let authAccepted = false
  let stateReceived = false
  let clientClosing = false
  let membershipEnded = false
  let everReady = false
  let rejectedSinceReady = false
  let attempts = 0
  let retryTimer: Timer | null = null
  let probeTimer: Timer | null = null
  let silenceTimer: Timer | null = null
  let unsubscribeLifecycle: (() => void) | null = null
  let reportedPending = false

  function reportPending() {
    const pending = unanswered.size > 0
    if (pending !== reportedPending) {
      reportedPending = pending
      options.onPendingMutationsChange?.(pending)
    }
  }

  function clearUnanswered() {
    unanswered.clear()
    reportPending()
  }

  function notify(event: ServerEvent | null) {
    for (const listener of [...listeners]) {
      listener(event)
    }
  }

  function update(patch: Partial<ClientSnapshot>) {
    snapshot = { ...snapshot, ...patch }
  }

  function setStatus(status: ConnectionStatus, close: CloseInfo | null = null) {
    update({ status, close })
    notify(null)
  }

  function endMembership() {
    if (!membershipEnded) {
      membershipEnded = true
      options.onMembershipEnded?.()
    }
  }

  function clearTimer(timer: Timer | null) {
    if (timer !== null) {
      clearTimeout(timer)
    }
  }

  function stopLiveTimers() {
    clearTimer(probeTimer)
    probeTimer = null
    clearTimer(silenceTimer)
    silenceTimer = null
    for (const entry of unanswered.values()) {
      clearTimer(entry.timer)
      entry.timer = null
    }
  }

  // Only the current socket's events matter, so a socket the client gives up
  // on is detached before it is closed.
  function dropSocket(closeIt: boolean) {
    if (socket === null) {
      return
    }
    const old = socket
    socket = null
    old.onopen = null
    old.onmessage = null
    old.onclose = null
    old.onerror = null
    if (closeIt) {
      old.close(NormalClosure)
    }
  }

  function terminate(info: CloseInfo) {
    clearTimer(retryTimer)
    retryTimer = null
    stopLiveTimers()
    clearUnanswered()
    unsubscribeLifecycle?.()
    unsubscribeLifecycle = null
    setStatus('closed', info)
  }

  function armUnanswered(commandID: string) {
    const entry = unanswered.get(commandID)
    if (entry === undefined) {
      return
    }
    clearTimer(entry.timer)
    entry.timer = setTimeout(probe, UnansweredMs)
  }

  // sync_state is side-effect free; any frame back shows the socket is alive.
  function probe() {
    if (snapshot.status !== 'ready' || socket === null || probeTimer !== null) {
      return
    }
    const probeFrame = {
      version: Version,
      type: TypeSyncState,
      command_id: crypto.randomUUID(),
    }
    socket.send(JSON.stringify(probeFrame))
    probeTimer = setTimeout(() => {
      probeTimer = null
      beginReconnect(true)
    }, ProbeTimeoutMs)
  }

  // Every frame is a sign of life. While ready, 30 s without one runs the probe.
  function restartSilenceTimer() {
    clearTimer(silenceTimer)
    silenceTimer = null
    if (snapshot.status === 'ready' && socket !== null && !clientClosing) {
      silenceTimer = setTimeout(() => {
        silenceTimer = null
        probe()
      }, SilenceMs)
    }
  }

  function startAttempt() {
    clearTimer(retryTimer)
    retryTimer = null
    dropSocket(true)
    authAccepted = false
    stateReceived = false
    const url = options.url ?? defaultSocketUrl(window.location)
    // The browser WebSocket satisfies WebSocketLike; its handler parameter
    // types are narrower than the interface's `unknown`.
    const createSocket =
      options.createSocket ??
      ((target: string) => new WebSocket(target) as unknown as WebSocketLike)
    const created = createSocket(url)
    socket = created
    created.onopen = handleOpen
    created.onmessage = (event) => handleMessage(event.data)
    created.onclose = (event) => handleClose(event.code)
  }

  // Waits 0.5 s, 1 s, 2 s, 4 s, 8 s, then 10 s, each with jitter. While the page
  // is hidden nothing is scheduled; the next lifecycle trigger resumes.
  function scheduleRetry() {
    clearTimer(retryTimer)
    retryTimer = null
    if (!lifecycle.visible()) {
      return
    }
    const base = RetryBaseMs[Math.min(attempts, RetryBaseMs.length - 1)]
    attempts += 1
    retryTimer = setTimeout(
      () => {
        retryTimer = null
        if (lifecycle.visible()) {
          startAttempt()
        }
      },
      base * (0.8 + 0.4 * random()),
    )
  }

  function attemptNow() {
    attempts = 0
    startAttempt()
  }

  function beginReconnect(immediate: boolean) {
    dropSocket(true)
    stopLiveTimers()
    if (snapshot.status !== 'reconnecting') {
      setStatus('reconnecting')
    }
    if (immediate && lifecycle.visible()) {
      attemptNow()
    } else {
      scheduleRetry()
    }
  }

  function handleLifecycle() {
    if (snapshot.status === 'ready') {
      probe()
    } else if (
      snapshot.status === 'reconnecting' &&
      socket === null &&
      lifecycle.visible()
    ) {
      attemptNow()
    }
  }

  function handleOpen() {
    authID = crypto.randomUUID()
    const authenticate: AuthenticateCommand = {
      version: Version,
      type: TypeAuthenticate,
      command_id: authID,
      session_token: options.sessionToken,
    }
    if (snapshot.status !== 'reconnecting') {
      setStatus('authenticating')
    }
    socket?.send(JSON.stringify(authenticate))
  }

  function handleMessage(data: unknown) {
    clearTimer(probeTimer)
    probeTimer = null
    processMessage(data)
    restartSilenceTimer()
  }

  function processMessage(data: unknown) {
    const parsed = parseServerEvent(data)
    if ('problem' in parsed) {
      options.onInvalidMessage?.(parsed.problem)
      return
    }
    const { event } = parsed

    if (event.type === TypeHeartbeat) {
      // Answered from the message handler, not a timer, and kept from subscribers.
      socket?.send(
        JSON.stringify({
          version: Version,
          type: TypeHeartbeat,
          payload: event.payload,
        }),
      )
      return
    }

    if (event.type === TypeCommandResult) {
      if (event.status === StatusAccepted) {
        if (event.command_id === authID) {
          authAccepted = true
        }
        if (event.command_id !== null && leaveIDs.has(event.command_id)) {
          endMembership()
        }
      }
      if (event.command_id !== null) {
        clearTimer(unanswered.get(event.command_id)?.timer ?? null)
        unanswered.delete(event.command_id)
        reportPending()
      }
    } else {
      stateReceived = true
      if (
        snapshot.room === null ||
        event.state.room_revision >= snapshot.room.room_revision
      ) {
        update({ room: event.state })
      }
    }

    const becameReady =
      (snapshot.status === 'authenticating' ||
        snapshot.status === 'reconnecting') &&
      authAccepted &&
      stateReceived
    if (becameReady) {
      const resend = [...unanswered]
      everReady = true
      rejectedSinceReady = false
      attempts = 0
      setStatus('ready')
      notify(event)
      // After the snapshot, so the server has authenticated this connection.
      for (const [commandID, entry] of resend) {
        socket?.send(entry.frame)
        armUnanswered(commandID)
      }
      return
    }
    notify(event)
  }

  function handleClose(code: number) {
    if (clientClosing) {
      terminate({ code, reason: 'client_closed', retryable: false })
      return
    }
    const info = classifyClose(code)
    const retry =
      everReady && (info.retryable || (code === 4003 && !rejectedSinceReady))
    if (retry) {
      // Only an unbroken run of 4003 closes ends the session.
      rejectedSinceReady = code === 4003
      dropSocket(false)
      beginReconnect(false)
      return
    }
    terminate({ code, ...info })
    if (code === NormalClosure) {
      endMembership()
    }
  }

  return {
    connect() {
      if (started) {
        return
      }
      started = true
      unsubscribeLifecycle = lifecycle.subscribe(handleLifecycle)
      startAttempt()
      setStatus('connecting')
    },
    send(command) {
      if (clientClosing || snapshot.status !== 'ready' || socket === null) {
        return null
      }
      const commandID = crypto.randomUUID()
      if (command.type === TypeLeaveRoom) {
        leaveIDs.add(commandID)
      }
      const frame = JSON.stringify({
        ...command,
        version: Version,
        command_id: commandID,
      })
      if (command.type !== TypeSyncState) {
        unanswered.set(commandID, { frame, timer: null })
        reportPending()
        armUnanswered(commandID)
      }
      socket.send(frame)
      return commandID
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
    getSnapshot() {
      return snapshot
    },
    reconnectNow() {
      if (snapshot.status === 'reconnecting') {
        attemptNow()
      }
    },
    close() {
      stopLiveTimers()
      clearUnanswered()
      if (snapshot.status === 'reconnecting') {
        dropSocket(true)
        terminate({
          code: NormalClosure,
          reason: 'client_closed',
          retryable: false,
        })
        return
      }
      if (socket !== null) {
        clientClosing = true
        clearTimer(retryTimer)
        stopLiveTimers()
        unsubscribeLifecycle?.()
        unsubscribeLifecycle = null
        socket.close(NormalClosure)
      }
    },
  }
}
