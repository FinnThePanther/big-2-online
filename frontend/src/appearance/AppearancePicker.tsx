import { useId, useRef, useState, useSyncExternalStore } from 'react'
import type {
  Appearance,
  AppearanceController,
  MotionPreference,
  Palette,
} from './controller'
import type { TelegramAdapter } from '../telegram/adapter'
import { useTelegramBackButton } from '../telegram/backButton'

export default function AppearancePicker({
  controller,
  telegram,
}: {
  controller: AppearanceController
  telegram?: TelegramAdapter
}) {
  const snapshot = useSyncExternalStore(
    controller.subscribe,
    controller.getSnapshot,
  )
  const dialog = useRef<HTMLDialogElement>(null)
  const opener = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const titleId = useId()
  const motionHelpId = useId()
  useTelegramBackButton(telegram, open, () => dialog.current?.close())
  return (
    <>
      <button
        ref={opener}
        type="button"
        className="secondary header-appearance"
        aria-haspopup="dialog"
        onClick={() => {
          const element = dialog.current
          if (!element) {
            return
          }
          if (!element.open) {
            element.showModal()
          }
          setOpen(true)
        }}
      >
        Settings
      </button>
      <dialog
        ref={dialog}
        className="appearance-dialog"
        aria-labelledby={titleId}
        onClose={() => {
          setOpen(false)
          opener.current?.focus()
        }}
      >
        <h2 id={titleId}>Settings</h2>
        <label className="field">
          Palette
          <select
            value={snapshot.palette}
            onChange={(event) =>
              controller.setPalette(event.target.value as Palette)
            }
          >
            <option value="green">Green</option>
            <option value="blue">Blue</option>
            <option value="purple">Purple</option>
            <option value="red">Red</option>
            <option value="orange">Orange</option>
            <option value="monochrome">Monochrome</option>
          </select>
        </label>
        <label className="field">
          Appearance
          <select
            value={snapshot.appearance}
            onChange={(event) =>
              controller.setAppearance(event.target.value as Appearance)
            }
          >
            <option value="light">Light</option>
            <option value="dark">Dark</option>
            <option value="system">System</option>
          </select>
        </label>
        <label className="field">
          Reduced motion
          <select
            aria-describedby={motionHelpId}
            value={snapshot.motion}
            onChange={(event) =>
              controller.setMotion(event.target.value as MotionPreference)
            }
          >
            <option value="system">System</option>
            <option value="reduce">Reduce</option>
            <option value="allow">Allow</option>
          </select>
        </label>
        <p id={motionHelpId}>
          System follows your device. Reduce limits movement; Allow overrides
          device reduction.
        </p>
        <button type="button" onClick={() => dialog.current?.close()}>
          Close
        </button>
      </dialog>
    </>
  )
}
