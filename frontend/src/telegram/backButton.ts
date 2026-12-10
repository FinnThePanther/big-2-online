import { useEffect, useRef } from 'react'
import type { TelegramAdapter } from './adapter'

interface BackButtonEntry {
  onBack: () => void
}

interface BackButtonStack {
  entries: BackButtonEntry[]
  dispatch: () => void
}

// Each TelegramAdapter instance owns an isolated LIFO stack so independent
// overlays (such as Settings over an active in-game Leave prompt) share one
// BackButton without module-global leaks across tests.
const stacks = new WeakMap<TelegramAdapter, BackButtonStack>()

function getStack(adapter: TelegramAdapter): BackButtonStack {
  let stack = stacks.get(adapter)
  if (stack === undefined) {
    const created: BackButtonStack = {
      entries: [],
      dispatch: () => {
        const top = created.entries[created.entries.length - 1]
        top?.onBack()
      },
    }
    stacks.set(adapter, created)
    stack = created
  }
  return stack
}

export function registerTelegramBackButton(
  adapter: TelegramAdapter | undefined,
  onBack: () => void,
): () => void {
  if (!adapter || !adapter.isTelegram()) {
    return () => {}
  }
  const stack = getStack(adapter)
  const entry: BackButtonEntry = { onBack }
  const wasEmpty = stack.entries.length === 0
  stack.entries.push(entry)
  if (wasEmpty) {
    adapter.onBackButtonClick(stack.dispatch)
    adapter.showBackButton()
  }
  let removed = false
  return () => {
    if (removed) {
      return
    }
    removed = true
    const index = stack.entries.indexOf(entry)
    if (index === -1) {
      return
    }
    stack.entries.splice(index, 1)
    if (stack.entries.length === 0) {
      adapter.offBackButtonClick(stack.dispatch)
      adapter.hideBackButton()
    }
  }
}

export function useTelegramBackButton(
  adapter: TelegramAdapter | undefined,
  active: boolean,
  onBack: () => void,
): void {
  const onBackRef = useRef(onBack)
  onBackRef.current = onBack

  useEffect(() => {
    if (!active || !adapter) {
      return
    }
    return registerTelegramBackButton(adapter, () => onBackRef.current())
  }, [adapter, active])
}
