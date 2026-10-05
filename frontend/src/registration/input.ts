const MaxDisplayNameCodePoints = 32
const ControlCharacter = /\p{Cc}/u

// Returns the trimmed name when it has 1-32 code points and no control
// characters, otherwise null. The server stays authoritative.
export function normalizeDisplayName(raw: string): string | null {
  const name = raw.trim()
  const length = [...name].length
  if (
    length < 1 ||
    length > MaxDisplayNameCodePoints ||
    ControlCharacter.test(name)
  ) {
    return null
  }
  return name
}

export function normalizeRoomCode(raw: string): string {
  return raw.trim().toUpperCase()
}
