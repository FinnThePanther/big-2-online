import type { Card, Rank, Suit } from '../protocol/types'

// Vite gives each SVG a hashed URL. Keys look like '../assets/cards/QH.svg'.
// ?no-inline keeps the small back a real file, so it is hashed and precached.
const urls = import.meta.glob<string>('../assets/cards/*.svg', {
  eager: true,
  query: '?no-inline',
  import: 'default',
})

function assetUrl(stem: string): string {
  return urls[`../assets/cards/${stem}.svg`]
}

// Wire values follow docs/protocol.md. The asset stem is the generator's
// <rank><suit> name, where T is 10. Labels and stems are plain lookups.
const rankLabels: Record<Rank, string> = {
  1: '3',
  2: '4',
  3: '5',
  4: '6',
  5: '7',
  6: '8',
  7: '9',
  8: '10',
  9: 'Jack',
  10: 'Queen',
  11: 'King',
  12: 'Ace',
  13: '2',
}
const rankStems: Record<Rank, string> = {
  1: '3',
  2: '4',
  3: '5',
  4: '6',
  5: '7',
  6: '8',
  7: '9',
  8: 'T',
  9: 'J',
  10: 'Q',
  11: 'K',
  12: 'A',
  13: '2',
}
const suitLabels: Record<Suit, string> = {
  1: 'diamonds',
  2: 'clubs',
  3: 'hearts',
  4: 'spades',
}
const suitStems: Record<Suit, string> = { 1: 'D', 2: 'C', 3: 'H', 4: 'S' }

export const faceDownLabel = 'Face-down card'

export function cardLabel(card: Card): string {
  return `${rankLabels[card.rank]} of ${suitLabels[card.suit]}`
}

export function cardFaceUrl(card: Card): string {
  return assetUrl(`${rankStems[card.rank]}${suitStems[card.suit]}`)
}

export const cardBackUrl = assetUrl('1B')

let preloaded: Promise<void> | undefined

// Fetches and decodes every card image so cards appear instantly later.
// Never rejects: a failed image only means that card loads on first use.
export function preloadCardImages(): Promise<void> {
  preloaded ??= (async () => {
    if (typeof Image === 'undefined') {
      return
    }
    await Promise.allSettled(
      Object.values(urls).map(async (url) => {
        const image = new Image()
        image.src = url
        await image.decode()
      }),
    )
  })()
  return preloaded
}
