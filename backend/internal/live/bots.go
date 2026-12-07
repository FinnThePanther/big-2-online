package live

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	mathrand "math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- The bot random source is one ChaCha8 generator seeded with 256 bits from crypto/rand, used only under the server lock; tests inject a seeded one.
	"slices"
	"time"

	"big2online/backend/internal/bots"
	"big2online/backend/internal/game"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

// A bot's thinking delay is uniform in [minBotDelay, maxBotDelay].
const (
	minBotDelay = 800 * time.Millisecond
	maxBotDelay = 1600 * time.Millisecond
)

// botMove is one room's pending bot turn. It holds the bot's view from the
// commit that scheduled it: a fixed game revision means fixed game state, so
// the view is still accurate if the move is still applicable when it fires.
type botMove struct {
	playerID   string
	difficulty rooms.Difficulty
	gameID     string
	revision   int64
	view       game.PlayerView
	stop       func() bool
}

// defaultBotOptions fills the bot seams that were left nil.
func defaultBotOptions(options *Options) error {
	if options.BotRand == nil {
		var seed [32]byte
		if _, err := rand.Read(seed[:]); err != nil {
			return err
		}
		options.BotRand = mathrand.New(mathrand.NewChaCha8(seed))
	}
	if options.BotDelay == nil {
		source := options.BotRand
		options.BotDelay = func() time.Duration {
			return minBotDelay + time.Duration(source.Int64N(int64(maxBotDelay-minBotDelay)+1))
		}
	}
	if options.AfterFunc == nil {
		options.AfterFunc = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	return nil
}

// standInWait is one room's pending 60-second wait before a bot stands in for
// the human on turn. The key is that human, game and revision: a wait for the
// same turn survives presence changes that leave it worthwhile, and any move
// replaces it.
type standInWait struct {
	playerID string
	gameID   string
	revision int64
	stop     func() bool
}

// standInDelay is how long a disconnected human's turn may keep the table
// waiting before a bot plays for them.
const standInDelay = 60 * time.Second

// botCommitLocked runs after every fresh accepted commit. It cancels the room's
// pending move, then schedules one when the committed game waits on a bot, and
// re-evaluates the stand-in wait. It requires s.mu.
func (s *Server) botCommitLocked(result rooms.CommandResult) {
	s.cancelMoveLocked(result.RoomCode)
	s.scheduleBotLocked(result)
	// The commit's result may predate a disconnect its fan-out caused.
	s.standInResumeLocked(result.RoomCode)
}

// botResumeLocked runs after an accepted authenticate. A game started over
// HTTP has no commit to drive its bots, so a room waiting on a bot with no
// pending move gets one here. A pending move is never replaced. It requires s.mu.
func (s *Server) botResumeLocked(code string) {
	result, err := s.manager.CurrentResult(code)
	if err != nil {
		s.cancelStandInLocked(code)
		return
	}
	if s.moves[code] == nil {
		s.scheduleBotLocked(result)
	}
	s.standInEvalLocked(result)
}

// standInResumeLocked re-evaluates the stand-in wait after a presence change.
// It requires s.mu.
func (s *Server) standInResumeLocked(code string) {
	if result, err := s.manager.CurrentResult(code); err == nil {
		s.standInEvalLocked(result)
	} else {
		s.cancelStandInLocked(code)
	}
}

// anyHumanConnected reports whether any human member is connected.
func anyHumanConnected(members []rooms.Member) bool {
	return slices.ContainsFunc(members, func(member rooms.Member) bool { return member.Kind == rooms.HumanMember && member.Connected })
}

// standInEvalLocked arms the room's stand-in wait for the human on turn when
// they are disconnected and another human is connected, and cancels it when
// that stops holding. A wait for the same turn is kept, so it counts from the
// later of the turn and the disconnect. An active stand-in's pending move is
// also cancelled once no human is connected; authenticate schedules it again.
// It requires s.mu.
func (s *Server) standInEvalLocked(result rooms.CommandResult) {
	code := result.RoomCode
	if s.stopping || len(result.Views) == 0 || result.Views[0].Game == nil || result.Views[0].Game.Complete {
		s.cancelStandInLocked(code)
		return
	}
	members := result.Views[0].Members
	othersConnected := anyHumanConnected(members)
	if move := s.moves[code]; move != nil && !othersConnected {
		if i := slices.IndexFunc(members, func(member rooms.Member) bool { return member.ID == move.playerID }); i >= 0 && members[i].StandIn {
			s.cancelMoveLocked(code)
		}
	}
	away := members[result.Views[0].Game.Turn]
	if away.Kind != rooms.HumanMember || away.Connected || away.StandIn || !othersConnected {
		s.cancelStandInLocked(code)
		return
	}
	if wait := s.standIns[code]; wait != nil {
		if wait.playerID == away.ID && wait.gameID == result.GameID && wait.revision == result.GameRevision {
			return
		}
		s.cancelStandInLocked(code)
	}
	wait := &standInWait{playerID: away.ID, gameID: result.GameID, revision: result.GameRevision}
	// Count the callback before it can exist; a stop that wins removes it again.
	s.moveCalls.Add(1)
	wait.stop = s.options.AfterFunc(standInDelay, func() { s.runStandIn(code, wait) })
	s.standIns[code] = wait
}

// cancelStandInLocked stops and forgets a room's stand-in wait, releasing its
// count only when the stop won, as cancelMoveLocked does. It requires s.mu.
func (s *Server) cancelStandInLocked(code string) {
	wait := s.standIns[code]
	if wait == nil {
		return
	}
	delete(s.standIns, code)
	if wait.stop() {
		s.moveCalls.Done()
	}
}

// runStandIn is the wait's timer callback. A wait that is no longer its room's
// pending wait, that fires during shutdown, or whose conditions no longer hold
// (StartStandIn rechecks them) does nothing. Otherwise the others are told and
// the stand-in's move is scheduled like a bot's.
func (s *Server) runStandIn(code string, wait *standInWait) {
	defer s.moveCalls.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.standIns[code] != wait {
		return
	}
	delete(s.standIns, code)
	result, err := s.manager.StartStandIn(code, wait.playerID)
	if err != nil {
		return
	}
	s.scheduleLocked(s.fanOutLocked(nil, result, protocol.TypeRoomUpdated, nil, false))
	s.botCommitLocked(result)
}

// maxFastForwardActions caps synchronous bot fast-forwarding in one game.
const maxFastForwardActions = 256

// onlyBotsActive reports whether the game is unfinished and every seat still
// holding cards is a bot (not a human, including disconnected stand-in humans).
func onlyBotsActive(view rooms.PlayerView) bool {
	if view.Game == nil || view.Game.Complete {
		return false
	}
	active := 0
	for seat, count := range view.Game.HandCounts {
		if count == 0 {
			continue
		}
		active++
		if view.Members[seat].Kind != rooms.BotMember {
			return false
		}
	}
	return active > 0
}

// scheduleBotLocked schedules the move of the bot the committed game waits on,
// or fast-forwards remaining bot turns when no human still holds cards. It
// requires s.mu and no pending move for the room.
func (s *Server) scheduleBotLocked(result rooms.CommandResult) {
	if s.stopping || len(result.Views) == 0 {
		return
	}
	g := result.Views[0].Game
	if g == nil || g.Complete {
		return
	}
	if onlyBotsActive(result.Views[0]) {
		s.fastForwardBotsLocked(result)
		return
	}
	bot := result.Views[0].Members[g.Turn]
	if bot.Kind != rooms.BotMember && !bot.StandIn {
		return
	}
	if bot.StandIn {
		// A stand-in plays only for a table that has a human to wait.
		if !anyHumanConnected(result.Views[0].Members) {
			return
		}
		bot.Difficulty = rooms.StandInDifficulty(result.Views[0].Members)
	}
	move := &botMove{playerID: bot.ID, difficulty: bot.Difficulty, gameID: result.GameID, revision: result.GameRevision, view: *result.Views[g.Turn].Game}
	code := result.RoomCode
	// Count the callback before it can exist; a stop that wins removes it again.
	s.moveCalls.Add(1)
	move.stop = s.options.AfterFunc(s.options.BotDelay(), func() { s.runBotMove(code, move) })
	s.moves[code] = move
}

// fastForwardBotsLocked resolves remaining bot-only turns synchronously and
// broadcasts a single final state event so clients never hit output overflow.
// It requires s.mu.
func (s *Server) fastForwardBotsLocked(result rooms.CommandResult) {
	code := result.RoomCode
	advanced := false
	for range maxFastForwardActions {
		if s.stopping || len(result.Views) == 0 || !onlyBotsActive(result.Views[0]) {
			break
		}
		g := result.Views[0].Game
		bot := result.Views[0].Members[g.Turn]
		move := &botMove{
			playerID:   bot.ID,
			difficulty: bot.Difficulty,
			gameID:     result.GameID,
			revision:   result.GameRevision,
			view:       *result.Views[g.Turn].Game,
		}
		action, err := chooseBotMove(move, s.options.BotRand)
		kind := rooms.Play
		if action.Kind == game.Pass {
			kind = rooms.Pass
		}
		var next rooms.CommandResult
		chosen := err == nil
		if chosen {
			next, err = s.manager.ExecuteBot(code, move.playerID, rooms.Command{
				Kind: kind, GameID: move.gameID, ExpectedGameRevision: move.revision, Cards: action.Cards,
			})
		}
		if err != nil {
			for _, stale := range []error{rooms.ErrRoomNotFound, rooms.ErrGameMismatch, rooms.ErrStaleGameRevision, rooms.ErrGameComplete, rooms.ErrGameNotStarted} {
				if errors.Is(err, stale) {
					return
				}
			}
			failure, reason := "bot_choice_failed", (*protocol.Reason)(nil)
			if chosen {
				wire := mutationError(err)
				failure, reason = string(wire), mutationReason(wire, err)
			}
			attrs := []slog.Attr{slog.String("room_code", code), slog.String("game_id", move.gameID),
				slog.Int64("game_revision", move.revision), slog.String("player_id", move.playerID), slog.String("error", failure)}
			if reason != nil {
				attrs = append(attrs, slog.String("reason", string(*reason)))
			}
			s.log(slog.LevelError, "bot move failed", attrs...)
			break
		}
		result = next
		advanced = true
		s.logBotMoveLocked(move.playerID, action, result)
		if result.Views[0].Game.Complete {
			s.logGameLocked(protocol.TypeGameCompleted, result)
			s.scheduleLocked(s.fanOutLocked(nil, result, protocol.TypeGameCompleted, nil, false))
			return
		}
	}
	if advanced {
		s.scheduleLocked(s.fanOutLocked(nil, result, protocol.TypeStateUpdated, nil, false))
	}
}

// cancelMoveLocked stops and forgets a room's pending move. When stop wins the
// callback never runs, so its count is released here. When it loses, the
// callback is already running and releases its own. It requires s.mu.
func (s *Server) cancelMoveLocked(code string) {
	move := s.moves[code]
	if move == nil {
		return
	}
	delete(s.moves, code)
	if move.stop() {
		s.moveCalls.Done()
	}
}

// runBotMove is the timer callback. A move that is no longer its room's pending
// move, or that fires during shutdown, does nothing.
func (s *Server) runBotMove(code string, move *botMove) {
	defer s.moveCalls.Done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.moves[code] != move {
		return
	}
	delete(s.moves, code)
	action, err := chooseBotMove(move, s.options.BotRand)
	kind := rooms.Play
	if action.Kind == game.Pass {
		kind = rooms.Pass
	}
	var result rooms.CommandResult
	chosen := err == nil
	if chosen {
		result, err = s.manager.ExecuteBot(code, move.playerID, rooms.Command{Kind: kind, GameID: move.gameID, ExpectedGameRevision: move.revision, Cards: action.Cards})
	}
	if err != nil {
		// These mean the game moved on while the bot thought: drop the move.
		for _, stale := range []error{rooms.ErrRoomNotFound, rooms.ErrGameMismatch, rooms.ErrStaleGameRevision, rooms.ErrGameComplete, rooms.ErrGameNotStarted} {
			if errors.Is(err, stale) {
				return
			}
		}
		// Error text can name cards, so log only a stable code and reason.
		failure, reason := "bot_choice_failed", (*protocol.Reason)(nil)
		if chosen {
			wire := mutationError(err)
			failure, reason = string(wire), mutationReason(wire, err)
		}
		attrs := []slog.Attr{slog.String("room_code", code), slog.String("game_id", move.gameID),
			slog.Int64("game_revision", move.revision), slog.String("player_id", move.playerID), slog.String("error", failure)}
		if reason != nil {
			attrs = append(attrs, slog.String("reason", string(*reason)))
		}
		s.log(slog.LevelError, "bot move failed", attrs...)
		return
	}
	event := eventKind(kind, result)
	s.logBotMoveLocked(move.playerID, action, result)
	s.logGameLocked(event, result)
	s.scheduleLocked(s.fanOutLocked(nil, result, event, nil, false))
	s.botCommitLocked(result)
}

func chooseBotMove(move *botMove, rng *mathrand.Rand) (game.Action, error) {
	switch move.difficulty {
	case rooms.Easy:
		return bots.Easy{}.Choose(move.view, rng)
	case rooms.Hard:
		return bots.Hard{}.Choose(move.view, rng)
	}
	return game.Action{}, fmt.Errorf("unsupported bot difficulty %d", move.difficulty)
}

// logBotMoveLocked mirrors the "command accepted" line of a human's move. It
// has no connection or command ID.
func (s *Server) logBotMoveLocked(playerID string, action game.Action, result rooms.CommandResult) {
	name := protocol.TypePass
	if action.Kind == game.Play {
		name = protocol.TypePlay
	}
	attrs := []slog.Attr{slog.String("room_code", result.RoomCode), slog.String("player_id", playerID), slog.String("command", name)}
	attrs = append(attrs, slog.Int64("room_revision", result.RoomRevision), slog.String("game_id", result.GameID), slog.Int64("game_revision", result.GameRevision),
		slog.Bool("changed", true), slog.Bool("replay", false), slog.Bool("bot", true))
	if action.Kind == game.Play {
		attrs = append(attrs, slog.Any("cards", wireCards(action.Cards)))
	}
	s.log(slog.LevelInfo, "command accepted", attrs...)
}
