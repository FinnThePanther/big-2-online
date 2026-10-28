export type Palette =
  'green' | 'blue' | 'purple' | 'red' | 'orange' | 'monochrome'
export type Appearance = 'light' | 'dark' | 'system'
export type MotionPreference = 'system' | 'reduce' | 'allow'
interface Preferences {
  palette: Palette
  appearance: Appearance
  motion: MotionPreference
}
export interface AppearanceSnapshot extends Preferences {
  resolvedAppearance: 'light' | 'dark'
  resolvedMotion: 'reduce' | 'allow'
}
export interface AppearanceController {
  getSnapshot(): AppearanceSnapshot
  subscribe(listener: () => void): () => void
  start(): void
  stop(): void
  setPalette(value: Palette): void
  setAppearance(value: Appearance): void
  setMotion(value: MotionPreference): void
}

const preferencesKey = 'big2.preferences.v1'
const defaults: Preferences = {
  palette: 'monochrome',
  appearance: 'system',
  motion: 'system',
}

function decode(raw: string | null): Preferences {
  const value: unknown = raw === null ? null : JSON.parse(raw)
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return defaults
  }
  const { version, palette, appearance, motion } = value as Record<
    string,
    unknown
  >
  if (
    version !== 1 ||
    !['green', 'blue', 'purple', 'red', 'orange', 'monochrome'].includes(
      palette as string,
    ) ||
    !['light', 'dark', 'system'].includes(appearance as string) ||
    !['system', 'reduce', 'allow'].includes(motion as string)
  ) {
    return defaults
  }
  return {
    palette: palette as Palette,
    appearance: appearance as Appearance,
    motion: motion as MotionPreference,
  }
}

export function createAppearanceController(
  options: {
    root?: HTMLElement
    matchMedia?: (query: string) => MediaQueryList
  } = {},
): AppearanceController {
  const root = options.root ?? document.documentElement
  function query(value: string): MediaQueryList | undefined {
    try {
      const matchMedia = options.matchMedia ?? window.matchMedia?.bind(window)
      return matchMedia?.(value)
    } catch {
      // Preference detection can be unavailable in embedded browsers.
    }
  }
  const color = query('(prefers-color-scheme: dark)')
  const motion = query('(prefers-reduced-motion: reduce)')
  let storage: Storage | undefined
  let preferences = defaults
  try {
    storage = window.localStorage
    preferences = decode(storage.getItem(preferencesKey))
  } catch {
    // Denied storage and malformed records both use the complete defaults.
  }
  function resolve(value: Preferences): AppearanceSnapshot {
    return {
      ...value,
      resolvedAppearance:
        value.appearance === 'system'
          ? color?.matches
            ? 'dark'
            : 'light'
          : value.appearance,
      resolvedMotion:
        value.motion === 'system'
          ? motion?.matches
            ? 'reduce'
            : 'allow'
          : value.motion,
    }
  }
  let snapshot = resolve(preferences)
  let started = false
  const listeners = new Set<() => void>()
  function apply() {
    root.dataset.palette = snapshot.palette
    root.dataset.appearance = snapshot.appearance
    root.dataset.resolvedAppearance = snapshot.resolvedAppearance
    root.dataset.motion = snapshot.motion
    root.dataset.resolvedMotion = snapshot.resolvedMotion
  }
  function update(value: Preferences) {
    const next = resolve(value)
    if (
      next.palette === snapshot.palette &&
      next.appearance === snapshot.appearance &&
      next.motion === snapshot.motion &&
      next.resolvedAppearance === snapshot.resolvedAppearance &&
      next.resolvedMotion === snapshot.resolvedMotion
    ) {
      return
    }
    snapshot = next
    if (started) apply()
    for (const listener of listeners) listener()
  }
  function preferenceChanged() {
    update(snapshot)
  }
  function choose(value: Preferences) {
    update(value)
    try {
      storage?.setItem(
        preferencesKey,
        JSON.stringify({
          version: 1,
          palette: snapshot.palette,
          appearance: snapshot.appearance,
          motion: snapshot.motion,
        }),
      )
    } catch {
      // Live choices remain usable even when persistence is blocked or full.
    }
  }
  return {
    getSnapshot: () => snapshot,
    subscribe(listener) {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    start() {
      if (started) return
      started = true
      preferenceChanged()
      apply()
      color?.addEventListener('change', preferenceChanged)
      motion?.addEventListener('change', preferenceChanged)
    },
    stop() {
      if (!started) return
      started = false
      color?.removeEventListener('change', preferenceChanged)
      motion?.removeEventListener('change', preferenceChanged)
    },
    setPalette: (palette) => choose({ ...snapshot, palette }),
    setAppearance: (appearance) => choose({ ...snapshot, appearance }),
    setMotion: (motion) => choose({ ...snapshot, motion }),
  }
}
