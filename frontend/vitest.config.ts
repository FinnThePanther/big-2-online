import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    dir: '../tests/frontend',
    environment: 'node',
    globals: true,
  },
})
