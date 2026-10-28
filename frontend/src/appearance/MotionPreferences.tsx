import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useRef,
  useSyncExternalStore,
  type ReactNode,
  type RefCallback,
} from 'react'
import {
  cancelFrame,
  frame,
  MotionConfig,
  visualElementStore,
} from 'motion/react'
import type { AppearanceController } from './controller'

const ReducedMotion = createContext(false)
const LayoutMotionRef = createContext<RefCallback<HTMLElement>>(() => {})

export function useReducedMotionPreference() {
  return useContext(ReducedMotion)
}

export function useMotionLayoutRef() {
  return useContext(LayoutMotionRef)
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
  const reduce = snapshot.resolvedMotion === 'reduce'
  const layoutElements = useRef(new Set<HTMLElement>())
  const registerLayout = useCallback<RefCallback<HTMLElement>>((element) => {
    if (!element) return
    layoutElements.current.add(element)
    return () => {
      layoutElements.current.delete(element)
    }
  }, [])
  useLayoutEffect(() => {
    if (!reduce) return
    const settle = () => {
      for (const element of layoutElements.current) {
        visualElementStore.get(element)?.projection?.finishAnimation()
      }
    }
    // Durations only affect new layouts. Finish active and next-frame queued
    // projections without clearing shared-layout registrations or remounting.
    settle()
    frame.preRender(settle)
    return () => cancelFrame(settle)
  }, [reduce])
  return (
    <ReducedMotion.Provider value={reduce}>
      <LayoutMotionRef.Provider value={registerLayout}>
        {/* Explicit live policy below replaces Motion's mount-time OS detection. */}
        <MotionConfig reducedMotion="never">{children}</MotionConfig>
      </LayoutMotionRef.Provider>
    </ReducedMotion.Provider>
  )
}
