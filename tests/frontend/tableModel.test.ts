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
  kind: "human",
  difficulty: null,
  stand_in: false,
}));
const withConnected = (connected: readonly boolean[]): Member[] =>
  members.map((member, seat) => ({ ...member, connected: connected[seat] }));

// Cy is a bot: the server reports bots as never connected.
const withBotCy = (): Member[] =>
  members.map((member, seat) =>
    seat === 2
      ? { ...member, kind: "bot", difficulty: "easy", connected: false }
      : member,
  );

// Cy is a disconnected human whom the server has put on autopilot.
const withStandInCy = (): Member[] =>
  withConnected([true, true, false, true]).map((member, seat) =>
    seat === 2 ? { ...member, stand_in: true } : member,
  );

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
  placements: [],
  ...overrides,
});

// Play runs clockwise: rel 1 is left, rel 2 is top, rel 3 is right.
const rotations = [
  { local: 0, seats: [1, 2, 3] },
  { local: 1, seats: [2, 3, 0] },
  { local: 2, seats: [3, 0, 1] },
  { local: 3, seats: [0, 1, 2] },
];

describe("tableModel opponents", () => {
  it.each(rotations)(
    "places seats $seats left, top, right for local seat $local with their names and counts",
    ({ local, seats }) => {
      const model = tableModel(game(local), members);

      expect(model.opponents.map((o) => o.position)).toEqual([
        "left",
        "top",
        "right",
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

  // Seat 2 has the turn and is a disconnected bot (never offline); seat 1 is a
  // passed, offline human; seat 3 is passed.
  it.each(rotations)(
    "derives turn, passed, offline and bot per seat for local seat $local",
    ({ local, seats }) => {
      const model = tableModel(
        game(local, { turn: 2, passed: [false, true, false, true] }),
        withBotCy().map((member, seat) =>
          seat === 1 ? { ...member, connected: false } : member,
        ),
      );

      const bySeat = new Map(model.opponents.map((o) => [o.seat, o]));
      const state = (seat: number) => {
        const { active, passed, offline, bot } = bySeat.get(seat)!;
        return { active, passed, offline, bot };
      };
      const expected = new Map([
        [0, { active: false, passed: false, offline: false, bot: null }],
        [1, { active: false, passed: true, offline: true, bot: null }],
        [2, { active: true, passed: false, offline: false, bot: "easy" }],
        [3, { active: false, passed: true, offline: false, bot: null }],
      ]);
      for (const seat of seats) expect(state(seat)).toEqual(expected.get(seat));
      expect(model.self).toEqual({
        active: local === 2,
        passed: local === 1 || local === 3,
        ready: false,
        placement: null,
      });
    },
  );

  // Seat 0 is connected, seat 1 is an offline human, seat 2 is a stand-in
  // (offline, but flagged) and seat 3 is a bot. Only seat 2 is a stand-in.
  it.each(rotations)(
    "flags only the stand-in seat, which stays offline, for local seat $local",
    ({ local, seats }) => {
      const roomMembers = withStandInCy().map((member, seat) =>
        seat === 3
          ? { ...member, kind: "bot" as const, difficulty: "easy" as const }
          : member,
      );
      roomMembers[1] = { ...roomMembers[1], connected: false };

      const bySeat = new Map(
        tableModel(game(local), roomMembers).opponents.map((o) => [o.seat, o]),
      );
      const state = (seat: number) => {
        const { standIn, offline } = bySeat.get(seat)!;
        return { standIn, offline };
      };
      const expected = new Map([
        [0, { standIn: false, offline: false }],
        [1, { standIn: false, offline: true }],
        [2, { standIn: true, offline: true }],
        [3, { standIn: false, offline: false }],
      ]);
      for (const seat of seats) expect(state(seat)).toEqual(expected.get(seat));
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
      name: "a disconnected bot on turn gets the normal lead caption, not a reconnect wait",
      state: { turn: 2 },
      members: withBotCy(),
      caption: "Cy to lead",
    },
    {
      name: "a stand-in on turn is named as playing, beating a non-empty trick",
      state: { turn: 2, current_play: pairOfEights, last_player: 3 },
      members: withStandInCy(),
      caption: "Bot playing for Cy",
    },
    {
      name: "a stand-in on turn is named as playing on an empty trick",
      state: { turn: 2 },
      members: withStandInCy(),
      caption: "Bot playing for Cy",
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

describe("tableModel completion and rematch", () => {
  const withReady = (
    ready: readonly boolean[],
    connected = [true, true, true, true],
  ) =>
    members.map((member, seat) => ({
      ...member,
      ready: ready[seat],
      connected: connected[seat],
    }));
  const done = (seat: number, overrides: Partial<GameState> = {}) =>
    game(seat, { complete: true, turn: -1, winner: 3, ...overrides });

  it.each([
    { name: "the local winner", local: 1, winner: 1, result: "You win" },
    { name: "another winner", local: 1, winner: 3, result: "Dee wins" },
    {
      name: "a winner seen from seat 0",
      local: 0,
      winner: 2,
      result: "Cy wins",
    },
  ])("labels the result for $name", ({ local, winner, result }) => {
    const model = tableModel(done(local, { winner }), withReady([]));

    expect(model.result).toBe(result);
  });

  it("has no result and no ready flags while the game is active, however members are marked", () => {
    const model = tableModel(
      game(1, { turn: 2, winner: -1 }),
      withReady([true, true, true, true]),
    );

    expect(model.result).toBeNull();
    expect(model.self.ready).toBe(false);
    expect(model.opponents.map((o) => o.ready)).toEqual([false, false, false]);
  });

  it("reports readiness per seat once complete, for the opponents and for self", () => {
    // Local seat 2 (Cy) is ready; Ann and Bob are ready; Dee is not.
    const model = tableModel(done(2), withReady([true, true, true, false]));

    expect(model.opponents.map((o) => [o.seat, o.ready])).toEqual([
      [3, false],
      [0, true],
      [1, true],
    ]);
    expect(model.self.ready).toBe(true);
  });

  const caption = [
    {
      name: "names one member who is not ready, even offline",
      local: 1,
      ready: [true, true, false, true],
      connected: [true, true, false, true],
      pending: false,
      caption: "Waiting for Cy",
    },
    {
      name: "lists two names in seat order, not table order from the local seat",
      local: 1,
      ready: [false, true, false, true],
      pending: false,
      caption: "Waiting for Ann and Cy",
    },
    {
      name: "joins three names with commas and a final and",
      local: 1,
      ready: [false, true, false, false],
      pending: false,
      caption: "Waiting for Ann, Cy and Dee",
    },
    {
      name: "calls the local player you",
      local: 0,
      ready: [false, false, false, true],
      pending: false,
      caption: "Waiting for you, Bob and Cy",
    },
    {
      name: "waits for the local player alone until they tap",
      local: 1,
      ready: [true, false, true, true],
      pending: false,
      caption: "Waiting for you",
    },
    {
      name: "starts the new game when only the local pending request is missing",
      local: 1,
      ready: [true, false, true, true],
      pending: true,
      caption: "Starting new game\u2026",
    },
  ];

  it.each(caption)(
    "caption: $name",
    ({ local, ready, connected, pending, caption: want }) => {
      const model = tableModel(
        done(local),
        withReady(ready, connected),
        pending,
      );

      expect(model.caption).toBe(want);
    },
  );
});

describe("seatLabel", () => {
  const seat = (overrides: Partial<OpponentSeat>): OpponentSeat => ({
    seat: 1,
    position: "top",
    name: "Bob",
    count: 7,
    placement: null,
    active: false,
    passed: false,
    offline: false,
    ready: false,
    bot: null,
    standIn: false,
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
    {
      name: "puts the bot difficulty right after the count and never says offline",
      seat: seat({
        name: "Bot Ace",
        count: 13,
        bot: "easy",
        active: true,
        passed: true,
        ready: true,
      }),
      label:
        "Bot Ace, 13 cards, Easy bot, their turn, passed, ready for rematch",
    },
    {
      name: "appends ready for rematch after every other part",
      seat: seat({ offline: true, ready: true }),
      label: "Bob, 7 cards, offline, ready for rematch",
    },
  ])("$name", ({ seat: input, label }) => {
    expect(seatLabel(input)).toBe(label);
  });

  it("says bot playing for a stand-in seat while keeping it offline", () => {
    const label = seatLabel(seat({ offline: true, standIn: true }));

    expect(label).toContain("bot playing");
    expect(label).toContain("offline");
  });

  it("shows finish placement instead of zero cards, and keeps card count for 4th", () => {
    expect(seatLabel(seat({ name: "Ann", count: 0, placement: 1 }))).toBe(
      "Ann, 1st",
    );
    expect(seatLabel(seat({ name: "Dee", count: 3, placement: 4 }))).toBe(
      "Dee, 4th, 3 cards",
    );
  });
});

describe("tableModel placements", () => {
  it("reports per-seat placements mid-game and suppresses passed on finished seats", () => {
    const model = tableModel(
      game(0, {
        hand: [],
        hand_counts: [0, 4, 0, 5],
        turn: 1,
        passed: [true, false, true, false],
        placements: [2, 0],
      }),
      members,
    );

    expect(model.self.placement).toBe(2);
    expect(model.self.passed).toBe(false);
    expect(model.opponents.map((o) => [o.seat, o.placement, o.passed])).toEqual(
      [
        [1, null, false],
        [2, 1, false],
        [3, null, false],
      ],
    );
    expect(model.standings).toEqual([]);
  });

  it("builds ordered 1st-4th standings once the game is complete", () => {
    const model = tableModel(
      game(1, {
        complete: true,
        turn: -1,
        winner: 3,
        hand_counts: [0, 4, 0, 0],
        placements: [3, 0, 2, 1],
      }),
      members,
    );

    expect(model.standings).toEqual([
      { seat: 3, place: 1, name: "Dee", self: false, cardsLeft: 0 },
      { seat: 0, place: 2, name: "Ann", self: false, cardsLeft: 0 },
      { seat: 2, place: 3, name: "Cy", self: false, cardsLeft: 0 },
      { seat: 1, place: 4, name: "You", self: true, cardsLeft: 4 },
    ]);
  });
});
