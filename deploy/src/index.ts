import { Container, getContainer } from '@cloudflare/containers'

interface Env {
  ASSETS: Fetcher
  BACKEND: DurableObjectNamespace<Backend>
  WS_ALLOWED_ORIGINS: string
}

export class Backend extends Container<Env> {
  defaultPort = 8080
  sleepAfter = '150m'
  envVars = { WS_ALLOWED_ORIGINS: this.env.WS_ALLOWED_ORIGINS }
}

export default {
  async fetch(request, env): Promise<Response> {
    const url = new URL(request.url)
    if (url.pathname.startsWith('/api/')) {
      url.pathname = url.pathname.slice('/api'.length)
      const forwarded = new Request(url, request)
      // The Container class treats this header as a port override; clients must not choose it.
      forwarded.headers.delete('cf-container-target-port')
      return getContainer(env.BACKEND, 'singleton').fetch(forwarded)
    }
    return env.ASSETS.fetch(request)
  },
} satisfies ExportedHandler<Env>
