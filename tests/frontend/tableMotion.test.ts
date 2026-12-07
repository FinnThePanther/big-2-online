import type {
  Card,
  GameState,
  Rank,
  Suit,
} from "../../frontend/src/protocol/types";
import {
  planTransition,
  type TableTransition,
} from "../../frontend/src/table/motion";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });
const single = (card: Card) => ({ type: 1 as const, cards: [card] });
const pair = (a: Card, b: Card) => ({ type: 2 as const, cards: [a, b] });
const emptyPlay = { type: 0 as const, cards: [] };

// Local seat 1. The turn passes 1, 2, 3, 0, so a play by seat N hands the turn
// to seat N + 1. Each case overrides only what differs.
const base: GameState = {
  game_id: "11111111-1111-4111-8111-111111111111",
  game_revision: 5,
  seat: 1,
  hand: [c(1, 1), c(10, 3), c(13, 4)],
  hand_counts: [10, 3, 9, 8],
  rules: { allow_triplets: false },
  turn: 1,
  current_play: emptyPlay,
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
  placements: [],
};
const state = (overrides: Partial<GameState>): GameState => ({
  ...base,
  ...overrides,
});

// A legal local play on an empty trick, one revision after `base`. The snap
// cases reuse it so that only the revision or game id decides the outcome.
const localPlay: Partial<GameState> = {
  game_revision: 6,
  hand: [c(1, 1), c(13, 4)],
  hand_counts: [10, 2, 9, 8],
  turn: 2,
  current_play: single(c(10, 3)),
  last_player: 1,
};

interface Case {
  name: string;
  prev: GameState | null;
  next: GameState;
  expected: TableTransition;
}

const cases: Case[] = [
  {
    name: "deals on a fresh mount at revision 1",
    prev: null,
    next: state({ game_revision: 1 }),
    expected: { kind: "deal" },
  },
  {
    name: "snaps on a fresh mount at a later revision",
    prev: null,
    next: state({}),
    expected: { kind: "snap" },
  },
  {
    name: "snaps for a different game id",
    prev: state({}),
    next: state({
      ...localPlay,
      game_id: "22222222-2222-4222-8222-222222222222",
    }),
    expected: { kind: "snap" },
  },
  {
    // A rematch is a new game on the same table; it deals like a fresh mount.
    name: "deals for a different game id at revision 1",
    prev: state({ complete: true, turn: -1, winner: 1 }),
    next: state({
      game_id: "22222222-2222-4222-8222-222222222222",
      game_revision: 1,
    }),
    expected: { kind: "deal" },
  },
  {
    name: "snaps for a different game id at revision 2",
    prev: state({}),
    next: state({
      game_id: "22222222-2222-4222-8222-222222222222",
      game_revision: 2,
    }),
    expected: { kind: "snap" },
  },
  {
    name: "snaps on an unchanged revision",
    prev: state({}),
    next: state({ ...localPlay, game_revision: 5 }),
    expected: { kind: "snap" },
  },
  {
    name: "snaps on a revision jump of two",
    prev: state({}),
    next: state({ ...localPlay, game_revision: 7 }),
    expected: { kind: "snap" },
  },
  {
    name: "snaps on a lower revision",
    prev: state({}),
    next: state({ ...localPlay, game_revision: 4 }),
    expected: { kind: "snap" },
  },
  {
    name: "plays the local seat onto an empty trick",
    prev: state({}),
    next: state(localPlay),
    expected: { kind: "play", seat: 1, replaced: false, turn: 2 },
  },
  {
    name: "plays opponent seat 2 over an existing trick",
    prev: state({
      turn: 2,
      current_play: single(c(5, 2)),
      last_player: 1,
    }),
    next: state({
      game_revision: 6,
      hand_counts: [10, 3, 8, 8],
      turn: 3,
      current_play: single(c(9, 1)),
      last_player: 2,
    }),
    expected: { kind: "play", seat: 2, replaced: true, turn: 3 },
  },
  {
    name: "plays opponent seat 3 onto an empty trick",
    prev: state({ turn: 3 }),
    next: state({
      game_revision: 6,
      hand_counts: [10, 3, 9, 6],
      turn: 0,
      current_play: pair(c(6, 1), c(6, 2)),
      last_player: 3,
    }),
    expected: { kind: "play", seat: 3, replaced: false, turn: 0 },
  },
  {
    name: "plays opponent seat 0 onto an empty trick",
    prev: state({ turn: 0 }),
    next: state({
      game_revision: 6,
      hand_counts: [9, 3, 9, 8],
      turn: 1,
      current_play: single(c(4, 3)),
      last_player: 0,
    }),
    expected: { kind: "play", seat: 0, replaced: false, turn: 1 },
  },
  {
    name: "reports no next turn for a winning play",
    prev: state({
      hand_counts: [10, 3, 9, 1],
      turn: 3,
      current_play: single(c(5, 2)),
      last_player: 2,
    }),
    next: state({
      game_revision: 6,
      hand_counts: [10, 3, 9, 0],
      turn: -1,
      current_play: single(c(2, 4)),
      last_player: 3,
      complete: true,
      winner: 3,
    }),
    expected: { kind: "play", seat: 3, replaced: true, turn: -1 },
  },
  {
    name: "passes at the acting seat",
    prev: state({
      turn: 2,
      current_play: single(c(5, 2)),
      last_player: 1,
    }),
    next: state({
      game_revision: 6,
      turn: 3,
      current_play: single(c(5, 2)),
      last_player: 1,
      passed: [false, false, true, false],
      pass_count: 1,
    }),
    expected: { kind: "pass", seat: 2, turn: 3 },
  },
  {
    // Passes persist while the trick continues, so seat 2 passes a second time.
    name: "passes at a seat that already passed earlier in the trick",
    prev: state({
      turn: 2,
      current_play: single(c(5, 2)),
      last_player: 1,
      passed: [false, false, true, false],
      pass_count: 1,
    }),
    next: state({
      game_revision: 6,
      turn: 3,
      current_play: single(c(5, 2)),
      last_player: 1,
      passed: [false, false, true, false],
      pass_count: 2,
    }),
    expected: { kind: "pass", seat: 2, turn: 3 },
  },
  {
    // Seat 2 led; 3 and 0 passed; the local seat's pass ends the trick.
    name: "resets the trick toward the last player, with the final passer as the actor",
    prev: state({
      turn: 1,
      current_play: single(c(5, 2)),
      last_player: 2,
      passed: [true, false, false, true],
      pass_count: 2,
    }),
    next: state({
      game_revision: 6,
      turn: 2,
      current_play: emptyPlay,
      last_player: 2,
    }),
    expected: { kind: "reset", seat: 1, winner: 2, turn: 2 },
  },
  {
    // Seat 2 finished earlier; seat 0 passed; seat 3 finished on 9D; seat 1
    // beats it and still holds cards, resetting the trick immediately to seat 1.
    name: "resets toward the actor when a play triggers an immediate trick reset",
    prev: state({
      hand_counts: [5, 4, 0, 0],
      turn: 1,
      current_play: single(c(7, 1)),
      last_player: 3,
      passed: [true, false, false, false],
      pass_count: 1,
      placements: [2, 3],
    }),
    next: state({
      game_revision: 6,
      hand_counts: [5, 3, 0, 0],
      turn: 1,
      current_play: emptyPlay,
      last_player: 1,
      placements: [2, 3],
    }),
    expected: { kind: "reset", seat: 1, winner: 1, turn: 1 },
  },
  {
    name: "snaps when the trick changed but the actor's hand count did not",
    prev: state({ turn: 2 }),
    next: state({
      game_revision: 6,
      turn: 3,
      current_play: single(c(9, 1)),
      last_player: 2,
    }),
    expected: { kind: "snap" },
  },
];

describe("planTransition", () => {
  it.each(cases)("$name", ({ prev, next, expected }) => {
    expect(planTransition(prev, next)).toEqual(expected);
  });
});
