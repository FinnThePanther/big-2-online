import { createContext, useContext, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

interface AppShellProps {
  status: ReactNode
  children: ReactNode
}

// The element HeaderAction renders into; null outside an AppShell.
const HeaderSlot = createContext<HTMLElement | null>(null)

export default function AppShell({ status, children }: AppShellProps) {
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  return (
    <HeaderSlot.Provider value={slot}>
      <div className="app-shell">
        <header className="app-header">
          <h1>Big 2 Online</h1>
          <p role="status" className="app-status">
            {status}
          </p>
          <div className="app-header-action" ref={setSlot} />
        </header>
        <main>{children}</main>
      </div>
    </HeaderSlot.Provider>
  )
}

// Puts a control in the app header. Renders nothing outside an AppShell.
export function HeaderAction({ children }: { children: ReactNode }) {
  const slot = useContext(HeaderSlot)
  return slot === null ? null : createPortal(children, slot)
}
