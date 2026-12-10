import {
  createContext,
  useContext,
  useLayoutEffect,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import AppearancePicker from '../appearance/AppearancePicker'
import MotionPreferences from '../appearance/MotionPreferences'
import {
  createAppearanceController,
  type AppearanceController,
} from '../appearance/controller'
import { syncTelegramTheme, type TelegramAdapter } from '../telegram/adapter'

interface AppShellProps {
  status: ReactNode
  children: ReactNode
  notice?: ReactNode
  appearance?: AppearanceController
  telegram?: TelegramAdapter
}

// The element HeaderAction renders into; null outside an AppShell.
const HeaderSlot = createContext<HTMLElement | null>(null)

export default function AppShell({
  status,
  children,
  notice,
  appearance,
  telegram,
}: AppShellProps) {
  const [controller] = useState(
    () => appearance ?? createAppearanceController(),
  )
  useLayoutEffect(() => {
    controller.start()
    const stopTelegramTheme = telegram
      ? syncTelegramTheme(telegram, controller)
      : undefined
    return () => {
      stopTelegramTheme?.()
      controller.stop()
    }
  }, [controller, telegram])
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  return (
    <MotionPreferences controller={controller}>
      <HeaderSlot.Provider value={slot}>
        <div className="app-shell">
          <header className="app-header">
            <h1>Big 2 Online</h1>
            <p role="status" className="app-status">
              {status}
            </p>
            <div className="app-header-controls">
              <AppearancePicker controller={controller} telegram={telegram} />
              <div className="app-header-action" ref={setSlot} />
            </div>
          </header>
          {notice}
          <main>{children}</main>
        </div>
      </HeaderSlot.Provider>
    </MotionPreferences>
  )
}

// Puts a control in the app header. Renders nothing outside an AppShell.
export function HeaderAction({ children }: { children: ReactNode }) {
  const slot = useContext(HeaderSlot)
  return slot === null ? null : createPortal(children, slot)
}
