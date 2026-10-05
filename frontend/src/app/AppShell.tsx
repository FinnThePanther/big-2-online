import type { ReactNode } from 'react'

interface AppShellProps {
  status: ReactNode
  children: ReactNode
}

export default function AppShell({ status, children }: AppShellProps) {
  return (
    <div className="app-shell">
      <header className="app-header">
        <h1>Big 2 Online</h1>
        <p role="status" className="app-status">
          {status}
        </p>
      </header>
      <main>{children}</main>
    </div>
  )
}
