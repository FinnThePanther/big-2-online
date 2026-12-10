// @vitest-environment jsdom
import { StrictMode } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import AppShell from "../../frontend/src/app/AppShell";
import { createAppearanceController } from "../../frontend/src/appearance/controller";
import { cardLabel } from "../../frontend/src/cards/cards";
import type { GameClient } from "../../frontend/src/net/client";
import type {
  Card,
  CommandResult,
  GameState,
  Member,
  Rank,
  RoomState,
  ServerEvent,
  Suit,
} from "../../frontend/src/protocol/types";
import GameTable from "../../frontend/src/table/GameTable";
import { PendingNoticeMs } from "../../frontend/src/table/actions";
import {
  createTelegramAdapter,
  type TelegramAdapter,
} from "../../frontend/src/telegram/adapter";

const c = (rank: Rank, suit: Suit): Card => ({ rank, suit });

const members: Member[] = ["Ann", "Bob", "Cy", "Dee"].map((name, seat) => ({
  player_id: `00000000-0000-4000-8000-00000000000${seat}`,
  display_name: name,
  ready: false,
  connected: true,
  kind: "human",
  difficulty: null,
  stand_in: false,
}));

function makeGame(overrides: Partial<GameState> = {}): GameState {
  return {
    game_id: "11111111-1111-4111-8111-111111111111",
    game_revision: 9,
    seat: 1,
    hand: [c(1, 1), c(10, 3), c(13, 4)],
    hand_counts: [12, 3, 7, 1],
    rules: { allow_triplets: false },
    turn: 1,
    current_play: { type: 1, cards: [c(6, 1)] },
    last_player: 0,
    opening: false,
    passed: [false, false, false, false],
    pass_count: 0,
    complete: false,
    winner: -1,
    placements: [],
    ...overrides,
  };
}

function createFakeClient(
  initial: GameState,
  options: { failSend?: boolean; hostId?: string } = {},
) {
  let room: RoomState = {
    room_code: "ABCDEF",
    host_id: options.hostId ?? members[1].player_id,
    self_player_id: members[1].player_id,
    members,
    rules: initial.rules,
    started: true,
    room_revision: 3,
    game: initial,
  };
  let failSend = options.failSend ?? false;
  const listeners = new Set<(event: ServerEvent | null) => void>();
  const sent: Array<{
    commandId: string;
    command: Parameters<GameClient["send"]>[0];
  }> = [];

  const client: GameClient = {
    connect() {},
    close() {},
    reconnectNow() {},
    send(command) {
      if (failSend) {
        return null;
      }
      const commandId = `cmd-${sent.length + 1}`;
      sent.push({ commandId, command });
      return commandId;
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot: () => ({ status: "ready", room, close: null }),
  };

  function emit(event: ServerEvent) {
    act(() => {
      if (event.type !== "command_result" && event.type !== "heartbeat") {
        room = event.state;
      }
      for (const listener of [...listeners]) {
        listener(event);
      }
    });
  }

  function emitResult(
    commandId: string,
    status: "accepted" | "rejected",
    errorCode:
      "invalid_play" | "invalid_pass" | "internal_error" = "invalid_play",
    gameRevision: number | null = room.game?.game_revision ?? null,
  ) {
    const base = {
      version: 3 as const,
      type: "command_result" as const,
      command_id: commandId,
      room_code: "ABCDEF",
      room_revision: room.room_revision,
      game_id: room.game?.game_id ?? null,
      game_revision: gameRevision,
    };
    const result: CommandResult =
      status === "accepted"
        ? { ...base, status: "accepted", error: null }
        : {
            ...base,
            status: "rejected",
            error: { code: errorCode, message: "rejected", reason: null },
          };
    emit(result);
  }

  function setGame(next: GameState) {
    room = { ...room, game: next };
  }

  return {
    client,
    sent,
    emit,
    emitResult,
    setGame,
    setFailSend(value: boolean) {
      failSend = value;
    },
  };
}

function createHapticTelegram() {
  const events: string[] = [];
  const adapter = createTelegramAdapter({
    webApp: {
      initData: "user=%7B%22id%22%3A42%7D&hash=abc",
      isVersionAtLeast: () => true,
      HapticFeedback: {
        selectionChanged: () => events.push("selection"),
        impactOccurred: (style) => events.push(`impact:${style}`),
        notificationOccurred: (type) => events.push(`notification:${type}`),
      },
    },
  });
  return { adapter, events };
}

function renderTable(
  initial: GameState,
  telegram?: TelegramAdapter,
  options: { failSend?: boolean; hostId?: string; strict?: boolean } = {},
) {
  const fake = createFakeClient(initial, options);
  const wrap = (node: React.ReactNode) =>
    options.strict ? <StrictMode>{node}</StrictMode> : node;
  const view = render(
    wrap(
      <GameTable
        game={initial}
        members={members}
        client={fake.client}
        connected
        telegram={telegram}
      />,
    ),
  );
  return {
    ...fake,
    rerenderGame(next: GameState) {
      fake.setGame(next);
      view.rerender(
        wrap(
          <GameTable
            game={next}
            members={members}
            client={fake.client}
            connected
            telegram={telegram}
          />,
        ),
      );
    },
    unmount: view.unmount,
  };
}

describe("Telegram gameplay haptics (TG-07)", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("fires selectionChanged on selecting and deselecting enabled cards, stays active under reduced motion, and ignores disabled hands", () => {
    const { adapter, events } = createHapticTelegram();
    const appearance = createAppearanceController();
    appearance.setMotion("reduce");
    const initial = makeGame();
    const fake = createFakeClient(initial);

    const view = render(
      <AppShell status="" appearance={appearance} telegram={adapter}>
        <GameTable
          game={initial}
          members={members}
          client={fake.client}
          connected
          telegram={adapter}
        />
      </AppShell>,
    );

    expect(appearance.getSnapshot().resolvedMotion).toBe("reduce");
    const firstCard = screen.getByRole("button", {
      name: cardLabel(initial.hand[0]),
    });
    fireEvent.click(firstCard);
    fireEvent.click(firstCard);
    expect(events).toEqual(["selection", "selection"]);

    const finished = makeGame({
      game_revision: 10,
      placements: [1],
      turn: 2,
    });
    fake.setGame(finished);
    view.rerender(
      <AppShell status="" appearance={appearance} telegram={adapter}>
        <GameTable
          game={finished}
          members={members}
          client={fake.client}
          connected
          telegram={adapter}
        />
      </AppShell>,
    );
    events.length = 0;

    const disabledCard = screen.getByRole("button", {
      name: cardLabel(finished.hand[0]),
    });
    expect((disabledCard as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(disabledCard);
    expect(events).toEqual([]);
  });

  it("waits for accepted command_result for play/pass impacts and fires error on rejection or send_failed", () => {
    const { adapter, events } = createHapticTelegram();
    const initial = makeGame();
    const t = renderTable(initial, adapter);

    // Select a card and tap Play: no impact before server response.
    fireEvent.click(
      screen.getByRole("button", { name: cardLabel(initial.hand[0]) }),
    );
    events.length = 0;
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(events).toEqual([]);

    // Accepted Play fires medium impact once (duplicate command_result ignored).
    const playId = t.sent[0].commandId;
    t.emitResult(playId, "accepted", "invalid_play", 10);
    t.emitResult(playId, "accepted", "invalid_play", 10);
    expect(events).toEqual(["impact:medium"]);

    // Advance state to clear pending, then test accepted Pass -> light impact.
    t.rerenderGame(makeGame({ game_revision: 10 }));
    t.emit({
      version: 3,
      type: "state_updated",
      state: t.client.getSnapshot().room!,
    });
    events.length = 0;

    fireEvent.click(screen.getByRole("button", { name: "Pass" }));
    expect(events).toEqual([]);
    const passId = t.sent[1].commandId;
    t.emitResult(passId, "accepted", "invalid_pass", 10);
    expect(events).toEqual(["impact:light"]);

    // Rejected Play fires error notification only.
    events.length = 0;
    fireEvent.click(
      screen.getByRole("button", { name: cardLabel(initial.hand[1]) }),
    );
    events.length = 0;
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    expect(events).toEqual([]);
    t.emitResult(t.sent[2].commandId, "rejected", "invalid_play", 10);
    expect(events).toEqual(["notification:error"]);

    // Rejected Pass fires error notification only.
    events.length = 0;
    fireEvent.click(screen.getByRole("button", { name: "Pass" }));
    expect(events).toEqual([]);
    t.emitResult(t.sent[3].commandId, "rejected", "invalid_pass", 10);
    expect(events).toEqual(["notification:error"]);

    // Immediate send_failed on Play and Pass fires error notification.
    t.setFailSend(true);
    events.length = 0;
    fireEvent.click(screen.getByRole("button", { name: "Play" }));
    fireEvent.click(screen.getByRole("button", { name: "Pass" }));
    expect(events).toEqual(["notification:error", "notification:error"]);
  });

  it("does not fire haptics on 10-second timeout or on rematch, lobby, and leave actions", () => {
    vi.useFakeTimers();
    const { adapter, events } = createHapticTelegram();
    const active = makeGame();
    const t = renderTable(active, adapter);

    fireEvent.click(screen.getByRole("button", { name: "Pass" }));
    act(() => {
      vi.advanceTimersByTime(PendingNoticeMs);
    });
    expect(events).toEqual([]);

    // Switch to a completed game (seat 1 is host so Back to lobby and Rematch are shown).
    const completed = makeGame({
      game_id: "22222222-2222-4222-8222-222222222222",
      game_revision: 20,
      turn: -1,
      complete: true,
      winner: 0,
      placements: [0, 1, 2, 3],
    });
    t.rerenderGame(completed);
    t.emit({
      version: 3,
      type: "game_completed",
      state: t.client.getSnapshot().room!,
    });
    events.length = 0;

    // Rejected Rematch -> no haptic.
    fireEvent.click(screen.getByRole("button", { name: "Rematch" }));
    t.emitResult(
      t.sent[t.sent.length - 1].commandId,
      "rejected",
      "internal_error",
      20,
    );

    // Accepted Back to lobby -> no haptic.
    fireEvent.click(screen.getByRole("button", { name: "Back to lobby" }));
    t.emitResult(
      t.sent[t.sent.length - 1].commandId,
      "accepted",
      "internal_error",
      20,
    );

    // send_failed Rematch -> no haptic.
    t.setFailSend(true);
    fireEvent.click(screen.getByRole("button", { name: "Rematch" }));
    expect(events).toEqual([]);
  });

  it("fires success notification once when entering 1st place, suppresses reconnect/completion duplicates and 2nd place, and fires again on a rematch win", () => {
    const { adapter, events } = createHapticTelegram();
    const initial = makeGame({ game_revision: 9, placements: [] });
    const t = renderTable(initial, adapter, { strict: true });

    // Local player (seat 1) finishes 1st while others play on.
    t.rerenderGame(
      makeGame({
        game_revision: 10,
        hand: [],
        hand_counts: [4, 0, 5, 2],
        turn: 2,
        placements: [1],
      }),
    );
    expect(events).toEqual(["notification:success"]);

    // Game later completes with seat 1 as winner -> must not buzz a second time.
    t.rerenderGame(
      makeGame({
        game_revision: 14,
        hand: [],
        hand_counts: [0, 0, 0, 2],
        turn: -1,
        complete: true,
        winner: 1,
        placements: [1, 2, 0, 3],
      }),
    );
    expect(events).toEqual(["notification:success"]);

    // New rematch game (game-2): first render does not fire; winning game-2 fires once.
    const rematchStart = makeGame({
      game_id: "33333333-3333-4333-8333-333333333333",
      game_revision: 1,
      placements: [],
    });
    t.rerenderGame(rematchStart);
    t.rerenderGame({
      ...rematchStart,
      game_revision: 12,
      hand: [],
      placements: [1, 0, 2, 3],
      complete: true,
      winner: 1,
      turn: -1,
    });
    expect(events).toEqual(["notification:success", "notification:success"]);

    t.unmount();

    // Mounting/reconnecting directly into an already-won game never fires success.
    events.length = 0;
    const reconnect = renderTable(
      makeGame({
        game_revision: 15,
        hand: [],
        complete: true,
        winner: 1,
        placements: [1, 0, 2, 3],
        turn: -1,
      }),
      adapter,
      { strict: true },
    );
    expect(events).toEqual([]);
    reconnect.unmount();

    // Finishing 2nd place does not fire success.
    const runnerUp = renderTable(
      makeGame({ game_revision: 9, placements: [0] }),
      adapter,
    );
    runnerUp.rerenderGame(
      makeGame({ game_revision: 10, placements: [0, 1], hand: [] }),
    );
    expect(events).toEqual([]);
  });

  it("raises no errors in standalone web mode (no Telegram adapter)", () => {
    const initial = makeGame();
    const t = renderTable(initial, undefined);
    expect(() => {
      fireEvent.click(
        screen.getByRole("button", { name: cardLabel(initial.hand[0]) }),
      );
      fireEvent.click(screen.getByRole("button", { name: "Play" }));
      t.emitResult(t.sent[0].commandId, "accepted", "invalid_play", 9);
      t.rerenderGame(
        makeGame({ game_revision: 10, hand: [], placements: [1] }),
      );
    }).not.toThrow();
  });
});
