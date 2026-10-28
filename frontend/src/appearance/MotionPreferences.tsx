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
  const pendingSettlements = useRef(new Set<() => void>())
  const registerLayout = useCallback<RefCallback<HTMLElement>>((element) => {
    if (!element) return
    layoutElements.current.add(element)
    return () => {
      layoutElements.current.delete(element)
    }
  }, [])
  useLayoutEffect(() => {
    const pending = pendingSettlements.current
    return () => {
      for (const settle of pending) cancelFrame(settle)
      pending.clear()
    }
  }, [])
  useLayoutEffect(() => {
    if (!reduce) return
    const targets = Array.from(layoutElements.current, (element) => {
      const projection = visualElementStore.get(element)?.projection
      projection?.finishAnimation()
      const target = projection?.targetDelta
      return () => {
        if (
          layoutElements.current.has(element) &&
          projection?.targetDelta === target
        ) {
          projection?.finishAnimation()
        }
      }
    })
    const settle = () => {
      pendingSettlements.current.delete(settle)
      for (const finish of targets) finish()
    }
    // Durations only affect new layouts. Finish active and next-frame queued
    // projections even after a rapid reversal, but leave new Allow layouts alone.
    pendingSettlements.current.add(settle)
    frame.preRender(settle)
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
