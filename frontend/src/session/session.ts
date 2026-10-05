export const SessionStorageKey = 'big2.session.v1'

export interface StoredSession {
  session_token: string
  room_code: string
  player_id: string
}

export interface SessionStore {
  load(): StoredSession | null
  save(session: StoredSession): void
  clear(): void
  readonly persistent: boolean
}

function parseSession(raw: string): StoredSession | null {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return null
  }
  const { session_token, room_code, player_id } = value as Record<
    string,
    unknown
  >
  if (
    typeof session_token !== 'string' ||
    typeof room_code !== 'string' ||
    typeof player_id !== 'string' ||
    session_token === '' ||
    room_code === '' ||
    player_id === ''
  ) {
    return null
  }
  return { session_token, room_code, player_id }
}

// Stores one session in browser storage. If storage is unavailable, the store
// switches permanently to memory and reports persistent as false.
export function createSessionStore(
  getStorage: () => Storage = () => window.localStorage,
): SessionStore {
  let persistent = true
  let memory: StoredSession | null = null

  return {
    get persistent() {
      return persistent
    },
    load() {
      if (persistent) {
        try {
          const storage = getStorage()
          const raw = storage.getItem(SessionStorageKey)
          if (raw === null) {
            return null
          }
          const session = parseSession(raw)
          if (session === null) {
            storage.removeItem(SessionStorageKey)
          }
          return session
        } catch {
          persistent = false
          memory = null
        }
      }
      return memory
    },
    save(session) {
      const stored: StoredSession = {
        session_token: session.session_token,
        room_code: session.room_code,
        player_id: session.player_id,
      }
      if (persistent) {
        try {
          getStorage().setItem(SessionStorageKey, JSON.stringify(stored))
          return
        } catch {
          persistent = false
        }
      }
      memory = stored
    },
    clear() {
      if (persistent) {
        try {
          getStorage().removeItem(SessionStorageKey)
          return
        } catch {
          persistent = false
        }
      }
      memory = null
    },
  }
}
