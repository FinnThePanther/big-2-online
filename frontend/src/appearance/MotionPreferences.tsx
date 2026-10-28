import {
  createContext,
  useContext,
  useSyncExternalStore,
  type ReactNode,
} from 'react'
import { MotionConfig } from 'motion/react'
import type { AppearanceController } from './controller'

const ReducedMotion = createContext(false)

export function useReducedMotionPreference() {
  return useContext(ReducedMotion)
}

export default function MotionPreferences({
  controller,
  children,
}: {
  controller: AppearanceController
  children: ReactNode
}) {
  const snapshot = useSyncExternalStore(
    controller.subscribe,
    controller.getSnapshot,
  )
  return (
    <ReducedMotion.Provider value={snapshot.resolvedMotion === 'reduce'}>
      {/* Explicit live policy below replaces Motion's mount-time OS detection. */}
      <MotionConfig reducedMotion="never">{children}</MotionConfig>
    </ReducedMotion.Provider>
  )
}
