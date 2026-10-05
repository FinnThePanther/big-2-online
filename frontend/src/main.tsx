import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './app/App'
import './index.css'

const root = createRoot(document.getElementById('root')!)

if (
  import.meta.env.DEV &&
  new URLSearchParams(location.search).has('cards-preview')
) {
  // Dev-only visual review page; the production build drops this branch.
  void import('./cards/CardsPreview').then(({ default: CardsPreview }) =>
    root.render(
      <StrictMode>
        <CardsPreview />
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
        <HandPreview />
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
        <TablePreview />
      </StrictMode>,
    ),
  )
} else {
  root.render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
}
