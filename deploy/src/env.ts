export interface ContainerEnvInput {
  WS_ALLOWED_ORIGINS: string
  TELEGRAM_BOT_TOKEN?: string
  TELEGRAM_BOT_USERNAME?: string
  TELEGRAM_APP_SHORT_NAME?: string
  TELEGRAM_WEBHOOK_SECRET?: string
}

const optionalTelegramEnvKeys = [
  'TELEGRAM_BOT_TOKEN',
  'TELEGRAM_BOT_USERNAME',
  'TELEGRAM_APP_SHORT_NAME',
  'TELEGRAM_WEBHOOK_SECRET',
] as const

export function buildContainerEnv(
  env: ContainerEnvInput,
): Record<string, string> {
  const vars: Record<string, string> = {
    WS_ALLOWED_ORIGINS: env.WS_ALLOWED_ORIGINS,
  }
  for (const key of optionalTelegramEnvKeys) {
    const value = env[key]
    if (value !== undefined && value !== '') {
      vars[key] = value
    }
  }
  return vars
}
