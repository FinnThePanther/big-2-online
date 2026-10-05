import {
  StatusAccepted,
  StatusRejected,
  TypeAuthenticate,
  TypeCommandResult,
  TypeGameCompleted,
  TypeGameStarted,
  TypeLeaveRoom,
  TypeRoomUpdated,
  TypeStateSnapshot,
  TypeStateUpdated,
  Version,
} from '../protocol/types'
import type {
  AuthenticateCommand,
  ClientCommand,
  RoomState,
  ServerEvent,
} from '../protocol/types'

export type ConnectionStatus =
  'idle' | 'connecting' | 'authenticating' | 'ready' | 'closed'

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

export interface ClientOptions {
  sessionToken: string
  url?: string
  createSocket?: (url: string) => WebSocketLike
  onInvalidMessage?: (problem: string) => void
  onMembershipEnded?: () => void
}

export interface GameClient {
  connect(): void
  send(command: OutgoingCommand): string | null
  subscribe(listener: (event: ServerEvent | null) => void): () => void
  getSnapshot(): ClientSnapshot
  close(): void
}

const NormalClosure = 1000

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

export function createGameClient(options: ClientOptions): GameClient {
  const listeners = new Set<(event: ServerEvent | null) => void>()
  const leaveIDs = new Set<string>()
  let snapshot: ClientSnapshot = { status: 'idle', room: null, close: null }
  let socket: WebSocketLike | null = null
  let authID = ''
  let authAccepted = false
  let stateReceived = false
  let clientClosing = false
  let membershipEnded = false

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

  function handleOpen() {
    authID = crypto.randomUUID()
    const authenticate: AuthenticateCommand = {
      version: Version,
      type: TypeAuthenticate,
      command_id: authID,
      session_token: options.sessionToken,
    }
    setStatus('authenticating')
    socket?.send(JSON.stringify(authenticate))
  }

  function handleMessage(data: unknown) {
    const parsed = parseServerEvent(data)
    if ('problem' in parsed) {
      options.onInvalidMessage?.(parsed.problem)
      return
    }
    const { event } = parsed

    if (event.type === TypeCommandResult) {
      if (event.status === StatusAccepted) {
        if (event.command_id === authID) {
          authAccepted = true
        }
        if (event.command_id !== null && leaveIDs.has(event.command_id)) {
          endMembership()
        }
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

    if (snapshot.status === 'authenticating' && authAccepted && stateReceived) {
      setStatus('ready')
    }
    notify(event)
  }

  function handleClose(code: number) {
    const info: CloseInfo = clientClosing
      ? { code, reason: 'client_closed', retryable: false }
      : { code, ...classifyClose(code) }
    setStatus('closed', info)
    if (code === NormalClosure && !clientClosing) {
      endMembership()
    }
  }

  return {
    connect() {
      if (socket !== null) {
        return
      }
      const url = options.url ?? defaultSocketUrl(window.location)
      // The browser WebSocket satisfies WebSocketLike; its handler parameter
      // types are narrower than the interface's `unknown`.
      const createSocket =
        options.createSocket ??
        ((target: string) => new WebSocket(target) as unknown as WebSocketLike)
      const created = createSocket(url)
      socket = created
      setStatus('connecting')
      created.onopen = handleOpen
      created.onmessage = (event) => handleMessage(event.data)
      created.onclose = (event) => handleClose(event.code)
    },
    send(command) {
      if (clientClosing || snapshot.status !== 'ready' || socket === null) {
        return null
      }
      const commandID = crypto.randomUUID()
      if (command.type === TypeLeaveRoom) {
        leaveIDs.add(commandID)
      }
      socket.send(
        JSON.stringify({ ...command, version: Version, command_id: commandID }),
      )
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
    close() {
      if (socket !== null) {
        clientClosing = true
        socket.close(NormalClosure)
      }
    },
  }
}
