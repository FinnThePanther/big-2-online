import { useEffect, useState } from 'react'

const EscalateMs = 60_000

// Shown while the client reconnects. It is mounted only while reconnecting, so
// its 60 s clock starts at each loss. After that it adds manual actions;
// automatic retrying continues either way.
export default function ReconnectStrip({
  onTryAgain,
  onStartOver,
}: {
  onTryAgain: () => void
  onStartOver: () => void
}) {
  const [stuck, setStuck] = useState(false)

  useEffect(() => {
    const timer = setTimeout(() => setStuck(true), EscalateMs)
    return () => clearTimeout(timer)
  }, [])

  return (
    <div className="reconnect-strip">
      <p role="status">
        {stuck
          ? 'Still trying to reconnect. Check your connection.'
          : 'Reconnecting…'}
      </p>
      {stuck && (
        <div className="actions">
          <button type="button" onClick={onTryAgain}>
            Try again
          </button>
          <button type="button" className="secondary" onClick={onStartOver}>
            Start over
          </button>
        </div>
      )}
    </div>
  )
}
