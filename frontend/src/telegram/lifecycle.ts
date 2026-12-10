import { browserLifecycle, type PageLifecycle } from '../net/client'
import type { TelegramAdapter } from './adapter'

// Bridges Telegram activation events alongside browser visibility/online/pageshow
// events into GameClient's PageLifecycle. Returns the base browser lifecycle
// unchanged outside Telegram.
export function createTelegramPageLifecycle(
  telegram: TelegramAdapter,
  base?: PageLifecycle,
): PageLifecycle {
  const browser = base ?? browserLifecycle()
  if (!telegram.isTelegram()) {
    return browser
  }
  let eventSeen = false
  let active = telegram.isActive()
  return {
    visible: () =>
      browser.visible() && (eventSeen ? active : telegram.isActive()),
    subscribe(listener) {
      const stopBrowser = browser.subscribe(listener)
      const stopTelegram = telegram.subscribeActivation({
        onActivated: () => {
          eventSeen = true
          active = true
          listener('activated')
        },
        onDeactivated: () => {
          eventSeen = true
          active = false
        },
      })
      return () => {
        eventSeen = false
        stopTelegram()
        stopBrowser()
      }
    },
  }
}
