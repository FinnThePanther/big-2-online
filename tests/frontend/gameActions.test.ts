import {
  actionAvailability,
  actionReducer,
  initialActionState,
  PendingNoticeMs,
} from "../../frontend/src/table/actions";
import type {
  ActionEvent,
  ActionState,
  FeedbackGroup,
} from "../../frontend/src/table/actions";
import type {
  Card,
  CommandResult,
  ErrorCode,
  GameState,
  Member,
  PlayRejectionReason,
  Rank,
  Suit,
} from "../../frontend/src/protocol/types";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `player-${seat}`,
  display_name: name,
  ready: true,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

const gameId = "11111111-1111-4111-8111-111111111111";

// Local seat 1 holds the turn; Dee (seat 3) made the pair on the table.
function makeGame(overrides: Partial<GameState> = {}): GameState {
  return {
    game_id: gameId,
    game_revision: 9,
    seat: 1,
    hand: [c(1, 1), c(10, 3), c(13, 4)],
    hand_counts: [12, 3, 7, 1],
    rules: { allow_triplets: false },
    turn: 1,
    current_play: { type: 2, cards: [c(6, 1), c(6, 2)] },
    last_player: 3,
    opening: false,
    passed: [false, false, false, false],
    pass_count: 0,
    complete: false,
    winner: -1,
    placements: [],
    ...overrides,
  };
}

const emptyTrick = { type: 0, cards: [] } as const;

function accepted(
  commandId: string,
  gameRevision: number | null,
): CommandResult {
  return {
    version: 3,
    type: "command_result",
    command_id: commandId,
    status: "accepted",
    error: null,
    room_code: "ABCDEF",
    room_revision: 2,
    game_id: gameId,
    game_revision: gameRevision,
  };
}

function rejected(
  commandId: string | null,
  code: ErrorCode,
  gameRevision: number | null = null,
  reason: PlayRejectionReason | null = null,
): CommandResult {
  return {
    ...accepted("", gameRevision),
    command_id: commandId,
    status: "rejected",
    error: { code, message: "server text, never shown", reason },
  };
}

const run = (state: ActionState, ...events: ActionEvent[]) =>
  events.reduce((current, event) => actionReducer(current, event), state);

const game = makeGame();
const start = initialActionState(gameId);
const sent = (id = "cmd-1"): ActionEvent => ({
  kind: "sent",
  action: "play",
  commandId: id,
});
const result = (r: CommandResult, g: GameState = game): ActionEvent => ({
  kind: "result",
  result: r,
  game: g,
  members,
});
const stateAt = (revision: number): ActionEvent => ({
  kind: "state",
  game: makeGame({ game_revision: revision }),
});

describe("actionReducer pending", () => {
  it("ends on the matching rejection and records its feedback", () => {
    const next = run(start, sent(), result(rejected("cmd-1", "invalid_pass")));

    expect(next.pending).toBeNull();
    expect(next.feedback?.group).toBe("not_allowed");
  });

  it("waits for state at or past the accepted revision, then ends and clears feedback", () => {
    // The 10 s notice gives the pending command visible feedback to clear.
    const noticed = run(start, sent(), {
      kind: "timeout",
      commandId: "cmd-1",
      game,
    });
    expect(noticed.feedback).not.toBeNull();

    const afterResult = run(noticed, result(accepted("cmd-1", 10)));
    expect(afterResult.pending).toMatchObject({ commandId: "cmd-1" });

    const behind = run(afterResult, stateAt(9));
    expect(behind.pending).toMatchObject({ commandId: "cmd-1" });

    const caughtUp = run(afterResult, stateAt(10));
    expect(caughtUp.pending).toBeNull();
    expect(caughtUp.feedback).toBeNull();
  });

  it.each([
    ["the game is already at the accepted revision", 9],
    ["the accepted result carries no revision", null],
  ])("ends at once on an accepted result when %s", (_name, revision) => {
    const noticed = run(start, sent(), {
      kind: "timeout",
      commandId: "cmd-1",
      game,
    });

    const next = run(noticed, result(accepted("cmd-1", revision)));

    expect(next.pending).toBeNull();
    expect(next.feedback).toBeNull();
  });

  it.each([
    ["another command id", "cmd-other"],
    ["a null command id", null],
  ])("ignores a result carrying %s while pending", (_name, id) => {
    const pending = run(start, sent());

    expect(
      actionReducer(pending, result(rejected(id, "invalid_pass"))),
    ).toEqual(pending);
  });

  it("ignores any result while nothing is pending", () => {
    expect(
      actionReducer(start, result(rejected("cmd-1", "invalid_pass"))),
    ).toEqual(start);
  });
});

describe("actionReducer rematch", () => {
  // The game is over and the local member (Bob, seat 1) has not been marked ready.
  const finished = makeGame({ complete: true, turn: -1, winner: 3 });
  const notReady = members.map((member, seat) => ({
    ...member,
    ready: seat !== 1,
  }));
  const sentRematch: ActionEvent = {
    kind: "sent",
    action: "rematch",
    commandId: "cmd-1",
  };
  const resultOf = (r: CommandResult): ActionEvent => ({
    kind: "result",
    result: r,
    game: finished,
    members: notReady,
  });

  // Acceptance only means "recorded"; unlike play and pass, the game revision
  // never advances, so an accepted result must not end the wait by itself.
  it.each([
    ["at the current game revision", finished.game_revision],
    ["with no revision", null],
  ])("keeps pending after an accepted result %s", (_name, revision) => {
    const next = run(start, sentRematch, resultOf(accepted("cmd-1", revision)));

    expect(next.pending).toMatchObject({
      commandId: "cmd-1",
      action: "rematch",
    });
  });

  // Readiness arrives as room state; only the local member's flag ends the wait.
  it("ends the wait once state shows the local member ready", () => {
    const waiting = run(start, sentRematch, resultOf(accepted("cmd-1", null)));
    const ready = members.map((member) => ({ ...member, ready: true }));

    expect(
      run(waiting, { kind: "state", game: finished, members: notReady })
        .pending,
    ).not.toBeNull();
    expect(
      run(waiting, { kind: "state", game: finished, members: ready }).pending,
    ).toBeNull();
  });

  it("ends on a rejection and records its feedback, so the control returns", () => {
    const next = run(
      start,
      sentRematch,
      resultOf(rejected("cmd-1", "game_mismatch")),
    );

    expect(next.pending).toBeNull();
    expect(next.feedback?.group).toBe("out_of_date");
  });
});

describe("actionReducer feedback copy", () => {
  const cases: [string, ErrorCode, GameState, FeedbackGroup, string][] = [
    [
      "invalid_pass",
      "invalid_pass",
      game,
      "not_allowed",
      "Not allowed. You can't pass right now.",
    ],
    [
      "not_your_turn",
      "not_your_turn",
      game,
      "not_allowed",
      "It's not your turn.",
    ],
    [
      "game_complete",
      "game_complete",
      game,
      "not_allowed",
      "The game is over.",
    ],
    [
      "stale_game_revision",
      "stale_game_revision",
      game,
      "out_of_date",
      "The table changed before that went through. Check it and try again.",
    ],
    [
      "game_mismatch",
      "game_mismatch",
      game,
      "out_of_date",
      "The table changed before that went through. Check it and try again.",
    ],
    [
      "an unlisted code",
      "room_not_found",
      game,
      "not_sent",
      "Couldn't send that. Try again.",
    ],
  ];

  it.each(cases)("%s", (_name, code, atRejection, group, text) => {
    const next = run(
      start,
      sent(),
      result(rejected("cmd-1", code), atRejection),
    );

    expect(next.feedback).toMatchObject({ group, text });
  });

  it("shows the not-sent copy when the client could not send", () => {
    const next = run(start, { kind: "send_failed", game });

    expect(next.pending).toBeNull();
    expect(next.feedback).toEqual({
      group: "not_sent",
      text: "Couldn't send that. Try again.",
      anchor: 9,
    });
  });
});

describe("actionReducer invalid_play reason copy", () => {
  // The copy follows the server's reason alone: each row deliberately uses a
  // table state that the old state-derived copy would have described differently.
  const opening = makeGame({
    opening: true,
    current_play: emptyTrick,
    last_player: -1,
  });
  const single = makeGame({ current_play: { type: 1, cards: [c(6, 1)] } });
  const cases: [PlayRejectionReason, GameState, string][] = [
    ["already_passed", opening, "Not allowed. You already passed this trick."],
    ["invalid_card_count", game, "Not allowed. Play 1, 2, 3 or 5 cards."],
    [
      "triplets_disabled",
      opening,
      "Not allowed. Triplets are off in this game.",
    ],
    [
      "not_a_combination",
      opening,
      "Not allowed. Those cards aren't a valid combination.",
    ],
    ["card_not_in_hand", game, "Not allowed. Those cards aren't in your hand."],
    [
      "missing_three_of_diamonds",
      game,
      "Not allowed. The first play must include the 3♦.",
    ],
    [
      "card_count_mismatch",
      game,
      "Not allowed. Play 2 cards to match Dee's play.",
    ],
    [
      "card_count_mismatch",
      single,
      "Not allowed. Play 1 card to match Dee's play.",
    ],
    [
      "does_not_beat",
      makeGame({ last_player: 0 }),
      "Not allowed. That doesn't beat Ann's play.",
    ],
  ];

  it.each(cases)("%s shows its own copy (%#)", (reason, atRejection, text) => {
    const next = run(
      start,
      sent(),
      result(rejected("cmd-1", "invalid_play", null, reason), atRejection),
    );

    expect(next.feedback).toMatchObject({ group: "not_allowed", text });
  });

  // Older or newer servers may omit the field or send a reason this client lacks.
  it.each([
    ["missing", {}],
    ["null", { reason: null }],
    ["unknown", { reason: "wrong_phase" }],
  ])("falls back when the reason is %s", (_name, extra) => {
    const withReason = {
      ...rejected("cmd-1", "invalid_play"),
      error: { code: "invalid_play", message: "server text", ...extra },
    } as CommandResult;

    const next = run(start, sent(), result(withReason));

    expect(next.feedback).toMatchObject({
      group: "not_allowed",
      text: "Not allowed. That play isn't legal right now.",
    });
  });

  it.each<["play" | "pass" | "rematch"]>([["play"], ["pass"], ["rematch"]])(
    "says the server failed, not that the send failed, for internal_error on %s",
    (action) => {
      const next = run(
        start,
        { kind: "sent", action, commandId: "cmd-1" },
        result(rejected("cmd-1", "internal_error")),
      );

      expect(next.pending).toBeNull();
      expect(next.feedback?.text).toBe(
        "The server couldn't process that. Try again.",
      );
    },
  );
});

describe("actionReducer timeout", () => {
  const timeout = (commandId: string): ActionEvent => ({
    kind: "timeout",
    commandId,
    game,
  });

  it("shows the waiting notice and keeps the command pending", () => {
    expect(PendingNoticeMs).toBe(10_000);

    const next = run(start, sent(), timeout("cmd-1"));

    expect(next.pending).toMatchObject({ commandId: "cmd-1" });
    expect(next.feedback).toEqual({
      group: "not_sent",
      text: "Still waiting for the server. Check your connection.",
      anchor: 9,
    });
  });

  it("ignores a timeout for another command or when nothing is pending", () => {
    const pending = run(start, sent());
    expect(actionReducer(pending, timeout("cmd-other"))).toEqual(pending);
    expect(actionReducer(start, timeout("cmd-1"))).toEqual(start);
  });
});

describe("actionReducer clearing feedback", () => {
  // Rejected at the local revision, so the anchor is 9.
  const withFeedback = run(
    start,
    sent(),
    result(rejected("cmd-1", "invalid_pass", 9)),
  );

  it("clears on a hand tap and on a new submission", () => {
    expect(run(withFeedback, { kind: "hand_tap" }).feedback).toBeNull();
    expect(run(withFeedback, sent("cmd-2")).feedback).toBeNull();
  });

  it("clears only when state moves past the anchor", () => {
    expect(run(withFeedback, stateAt(9)).feedback).not.toBeNull();
    expect(run(withFeedback, stateAt(10)).feedback).toBeNull();
  });

  it("keeps a pending command through a hand tap", () => {
    const waiting = run(start, sent(), {
      kind: "timeout",
      commandId: "cmd-1",
      game,
    });

    const next = run(waiting, { kind: "hand_tap" });

    expect(next.feedback).toBeNull();
    expect(next.pending).toMatchObject({ commandId: "cmd-1" });
  });

  it("resets everything when the game id changes", () => {
    const waiting = run(start, sent(), {
      kind: "timeout",
      commandId: "cmd-1",
      game,
    });
    const nextGame = makeGame({
      game_id: "22222222-2222-4222-8222-222222222222",
    });

    const next = run(waiting, { kind: "state", game: nextGame });

    expect(next).toEqual(initialActionState(nextGame.game_id));
  });

  it("does not clear a stale rejection on the snapshot that follows it", () => {
    const stale = run(
      start,
      sent(),
      result(rejected("cmd-1", "stale_game_revision", 10)),
    );
    expect(stale.feedback).toMatchObject({ group: "out_of_date", anchor: 10 });

    expect(run(stale, stateAt(10)).feedback).not.toBeNull();
    expect(run(stale, stateAt(11)).feedback).toBeNull();
  });
});

describe("actionReducer seat takeover notice", () => {
  const botAt = (seat: number, name: string): Member => ({
    player_id: `bot-${seat}`,
    display_name: name,
    ready: true,
    connected: false,
    kind: "bot",
    difficulty: "easy",
    stand_in: false,
  });
  const replaced = (...bots: [number, string][]): Member[] =>
    members.map(
      (member, seat) =>
        bots
          .map(([at, name]) => (at === seat ? botAt(at, name) : null))
          .find(Boolean) ?? member,
    );
  const atMembers = (
    next: readonly Member[],
    revision = game.game_revision,
  ): ActionEvent => ({
    kind: "state",
    game: makeGame({ game_revision: revision }),
    members: next,
  });
  const primed = run(start, atMembers(members));
  const seatTaken: FeedbackGroup = "seat_taken";

  it.each([
    ["one seat", [[0, "Bot Ace"]], "Ann left. Bot Ace took their seat."],
    [
      "two seats in one state, in seat order",
      [
        [2, "Bot King"],
        [0, "Bot Ace"],
      ],
      "Ann left. Bot Ace took their seat. Cy left. Bot King took their seat.",
    ],
  ] as [string, [number, string][], string][])(
    "announces %s as seat_taken, anchored to the state's revision, without touching pending",
    (_name, bots, text) => {
      const waiting = run(primed, sent());

      const next = actionReducer(waiting, atMembers(replaced(...bots)));

      expect(next.feedback).toEqual({
        group: seatTaken,
        text,
        anchor: game.game_revision,
      });
      expect(next.pending).toEqual(waiting.pending);
    },
  );

  it.each([
    [
      "a bot replacing a bot",
      run(primed, atMembers(replaced([0, "Bot Ace"])), { kind: "hand_tap" }),
      replaced([0, "Bot King"]).map((member, seat) =>
        seat === 0 ? { ...member, player_id: "bot-0-other" } : member,
      ),
    ],
    [
      "a presence-only change",
      primed,
      members.map((m, seat) => ({ ...m, connected: seat !== 2 })),
    ],
    [
      "a readiness-only change",
      primed,
      members.map((m) => ({ ...m, ready: false })),
    ],
  ] as [string, ActionState, Member[]][])(
    "stays silent for %s",
    (_name, before, next) => {
      expect(actionReducer(before, atMembers(next)).feedback).toBeNull();
    },
  );

  it("stays silent when a new game starts with different members", () => {
    const nextGame = makeGame({
      game_id: "22222222-2222-4222-8222-222222222222",
    });

    const next = actionReducer(primed, {
      kind: "state",
      game: nextGame,
      members: replaced([0, "Bot Ace"]),
    });

    expect(next.feedback).toBeNull();
  });

  describe("clearing", () => {
    const noticed = actionReducer(primed, atMembers(replaced([0, "Bot Ace"])));

    it.each([
      ["a hand tap", { kind: "hand_tap" } as ActionEvent],
      ["a new submission", sent("cmd-2")],
      ["a state past its revision", atMembers(replaced([0, "Bot Ace"]), 10)],
    ])("clears on %s", (_name, event) => {
      expect(actionReducer(noticed, event).feedback).toBeNull();
    });

    it("stays through a state at its own revision", () => {
      expect(
        actionReducer(noticed, atMembers(replaced([0, "Bot Ace"]))).feedback,
      ).toEqual(noticed.feedback);
    });
  });
});

describe("actionAvailability", () => {
  const cases: [
    string,
    Partial<GameState>,
    number,
    boolean,
    { canPlay: boolean; canPass: boolean },
  ][] = [
    [
      "my turn, cards selected, a trick to answer, others passed",
      { passed: [true, false, true, false] },
      2,
      false,
      { canPlay: true, canPass: true },
    ],
    ["not my turn", { turn: 0 }, 2, false, { canPlay: false, canPass: false }],
    ["no selection", {}, 0, false, { canPlay: false, canPass: true }],
    [
      "my turn again after passing this trick",
      { passed: [false, true, false, false] },
      2,
      false,
      { canPlay: false, canPass: true },
    ],
    [
      "leading an empty trick",
      { current_play: emptyTrick },
      2,
      false,
      { canPlay: true, canPass: false },
    ],
    ["an action pending", {}, 2, true, { canPlay: false, canPass: false }],
    [
      "complete",
      { complete: true, turn: -1, winner: 3 },
      2,
      false,
      { canPlay: false, canPass: false },
    ],
  ];

  it.each(cases)("%s", (_name, overrides, selected, pending, expected) => {
    expect(actionAvailability(makeGame(overrides), selected, pending)).toEqual(
      expected,
    );
  });
});
