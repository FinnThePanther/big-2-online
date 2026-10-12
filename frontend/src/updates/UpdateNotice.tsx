import { useId, useState, useSyncExternalStore } from 'react'
import type { AppUpdates } from './controller'

export default function UpdateNotice({
  updates,
  blocked,
  memoryOnly,
  canReload,
}: {
  updates: AppUpdates
  blocked: boolean
  memoryOnly: boolean
  canReload: () => boolean
}) {
  const snapshot = useSyncExternalStore(updates.subscribe, updates.getSnapshot)
  const [confirming, setConfirming] = useState(false)
  const statusId = useId()
  if (!snapshot.ready) return null
  const disabled = blocked || snapshot.applying
  const status = snapshot.applying
    ? 'Applying update…'
    : blocked
      ? 'Waiting for your current action to finish.'
      : snapshot.error

  function requestReload() {
    if (!canReload()) return
    if (memoryOnly) {
      setConfirming(true)
    } else {
      updates.requestReload(canReload)
    }
  }

  return (
    <section className="update-notice" aria-label="App update">
      <div className="update-copy">
        <p className="update-title" role="status">
          Update available
        </p>
        {status && (
          <p id={statusId} role="status">
            {status}
          </p>
        )}
        {confirming && (
          <p role="alert">
            Your session is only in memory. Reloading loses your seat.
          </p>
        )}
      </div>
      <div className="update-actions">
        {confirming ? (
          <>
            <button
              type="button"
              disabled={disabled}
              aria-describedby={status ? statusId : undefined}
              onClick={() => {
                if (!canReload()) return
                setConfirming(false)
                updates.requestReload(canReload)
              }}
            >
              Reload anyway
            </button>
            <button
              type="button"
              className="secondary"
              onClick={() => setConfirming(false)}
            >
              Cancel
            </button>
          </>
        ) : (
          <button
            type="button"
            disabled={disabled}
            aria-describedby={status ? statusId : undefined}
            onClick={requestReload}
          >
            Reload to update
          </button>
        )}
      </div>
    </section>
  )
}
