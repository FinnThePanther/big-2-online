// V0 wire representations. These declarations do not validate runtime input.
export const Version = 3
export const MaxMessageBytes = 16384
export const MaxTelegramRequestBytes = 32768
export const MaxRevision = 9007199254740991
export const AuthenticationTimeoutSeconds = 5
export const CloseUnsupportedData = 1003
export const CloseMessageTooBig = 1009
export const CloseReplaced = 4001
export const CloseUnsupportedVersion = 4002
export const CloseInvalidSession = 4003

export const TypeCreateRoom = 'create_room'
export const TypeCreatePracticeRoom = 'create_practice_room'
export const TypeJoinRoom = 'join_room'
export const TypeTelegramSession = 'telegram_session'
export const TypeTelegramCreateRoom = 'telegram_create_room'
export const TypeTelegramCreatePracticeRoom = 'telegram_create_practice_room'
export const TypeTelegramJoinRoom = 'telegram_join_room'
export const TypeTelegramLeaveRoom = 'telegram_leave_room'
export const TypeTelegramPrepareInvite = 'telegram_prepare_invite'
export const TypeAuthenticate = 'authenticate'
export const TypeSetReady = 'set_ready'
export const TypeSetRules = 'set_rules'
export const TypeLeaveRoom = 'leave_room'
export const TypeStartGame = 'start_game'
export const TypePlay = 'play'
export const TypePass = 'pass'
export const TypeRequestRematch = 'request_rematch'
export const TypeAddBot = 'add_bot'
export const TypeRemoveBot = 'remove_bot'
export const TypeReturnToLobby = 'return_to_lobby'
export const TypeRematchWithDifficulty = 'rematch_with_difficulty'
export const TypeSyncState = 'sync_state'
export const TypeHeartbeat = 'heartbeat'
export const TypeSessionCreated = 'session_created'
export const TypeCommandResult = 'command_result'
export const TypeStateSnapshot = 'state_snapshot'
export const TypeRoomUpdated = 'room_updated'
export const TypeGameStarted = 'game_started'
export const TypeStateUpdated = 'state_updated'
export const TypeGameCompleted = 'game_completed'
export const StatusAccepted = 'accepted'
export const StatusRejected = 'rejected'
export const ErrInvalidMessage = 'invalid_message'
export const ErrUnsupportedVersion = 'unsupported_version'
export const ErrUnknownCommand = 'unknown_command'
export const ErrInvalidSession = 'invalid_session'
export const ErrRoomNotFound = 'room_not_found'
export const ErrRoomFull = 'room_full'
export const ErrRoomStarted = 'room_started'
export const ErrForbidden = 'forbidden'
export const ErrRoomNotReady = 'room_not_ready'
export const ErrGameNotStarted = 'game_not_started'
export const ErrGameComplete = 'game_complete'
export const ErrGameNotComplete = 'game_not_complete'
export const ErrNotYourTurn = 'not_your_turn'
export const ErrInvalidPlay = 'invalid_play'
export const ErrInvalidPass = 'invalid_pass'
export const ErrStaleRoomRevision = 'stale_room_revision'
export const ErrStaleGameRevision = 'stale_game_revision'
export const ErrGameMismatch = 'game_mismatch'
export const ErrCommandIDConflict = 'command_id_conflict'
export const ErrInvalidTelegramAuth = 'invalid_telegram_auth'
export const ErrAlreadyInRoom = 'already_in_room'
export const ErrTelegramUnavailable = 'telegram_unavailable'
export const ErrInternal = 'internal_error'

export type ErrorCode =
  | typeof ErrInvalidMessage
  | typeof ErrUnsupportedVersion
  | typeof ErrUnknownCommand
  | typeof ErrInvalidSession
  | typeof ErrRoomNotFound
  | typeof ErrRoomFull
  | typeof ErrRoomStarted
  | typeof ErrForbidden
  | typeof ErrRoomNotReady
  | typeof ErrGameNotStarted
  | typeof ErrGameComplete
  | typeof ErrGameNotComplete
  | typeof ErrNotYourTurn
  | typeof ErrInvalidPlay
  | typeof ErrInvalidPass
  | typeof ErrStaleRoomRevision
  | typeof ErrStaleGameRevision
  | typeof ErrGameMismatch
  | typeof ErrCommandIDConflict
  | typeof ErrInvalidTelegramAuth
  | typeof ErrAlreadyInRoom
  | typeof ErrTelegramUnavailable
  | typeof ErrInternal

export type Rank = 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13
export type Suit = 1 | 2 | 3 | 4
export type CombinationType = 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8

export interface Card {
  rank: Rank
  suit: Suit
}
export interface Rules {
  allow_triplets: boolean
}
export interface Combination {
  type: CombinationType
  cards: readonly Card[]
}
export type MemberKind = 'human' | 'bot'
export type Difficulty = 'easy' | 'hard'
// The client and server deploy together, so the difficulties the lobby offers
// are the ones compiled here. The record must name every Difficulty, and the
// offered list is derived from it, so neither can drift from the type.
export const difficultyLabels: Record<Difficulty, string> = {
  easy: 'Easy',
  hard: 'Hard',
}
export const difficulties = Object.keys(
  difficultyLabels,
) as readonly Difficulty[]
export interface Member {
  player_id: string
  display_name: string
  ready: boolean
  connected: boolean
  kind: MemberKind
  difficulty: Difficulty | null
  // A bot is playing this disconnected human's turns until they reconnect.
  stand_in: boolean
}
export interface GameState {
  game_id: string
  game_revision: number
  seat: number
  hand: readonly Card[]
  hand_counts: readonly [number, number, number, number]
  rules: Rules
  turn: number
  current_play: Combination
  last_player: number
  opening: boolean
  passed: readonly [boolean, boolean, boolean, boolean]
  pass_count: number
  complete: boolean
  winner: number
  placements: readonly number[]
}
export interface RoomState {
  room_code: string
  host_id: string
  self_player_id: string
  members: readonly Member[]
  rules: Rules
  started: boolean
  room_revision: number
  game: GameState | null
}

export interface Envelope {
  version: typeof Version
  type: string
}
export interface Command extends Envelope {
  command_id: string
}
export interface RoomMutationCommand extends Command {
  expected_room_revision: number
}
export interface GameCommand extends Command {
  game_id: string
  expected_game_revision: number
}
export interface CreateRoomRequest extends Command {
  type: typeof TypeCreateRoom
  display_name: string
}
export interface JoinRoomRequest extends Command {
  type: typeof TypeJoinRoom
  room_code: string
  display_name: string
}
export interface CreatePracticeRoomRequest extends Command {
  type: typeof TypeCreatePracticeRoom
  display_name: string
  difficulty: Difficulty
}
export type RegistrationRequest =
  CreateRoomRequest | CreatePracticeRoomRequest | JoinRoomRequest
export interface TelegramSessionRequest extends Command {
  type: typeof TypeTelegramSession
  init_data: string
}
export interface TelegramCreateRoomRequest extends Command {
  type: typeof TypeTelegramCreateRoom
  init_data: string
}
export interface TelegramCreatePracticeRoomRequest extends Command {
  type: typeof TypeTelegramCreatePracticeRoom
  init_data: string
  difficulty: Difficulty
}
export interface TelegramJoinRoomRequest extends Command {
  type: typeof TypeTelegramJoinRoom
  init_data: string
  room_code: string
}
export interface TelegramLeaveRoomRequest extends Command {
  type: typeof TypeTelegramLeaveRoom
  init_data: string
  room_code: string
}
export interface TelegramPrepareInviteRequest extends Command {
  type: typeof TypeTelegramPrepareInvite
  init_data: string
  room_code: string
}
export type TelegramRequest =
  | TelegramSessionRequest
  | TelegramCreateRoomRequest
  | TelegramCreatePracticeRoomRequest
  | TelegramJoinRoomRequest
  | TelegramLeaveRoomRequest
  | TelegramPrepareInviteRequest
export interface AuthenticateCommand extends Command {
  type: typeof TypeAuthenticate
  session_token: string
}
export interface SetReadyCommand extends RoomMutationCommand {
  type: typeof TypeSetReady
  ready: boolean
}
export interface SetRulesCommand extends RoomMutationCommand {
  type: typeof TypeSetRules
  rules: Rules
}
export interface LeaveRoomCommand extends RoomMutationCommand {
  type: typeof TypeLeaveRoom
}
export interface StartGameCommand extends RoomMutationCommand {
  type: typeof TypeStartGame
}
export interface PlayCommand extends GameCommand {
  type: typeof TypePlay
  cards: readonly Card[]
}
export interface PassCommand extends GameCommand {
  type: typeof TypePass
}
export interface RequestRematchCommand extends Command {
  type: typeof TypeRequestRematch
  game_id: string
}
export interface ReturnToLobbyCommand extends Command {
  type: typeof TypeReturnToLobby
  game_id: string
}
export interface RematchWithDifficultyCommand extends Command {
  type: typeof TypeRematchWithDifficulty
  game_id: string
  difficulty: Difficulty
}
export interface AddBotCommand extends RoomMutationCommand {
  type: typeof TypeAddBot
  difficulty: Difficulty
}
export interface RemoveBotCommand extends RoomMutationCommand {
  type: typeof TypeRemoveBot
  player_id: string
}
export interface SyncStateCommand extends Command {
  type: typeof TypeSyncState
}
export type ClientCommand =
  | AuthenticateCommand
  | SetReadyCommand
  | SetRulesCommand
  | LeaveRoomCommand
  | StartGameCommand
  | PlayCommand
  | PassCommand
  | RequestRematchCommand
  | ReturnToLobbyCommand
  | RematchWithDifficultyCommand
  | AddBotCommand
  | RemoveBotCommand
  | SyncStateCommand

export interface RegistrationResponse extends Envelope {
  type: typeof TypeSessionCreated
  command_id: string
  session_token: string
  room_code: string
  player_id: string
}
export type TelegramSessionResponse = Envelope & {
  type: typeof TypeTelegramSession
  command_id: string
} & (
    | { session_token: string; room_code: string; player_id: string }
    | { session_token: null; room_code: null; player_id: null }
  )
export interface TelegramPrepareInviteResponse extends Envelope {
  type: typeof TypeTelegramPrepareInvite
  command_id: string
  prepared_message_id: string
  expiration_date: number
}
export type PlayRejectionReason =
  | 'already_passed'
  | 'invalid_card_count'
  | 'triplets_disabled'
  | 'not_a_combination'
  | 'card_not_in_hand'
  | 'missing_three_of_diamonds'
  | 'card_count_mismatch'
  | 'does_not_beat'
export interface Error {
  code: ErrorCode
  message: string
  // Set only for invalid_play. A client built against an older server, or a
  // newer one, may see it missing or unknown.
  reason: PlayRejectionReason | null
}
interface ResultContext extends Envelope {
  type: typeof TypeCommandResult
  room_code: string | null
  room_revision: number | null
  game_id: string | null
  game_revision: number | null
}
export type CommandResult = ResultContext &
  (
    | { command_id: string; status: typeof StatusAccepted; error: null }
    | { command_id: string | null; status: typeof StatusRejected; error: Error }
  )
export interface StateEvent extends Envelope {
  type:
    | typeof TypeStateSnapshot
    | typeof TypeRoomUpdated
    | typeof TypeGameStarted
    | typeof TypeStateUpdated
    | typeof TypeGameCompleted
  state: RoomState
}
// Sent by the server and echoed unchanged by the client. It is not a command:
// it has no command_id and gets no command_result.
export interface HeartbeatMessage extends Envelope {
  type: typeof TypeHeartbeat
  payload: string
}
export type ServerEvent = CommandResult | StateEvent | HeartbeatMessage
