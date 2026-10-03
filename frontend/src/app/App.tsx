import { useEffect, useState } from 'react'

type BackendStatus = 'Checking' | 'Connected' | 'Disconnected'

export default function App() {
  const [backendStatus, setBackendStatus] = useState<BackendStatus>('Checking')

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

  return (
    <main>
      <h1>Big 2 Online</h1>
      <p role="status">Backend: {backendStatus}</p>
    </main>
  )
}
