import {
  cardKey,
  reconcileSelection,
  selectedCards,
  sortHand,
  toggleSelection,
  type HandSelection,
} from "../../frontend/src/hand/model";
import type { Card, Rank, Suit } from "../../frontend/src/protocol/types";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

// Wire values from docs/protocol.md "Numeric enum mappings": rank 1 = 3 ...
// 12 = Ace, 13 = 2; suit 1 = diamonds, 2 = clubs, 3 = hearts, 4 = spades.
// Hand-checked from docs/rules.md "Card order", lowest card first. The deal
// order below is deliberately shuffled, mixes same-rank cards of different
// suits (3, Queen, 2), and includes both an Ace and a 2.
const dealt: Card[] = [
  c(13, 4), // 2 of spades
  c(10, 3), // Queen of hearts
  c(1, 4), // 3 of spades
  c(12, 1), // Ace of diamonds
  c(6, 1), // 8 of diamonds
  c(11, 2), // King of clubs
  c(1, 1), // 3 of diamonds
  c(8, 4), // 10 of spades
  c(13, 1), // 2 of diamonds
  c(3, 2), // 5 of clubs
  c(10, 1), // Queen of diamonds
  c(9, 2), // Jack of clubs
  c(5, 3), // 7 of hearts
];
const sorted: Card[] = [
  c(1, 1), // 3 of diamonds
  c(1, 4), // 3 of spades
  c(3, 2), // 5 of clubs
  c(5, 3), // 7 of hearts
  c(6, 1), // 8 of diamonds
  c(8, 4), // 10 of spades
  c(9, 2), // Jack of clubs
  c(10, 1), // Queen of diamonds
  c(10, 3), // Queen of hearts
  c(11, 2), // King of clubs
  c(12, 1), // Ace of diamonds
  c(13, 1), // 2 of diamonds
  c(13, 4), // 2 of spades
];

const empty = (gameId: string): HandSelection => ({
  gameId,
  keys: new Set(),
});
const keysOf = (selection: HandSelection) => [...selection.keys].sort();

describe("sortHand", () => {
  it("orders by rank then suit, low to high, without mutating its input", () => {
    const input = [...dealt];

    const result = sortHand(input);

    expect(result).toEqual(sorted);
    expect(result).not.toBe(input);
    expect(input).toEqual(dealt);
  });
});

describe("toggleSelection", () => {
  it("adds then removes a card key without mutating, and restarts for a new game", () => {
    const start = empty("g1");

    const on = toggleSelection(start, "g1", c(10, 3));
    expect(cardKey(c(10, 3))).toBe("10-3");
    expect(on.gameId).toBe("g1");
    expect(keysOf(on)).toEqual(["10-3"]);
    expect(keysOf(start)).toEqual([]);

    const off = toggleSelection(on, "g1", c(10, 3));
    expect(keysOf(off)).toEqual([]);
    expect(keysOf(on)).toEqual(["10-3"]);

    const otherGame = toggleSelection(on, "g2", c(1, 1));
    expect(otherGame.gameId).toBe("g2");
    expect(keysOf(otherGame)).toEqual(["1-1"]);
  });
});

describe("selectedCards", () => {
  it("returns hand sort order whatever the toggle order, ignoring keys not in the hand", () => {
    const pick = [c(13, 1), c(1, 4), c(11, 2), c(10, 3)];
    const absent = c(7, 2);
    const build = (order: Card[]) =>
      order.reduce((s, card) => toggleSelection(s, "g1", card), empty("g1"));
    const expected = [c(1, 4), c(10, 3), c(11, 2), c(13, 1)];

    const forward = selectedCards(build([...pick, absent]), dealt);
    const backward = selectedCards(
      build([absent, ...[...pick].reverse()]),
      dealt,
    );

    expect(forward).toEqual(expected);
    expect(backward).toEqual(forward);
  });
});

describe("reconcileSelection", () => {
  const selection: HandSelection = {
    gameId: "g1",
    keys: new Set(["10-3", "1-1", "13-4"]),
  };
  const same = (cards: Card[]) => cards.map((card) => ({ ...card }));

  it.each<{
    name: string;
    gameId: string;
    hand: Card[];
    keys: string[];
    unchanged: boolean;
  }>([
    {
      name: "a new array of equal cards in a different order keeps the same object",
      gameId: "g1",
      hand: same([c(13, 4), c(1, 1), c(10, 3)]).reverse(),
      keys: ["1-1", "10-3", "13-4"],
      unchanged: true,
    },
    {
      name: "unselected cards joining the hand change nothing",
      gameId: "g1",
      hand: same([c(13, 4), c(1, 1), c(10, 3), c(5, 2), c(7, 3)]),
      keys: ["1-1", "10-3", "13-4"],
      unchanged: true,
    },
    {
      name: "a card leaving the hand is dropped, the others kept",
      gameId: "g1",
      hand: same([c(13, 4), c(1, 1), c(5, 2)]),
      keys: ["1-1", "13-4"],
      unchanged: false,
    },
    {
      name: "a game id change empties the selection even if the cards remain",
      gameId: "g2",
      hand: same([c(13, 4), c(1, 1), c(10, 3)]),
      keys: [],
      unchanged: false,
    },
  ])("$name", ({ gameId, hand, keys, unchanged }) => {
    const result = reconcileSelection(selection, gameId, hand);

    expect(result.gameId).toBe(gameId);
    expect(keysOf(result)).toEqual(keys);
    if (unchanged) {
      expect(result).toBe(selection);
    } else {
      expect(result).not.toBe(selection);
    }
    // The input is never mutated.
    expect(keysOf(selection)).toEqual(["1-1", "10-3", "13-4"]);
  });
});
