import {
  seatLabel,
  tableModel,
  type OpponentSeat,
} from "../../frontend/src/table/model";
import type {
  Card,
  GameState,
  Member,
  Rank,
  Suit,
} from "../../frontend/src/protocol/types";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: true,
  connected: true,
}));
const withConnected = (connected: readonly boolean[]): Member[] =>
  members.map((member, seat) => ({ ...member, connected: connected[seat] }));

const emptyPlay = { type: 0 as const, cards: [] };
const pairOfEights = {
  type: 2 as const,
  cards: [c(6, 1), c(6, 2)],
};

const game = (seat: number, overrides: Partial<GameState> = {}): GameState => ({
  game_id: "11111111-1111-4111-8111-111111111111",
  game_revision: 4,
  seat,
  hand: [c(1, 1)],
  // Distinct per seat so a wrong seat shows up as a wrong count.
  hand_counts: [13, 7, 1, 0],
  rules: { allow_triplets: false },
  turn: 0,
  current_play: emptyPlay,
  last_player: -1,
  opening: false,
  passed: [false, false, false, false],
  pass_count: 0,
  complete: false,
  winner: -1,
  ...overrides,
});

// Hand-checked from AC6: rel 1 is right, rel 2 is top, rel 3 is left.
const rotations = [
  { local: 0, seats: [1, 2, 3] },
  { local: 1, seats: [2, 3, 0] },
  { local: 2, seats: [3, 0, 1] },
  { local: 3, seats: [0, 1, 2] },
];

describe("tableModel opponents", () => {
  it.each(rotations)(
    "places seats $seats right, top, left for local seat $local with their names and counts",
    ({ local, seats }) => {
      const model = tableModel(game(local), members);

      expect(model.opponents.map((o) => o.position)).toEqual([
        "right",
        "top",
        "left",
      ]);
      expect(model.opponents.map((o) => o.seat)).toEqual(seats);
      expect(model.opponents.map((o) => o.name)).toEqual(
        seats.map((seat) => members[seat].display_name),
      );
      expect(model.opponents.map((o) => o.count)).toEqual(
        seats.map((seat) => [13, 7, 1, 0][seat]),
      );
    },
  );

  // Seat 2 has the turn; seat 1 is passed and offline; seat 3 is passed.
  it.each(rotations)(
    "derives turn, passed and offline per seat for local seat $local",
    ({ local, seats }) => {
      const model = tableModel(
        game(local, { turn: 2, passed: [false, true, false, true] }),
        withConnected([true, false, true, true]),
      );

      const bySeat = new Map(model.opponents.map((o) => [o.seat, o]));
      const state = (seat: number) => {
        const { active, passed, offline } = bySeat.get(seat)!;
        return { active, passed, offline };
      };
      const expected = new Map([
        [0, { active: false, passed: false, offline: false }],
        [1, { active: false, passed: true, offline: true }],
        [2, { active: true, passed: false, offline: false }],
        [3, { active: false, passed: true, offline: false }],
      ]);
      for (const seat of seats) expect(state(seat)).toEqual(expected.get(seat));
      expect(model.self).toEqual({
        active: local === 2,
        passed: local === 1 || local === 3,
      });
    },
  );

  it.each(rotations)(
    "marks nobody active when the game is complete (turn -1), local seat $local",
    ({ local }) => {
      const model = tableModel(
        game(local, { turn: -1, complete: true }),
        members,
      );

      expect(model.opponents.some((o) => o.active)).toBe(false);
      expect(model.self.active).toBe(false);
    },
  );
});

describe("tableModel caption", () => {
  // Local seat is 1 (Bob). Seat 2 (Cy) is offline in the "offline" rows.
  const connectedAll = members;
  const cyOffline = withConnected([true, true, false, true]);
  const cases = [
    {
      name: "waiting for an offline turn player beats a non-empty trick",
      state: { turn: 2, current_play: pairOfEights, last_player: 3 },
      members: cyOffline,
      caption: "Waiting for Cy to reconnect",
    },
    {
      name: "waiting for an offline turn player beats an empty trick",
      state: { turn: 2 },
      members: cyOffline,
      caption: "Waiting for Cy to reconnect",
    },
    {
      name: "an offline player who is not on turn does not change the caption",
      state: { turn: 0, current_play: pairOfEights, last_player: 3 },
      members: cyOffline,
      caption: "Dee played",
    },
    {
      name: "names the opponent who made the trick",
      state: { turn: 0, current_play: pairOfEights, last_player: 3 },
      members: connectedAll,
      caption: "Dee played",
    },
    {
      name: "says You played when the local seat made the trick",
      state: { turn: 2, current_play: pairOfEights, last_player: 1 },
      members: connectedAll,
      caption: "You played",
    },
    {
      name: "shows the final play of a completed game",
      state: {
        turn: -1,
        complete: true,
        current_play: pairOfEights,
        last_player: 3,
      },
      members: connectedAll,
      caption: "Dee played",
    },
    {
      name: "names the opponent to lead an empty trick",
      state: { turn: 2 },
      members: connectedAll,
      caption: "Cy to lead",
    },
    {
      name: "says Your lead when the local seat leads an empty trick",
      state: { turn: 1 },
      members: connectedAll,
      caption: "Your lead",
    },
    {
      name: "is empty for an empty trick with no turn",
      state: { turn: -1 },
      members: connectedAll,
      caption: "",
    },
  ];

  it.each(cases)("$name", ({ state, members: roomMembers, caption }) => {
    expect(tableModel(game(1, state), roomMembers).caption).toBe(caption);
  });
});

describe("seatLabel", () => {
  const seat = (overrides: Partial<OpponentSeat>): OpponentSeat => ({
    seat: 1,
    position: "top",
    name: "Bob",
    count: 7,
    active: false,
    passed: false,
    offline: false,
    ...overrides,
  });

  it.each([
    {
      name: "uses the singular for one card",
      seat: seat({ name: "Ann", count: 1 }),
      label: "Ann, 1 card",
    },
    {
      name: "uses the plural for zero cards",
      seat: seat({ name: "Cy", count: 0 }),
      label: "Cy, 0 cards",
    },
    {
      name: "omits the turn part when it is not their turn",
      seat: seat({ passed: true, offline: true }),
      label: "Bob, 7 cards, passed, offline",
    },
    {
      name: "orders turn, passed, offline after the count",
      seat: seat({ active: true, passed: true, offline: true }),
      label: "Bob, 7 cards, their turn, passed, offline",
    },
  ])("$name", ({ seat: input, label }) => {
    expect(seatLabel(input)).toBe(label);
  });
});
