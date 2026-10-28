import { defineConfig } from 'vitest/config'

export default defineConfig({
  resolve: {
    alias: {
      'virtual:pwa-register': decodeURIComponent(
        new URL('../tests/frontend/pwaRegisterBoundary.ts', import.meta.url)
          .pathname,
      ),
    },
    // Test files live in ../tests/frontend, outside this package, so bare
    // imports from DOM tests resolve from here instead.
    dedupe: [
      'react',
      'react-dom',
      '@testing-library/react',
      '@testing-library/user-event',
    ],
  },
  test: {
    dir: '../tests/frontend',
    environment: 'node',
    globals: true,
  },
})
