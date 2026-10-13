export type Palette =
  'green' | 'blue' | 'purple' | 'red' | 'orange' | 'monochrome'
export type Appearance = 'light' | 'dark' | 'system'
export interface AppearanceSnapshot {
  palette: Palette
  appearance: Appearance
  resolvedAppearance: 'light' | 'dark'
}
export interface AppearanceController {
  getSnapshot(): AppearanceSnapshot
  subscribe(listener: () => void): () => void
  start(): void
  stop(): void
  setPalette(value: Palette): void
  setAppearance(value: Appearance): void
}

export function createAppearanceController(
  options: {
    root?: HTMLElement
    matchMedia?: (query: string) => MediaQueryList
  } = {},
): AppearanceController {
  const root = options.root ?? document.documentElement
  let media: MediaQueryList | undefined
  try {
    const matchMedia = options.matchMedia ?? window.matchMedia?.bind(window)
    media = matchMedia?.('(prefers-color-scheme: dark)')
  } catch {
    // Preference detection can be unavailable in embedded browsers.
  }
  let snapshot: AppearanceSnapshot = {
    palette: 'monochrome',
    appearance: 'system',
    resolvedAppearance: media?.matches ? 'dark' : 'light',
  }
  let started = false
  const listeners = new Set<() => void>()
  function apply() {
    root.dataset.palette = snapshot.palette
    root.dataset.appearance = snapshot.appearance
    root.dataset.resolvedAppearance = snapshot.resolvedAppearance
  }
  function update(palette: Palette, appearance: Appearance) {
    const resolvedAppearance =
      appearance === 'system' ? (media?.matches ? 'dark' : 'light') : appearance
    if (
      palette === snapshot.palette &&
      appearance === snapshot.appearance &&
      resolvedAppearance === snapshot.resolvedAppearance
    ) {
      return
    }
    snapshot = { palette, appearance, resolvedAppearance }
    if (started) apply()
    for (const listener of listeners) listener()
  }
  function preferenceChanged() {
    update(snapshot.palette, snapshot.appearance)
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
      media?.addEventListener('change', preferenceChanged)
    },
    stop() {
      if (!started) return
      started = false
      media?.removeEventListener('change', preferenceChanged)
    },
    setPalette: (palette) => update(palette, snapshot.appearance),
    setAppearance: (appearance) => update(snapshot.palette, appearance),
  }
}
