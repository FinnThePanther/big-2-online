import { useState } from 'react'
import type { HandSortMode } from './model'

const storageKey = 'big2.hand-sort.v1'

function localStore(): Storage | undefined {
  try {
    return window.localStorage
  } catch {
    // Storage itself can be unavailable (opaque origins, embedded browsers).
    return undefined
  }
}

// Anything but a stored 'rank'/'suit' falls back to the default: absent,
// malformed, or corrupt records all degrade to 'rank'.
export function readHandSortMode(storage: Storage | undefined): HandSortMode {
  try {
    const value = storage?.getItem(storageKey)
    return value === 'rank' || value === 'suit' ? value : 'rank'
  } catch {
    return 'rank'
  }
}

// The player's preferred hand ordering. Local view state only — never part
// of the authoritative game. A write failure leaves the live choice usable.
export function useHandSortMode(): readonly [
  HandSortMode,
  (mode: HandSortMode) => void,
] {
  const [mode, setMode] = useState<HandSortMode>(() =>
    readHandSortMode(localStore()),
  )
  function choose(next: HandSortMode) {
    setMode(next)
    try {
      localStore()?.setItem(storageKey, next)
    } catch {
      // Live choices remain usable even when persistence is blocked or full.
    }
  }
  return [mode, choose]
}
