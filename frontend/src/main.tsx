import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { registerSW } from 'virtual:pwa-register'
import App from './app/App'
import { createAppearanceController } from './appearance/controller'
import MotionPreferences from './appearance/MotionPreferences'
import { startAppRuntime } from './telegram/startup'
import './index.css'
import './appearance/palettes.css'

const appearance = createAppearanceController()
appearance.start()

const root = createRoot(document.getElementById('root')!)

if (
  import.meta.env.DEV &&
  new URLSearchParams(location.search).has('cards-preview')
) {
  // Dev-only visual review page; the production build drops this branch.
  void import('./cards/CardsPreview').then(({ default: CardsPreview }) =>
    root.render(
      <StrictMode>
        <MotionPreferences controller={appearance}>
          <CardsPreview />
        </MotionPreferences>
      </StrictMode>,
    ),
  )
} else if (
  import.meta.env.DEV &&
  new URLSearchParams(location.search).has('hand-preview')
) {
  // Dev-only visual review page; the production build drops this branch.
  void import('./hand/HandPreview').then(({ default: HandPreview }) =>
    root.render(
      <StrictMode>
        <MotionPreferences controller={appearance}>
          <HandPreview />
        </MotionPreferences>
      </StrictMode>,
    ),
  )
} else if (
  import.meta.env.DEV &&
  new URLSearchParams(location.search).has('table-preview')
) {
  // Dev-only visual review page; the production build drops this branch.
  void import('./table/TablePreview').then(({ default: TablePreview }) =>
    root.render(
      <StrictMode>
        <MotionPreferences controller={appearance}>
          <TablePreview />
        </MotionPreferences>
      </StrictMode>,
    ),
  )
} else {
  startAppRuntime({
    isProd: import.meta.env.PROD,
    registerSW,
    render: ({ updates, telegram }) =>
      root.render(
        <StrictMode>
          <App updates={updates} appearance={appearance} telegram={telegram} />
        </StrictMode>,
      ),
  })
}
