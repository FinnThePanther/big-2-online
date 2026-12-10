// Package protocol defines V0 wire representations, not runtime validation.
package protocol

import (
	"encoding/json"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
)

const (
	Version                      = 3
	MaxMessageBytes              = 16384
	MaxTelegramRequestBytes      = 32768
	MaxRevision                  = 9007199254740991
	AuthenticationTimeoutSeconds = 5
	CloseUnsupportedData         = 1003
	CloseMessageTooBig           = 1009
	CloseReplaced                = 4001
	CloseUnsupportedVersion      = 4002
	CloseInvalidSession          = 4003

	TypeCreateRoom                 = "create_room"
	TypeJoinRoom                   = "join_room"
	TypeCreatePracticeRoom         = "create_practice_room"
	TypeTelegramSession            = "telegram_session"
	TypeTelegramCreateRoom         = "telegram_create_room"
	TypeTelegramJoinRoom           = "telegram_join_room"
	TypeTelegramCreatePracticeRoom = "telegram_create_practice_room"
	TypeTelegramLeaveRoom          = "telegram_leave_room"
	TypeTelegramPrepareInvite      = "telegram_prepare_invite"
	TypeAuthenticate               = "authenticate"
	TypeSetReady                   = "set_ready"
	TypeSetRules                   = "set_rules"
	TypeLeaveRoom                  = "leave_room"
	TypeStartGame                  = "start_game"
	TypePlay                       = "play"
	TypePass                       = "pass"
	TypeRequestRematch             = "request_rematch"
	TypeAddBot                     = "add_bot"
	TypeRemoveBot                  = "remove_bot"
	TypeReturnToLobby              = "return_to_lobby"
	TypeRematchWithDifficulty      = "rematch_with_difficulty"
	TypeSyncState                  = "sync_state"
	TypeHeartbeat                  = "heartbeat"
	TypeSessionCreated             = "session_created"
	TypeCommandResult              = "command_result"
	TypeStateSnapshot              = "state_snapshot"
	TypeRoomUpdated                = "room_updated"
	TypeGameStarted                = "game_started"
	TypeStateUpdated               = "state_updated"
	TypeGameCompleted              = "game_completed"

	StatusAccepted = "accepted"
	StatusRejected = "rejected"
)

type ErrorCode string

const (
	ErrInvalidMessage      ErrorCode = "invalid_message"
	ErrUnsupportedVersion  ErrorCode = "unsupported_version"
	ErrUnknownCommand      ErrorCode = "unknown_command"
	ErrInvalidSession      ErrorCode = "invalid_session"
	ErrRoomNotFound        ErrorCode = "room_not_found"
	ErrRoomFull            ErrorCode = "room_full"
	ErrRoomStarted         ErrorCode = "room_started"
	ErrForbidden           ErrorCode = "forbidden"
	ErrRoomNotReady        ErrorCode = "room_not_ready"
	ErrGameNotStarted      ErrorCode = "game_not_started"
	ErrGameComplete        ErrorCode = "game_complete"
	ErrGameNotComplete     ErrorCode = "game_not_complete"
	ErrNotYourTurn         ErrorCode = "not_your_turn"
	ErrInvalidPlay         ErrorCode = "invalid_play"
	ErrInvalidPass         ErrorCode = "invalid_pass"
	ErrStaleRoomRevision   ErrorCode = "stale_room_revision"
	ErrStaleGameRevision   ErrorCode = "stale_game_revision"
	ErrGameMismatch        ErrorCode = "game_mismatch"
	ErrCommandIDConflict   ErrorCode = "command_id_conflict"
	ErrInvalidTelegramAuth ErrorCode = "invalid_telegram_auth"
	ErrAlreadyInRoom       ErrorCode = "already_in_room"
	ErrTelegramUnavailable ErrorCode = "telegram_unavailable"
	ErrInternal            ErrorCode = "internal_error"
)

// Reason says why an invalid_play was rejected. It is the first failing check
// in the order listed.
type Reason string

const (
	ReasonAlreadyPassed          Reason = "already_passed"
	ReasonInvalidCardCount       Reason = "invalid_card_count"
	ReasonTripletsDisabled       Reason = "triplets_disabled"
	ReasonNotACombination        Reason = "not_a_combination"
	ReasonCardNotInHand          Reason = "card_not_in_hand"
	ReasonMissingThreeOfDiamonds Reason = "missing_three_of_diamonds"
	ReasonCardCountMismatch      Reason = "card_count_mismatch"
	ReasonDoesNotBeat            Reason = "does_not_beat"
)

// List preserves the wire convention that empty arrays are never null.
type List[T any] []T

func (list List[T]) MarshalJSON() ([]byte, error) {
	if len(list) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal([]T(list))
}

type Envelope struct {
	Version int    `json:"version"`
	Type    string `json:"type"`
}

type Command struct {
	Envelope
	CommandID string `json:"command_id"`
}

type RoomMutationCommand struct {
	Command
	ExpectedRoomRevision int64 `json:"expected_room_revision"`
}

type GameCommand struct {
	Command
	GameID               string `json:"game_id"`
	ExpectedGameRevision int64  `json:"expected_game_revision"`
}

type CreateRoomRequest struct {
	Command
	DisplayName string `json:"display_name"`
}

type CreatePracticeRoomRequest struct {
	Command
	DisplayName string     `json:"display_name"`
	Difficulty  Difficulty `json:"difficulty"`
}

type JoinRoomRequest struct {
	Command
	RoomCode    string `json:"room_code"`
	DisplayName string `json:"display_name"`
}

type TelegramSessionRequest struct {
	Command
	InitData string `json:"init_data"`
}

type TelegramCreateRoomRequest struct {
	Command
	InitData string `json:"init_data"`
}

type TelegramCreatePracticeRoomRequest struct {
	Command
	InitData   string     `json:"init_data"`
	Difficulty Difficulty `json:"difficulty"`
}

type TelegramJoinRoomRequest struct {
	Command
	InitData string `json:"init_data"`
	RoomCode string `json:"room_code"`
}

type TelegramLeaveRoomRequest struct {
	Command
	InitData string `json:"init_data"`
	RoomCode string `json:"room_code"`
}

type TelegramPrepareInviteRequest struct {
	Command
	InitData string `json:"init_data"`
	RoomCode string `json:"room_code"`
}

type AuthenticateCommand struct {
	Command
	SessionToken string `json:"session_token"`
}

type SetReadyCommand struct {
	RoomMutationCommand
	Ready bool `json:"ready"`
}

type SetRulesCommand struct {
	RoomMutationCommand
	Rules Rules `json:"rules"`
}

type LeaveRoomCommand = RoomMutationCommand
type StartGameCommand = RoomMutationCommand

type PlayCommand struct {
	GameCommand
	Cards List[Card] `json:"cards"`
}

type PassCommand = GameCommand

type AddBotCommand struct {
	RoomMutationCommand
	Difficulty Difficulty `json:"difficulty"`
}

type RemoveBotCommand struct {
	RoomMutationCommand
	PlayerID string `json:"player_id"`
}

type RequestRematchCommand struct {
	Command
	GameID string `json:"game_id"`
}

type ReturnToLobbyCommand struct {
	Command
	GameID string `json:"game_id"`
}

type RematchWithDifficultyCommand struct {
	Command
	GameID     string     `json:"game_id"`
	Difficulty Difficulty `json:"difficulty"`
}

type SyncStateCommand = Command

// Heartbeat is sent by the server and echoed unchanged by the client. It is not
// a command: it has no command_id and gets no command_result.
type Heartbeat struct {
	Envelope
	Payload string `json:"payload"`
}

type RegistrationResponse struct {
	Envelope
	CommandID    string `json:"command_id"`
	SessionToken string `json:"session_token"`
	RoomCode     string `json:"room_code"`
	PlayerID     string `json:"player_id"`
}

// TelegramSessionResponse reports a Telegram user's active seat or explicit
// nulls when the user holds no active seat.
type TelegramSessionResponse struct {
	Envelope
	CommandID    string  `json:"command_id"`
	SessionToken *string `json:"session_token"`
	RoomCode     *string `json:"room_code"`
	PlayerID     *string `json:"player_id"`
}

// TelegramPrepareInviteResponse returns a single-use prepared inline message
// identifier and Unix expiration timestamp for Telegram WebApp.shareMessage.
type TelegramPrepareInviteResponse struct {
	Envelope
	CommandID         string `json:"command_id"`
	PreparedMessageID string `json:"prepared_message_id"`
	ExpirationDate    int64  `json:"expiration_date"`
}

type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Reason  *Reason   `json:"reason"` // null unless Code is invalid_play
}

// CommandResult uses explicit nulls for context that is unavailable.
type CommandResult struct {
	Envelope
	CommandID    *string `json:"command_id"`
	Status       string  `json:"status"`
	RoomCode     *string `json:"room_code"`
	RoomRevision *int64  `json:"room_revision"`
	GameID       *string `json:"game_id"`
	GameRevision *int64  `json:"game_revision"`
	Error        *Error  `json:"error"`
}

type Rules struct {
	AllowTriplets bool `json:"allow_triplets"`
}

type Card struct {
	Rank cards.Rank `json:"rank"`
	Suit cards.Suit `json:"suit"`
}

type Combination struct {
	Type  combinations.Type `json:"type"`
	Cards List[Card]        `json:"cards"`
}

type MemberKind string

const (
	KindHuman MemberKind = "human"
	KindBot   MemberKind = "bot"
)

type Difficulty string

const (
	DifficultyEasy Difficulty = "easy"
	DifficultyHard Difficulty = "hard"
)

type Member struct {
	PlayerID    string      `json:"player_id"`
	DisplayName string      `json:"display_name"`
	Ready       bool        `json:"ready"`
	Connected   bool        `json:"connected"`
	Kind        MemberKind  `json:"kind"`
	Difficulty  *Difficulty `json:"difficulty"` // null for humans
	StandIn     bool        `json:"stand_in"`   // a bot is playing for this disconnected human
}

type GameState struct {
	GameID       string      `json:"game_id"`
	GameRevision int64       `json:"game_revision"`
	Seat         int         `json:"seat"`
	Hand         List[Card]  `json:"hand"`
	HandCounts   [4]int      `json:"hand_counts"`
	Rules        Rules       `json:"rules"`
	Turn         int         `json:"turn"`
	CurrentPlay  Combination `json:"current_play"`
	LastPlayer   int         `json:"last_player"`
	Opening      bool        `json:"opening"`
	Passed       [4]bool     `json:"passed"`
	PassCount    int         `json:"pass_count"`
	Complete     bool        `json:"complete"`
	Winner       int         `json:"winner"`
	Placements   List[int]   `json:"placements"`
}

type RoomState struct {
	RoomCode     string       `json:"room_code"`
	HostID       string       `json:"host_id"`
	SelfPlayerID string       `json:"self_player_id"`
	Members      List[Member] `json:"members"`
	Rules        Rules        `json:"rules"`
	Started      bool         `json:"started"`
	RoomRevision int64        `json:"room_revision"`
	Game         *GameState   `json:"game"`
}

type StateEvent struct {
	Envelope
	State RoomState `json:"state"`
}
