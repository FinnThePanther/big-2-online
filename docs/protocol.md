# V0 client/server protocol

This is the canonical V0 JSON wire contract. [Game rules](rules.md) remain authoritative for gameplay. [Go DTOs](../backend/internal/protocol/protocol.go), [TypeScript types](../frontend/src/protocol/types.ts), and [shared fixtures](../tests/protocol/fixtures.json) represent this contract. DEV-83 defines the protocol; DEV-84 implements connection lifecycle and recovery reads; DEV-85 implements authenticated mutation execution. DEV-86 implements membership-scoped retained mutation outcomes and retry replay. DEV-88 delivers HTTP registration.

Go decoding and TypeScript types do not perform runtime validation. In particular, ordinary Go JSON decoding does not establish required-field presence, reject duplicate/unknown keys, or enforce these semantic constraints. The fixtures and contract checks prove representation agreement; separate live transport tests prove the delivered runtime behavior.

## Current runtime support

The service delivers `GET /ws`, authentication, `sync_state`, player-safe complete snapshots, presence, connection replacement, structural command validation, browser origin checks, heartbeat, bounded output, and shutdown. Tests issue sessions through the real process-local room manager. `POST /rooms`, `POST /rooms/join`, and `POST /rooms/practice` register memberships (see HTTP registration).

The browser client layer (`frontend/src/net/`) is wired into app startup: the PWA restores a stored session by connecting with its token, without calling registration. The client performs the authentication handshake, becomes ready only after the accepted authenticate result and a state event, assigns outgoing command IDs, checks the outer shape of incoming frames, applies state in room-revision order, and classifies close codes. After its first ready it reconnects automatically (see Browser client recovery). A connection that closes before ever being ready is not retried automatically and shows the same close panels as any terminal close: 4001 (replaced) offers **Use here**, 4002 offers **Reload**, 4003 offers **Start over** only, and other codes except 1000 keep the stored session and offer **Try again** or **Start over**. The client reports membership end through `onMembershipEnded` (an accepted `leave_room` or a server-initiated close 1000, not `client.close()`); the app then clears the stored session. Neither client module clears the session by itself. Local session storage (`frontend/src/session/`, key `big2.session.v1`) falls back to memory when storage is unavailable. An installed iOS home-screen app has storage separate from Safari. The shareable `/?room=CODE` link carries only the public room code, never a token; the app consumes and removes the parameter at startup. Frontend tests live in `tests/frontend/` and run through `make test`. The app delivers the lobby (`set_ready`, `set_rules`, `start_game`, `leave_room`); its controls are disabled while a lobby command awaits its result or the client is not connected.

Authenticated `set_ready`, `set_rules`, `add_bot`, `remove_bot`, `leave_room`, `start_game`, `play`, `pass`, `request_rematch`, and `return_to_lobby` execute through the authoritative room manager and game engine. Active ownership, game identity, applicable expected revision, and legality are checked atomically with commit. Private results precede sender state events; changed transactions send complete player-specific events in room-revision order, including when output overflow triggers presence cleanup. Structural validation checks nested card objects, numeric enum values, UUID syntax, required/duplicate/unknown fields, JSON types, and revision ranges.

The server plays bot turns itself, with no client command. About 0.8 to 1.6 seconds after a committed change leaves a bot on turn, the server applies the bot's play or pass; each human then receives the normal `state_updated`, or `game_completed` for a winning move, with the next `game_revision` and no `command_result`. A pending bot move is dropped if the game changes first. A stand-in (see the disconnect policy) is played the same way: while a member has `stand_in: true`, the server applies that seat's plays and passes after the same bot delay, with the same state events and no `command_result`. A game started over HTTP (a practice room) has no commit to drive its bots, so an accepted `authenticate` into a game that is waiting on a bot, with no bot move already pending, schedules that bot's move the same way; an `authenticate` never replaces a pending move.

Terminal mutation outcomes are retained across transport loss, reconnect, and socket replacement for the membership lifetime. Identical retries return the original private result followed by a fresh player-specific snapshot, without reapplying the mutation or broadcasting another state event. Changed content under a retained UUID returns a private `command_id_conflict` result only. Authentication and `sync_state` recover current state without retaining mutation outcomes.

## Wire conventions

Use UTF-8 JSON objects with snake_case fields. Every application message has the following required fields. Messages are flat; there is no nested command envelope.

| Field     | Type                 | Meaning                            |
| --------- | -------------------- | ---------------------------------- |
| `version` | integer, exactly `2` | Protocol version                   |
| `type`    | string               | Message discriminator listed below |

Every client request/command, except the `heartbeat` echo, additionally requires `command_id`, a client-generated UUID string. IDs correlate private results. Generate a new ID for new intent and preserve the original ID/content when retrying an uncertain authenticated mutation.

All documented fields are required, including nullable fields. Null is permitted only where listed. Empty arrays serialize as `[]`, never `null`; booleans, zeros, and `-1` sentinels are not omitted. Incoming commands reject missing fields, duplicate JSON keys, unknown fields (including nested fields), wrong JSON types, invalid enum values, and invalid semantic values without changing state. Authentication credential absence or malformed value is the exception: an absent, empty, or non-string `session_token` on `authenticate` uses `invalid_session`, closes with 4003, and exposes no room context. The general required-field/type rejection applies to other fields. Clients tolerate additional fields on known server events. Unknown command discriminators produce `unknown_command`; an unsupported version produces `unsupported_version` and closes the socket with 4002.

Application messages are at most 16 KiB (16,384 UTF-8 bytes). WebSockets carry text JSON; binary input closes with 1003 and oversized input closes with 1009. Revision values and expected revisions are integers in `1..9007199254740991` (`2^53−1`). Domain legality is still checked after structural validation. The manager rejects state changes before revision overflow; reads and successful no-ops remain available at the maximum revision.

Public player and game identifiers are opaque nonempty strings, separate from credentials. Each game receives a fresh `game_id`; a rematch starts a new game with a new ID, so old-game actions are rejected. `request_rematch` is the only rematch command.

## HTTP registration

The Go service routes are `POST /rooms`, `POST /rooms/join`, and `POST /rooms/practice`. The PWA uses `/api/rooms`, `/api/rooms/join`, and `/api/rooms/practice`; Vite proxies the `/api` prefix, and production deployment maps that same public prefix to the Go routes. Requests must have a `Content-Type` whose media type is `application/json` (parameters such as `charset` are allowed) and a body of at most 16 KiB (16,384 bytes); otherwise the response is 400 `invalid_message`. Responses use `application/json`. Registration responses, including errors, are private and use `Cache-Control: no-store`. The Origin policy below applies; a rejected Origin receives a plain HTTP 403 before the body or `Content-Type` is examined and creates no membership.

| Operation              | Request `type`         | Fields in addition to `version`, `type`, `command_id` | Success                    |
| ---------------------- | ---------------------- | ----------------------------------------------------- | -------------------------- |
| `POST /rooms`          | `create_room`          | `display_name`: string                                | HTTP 201 `session_created` |
| `POST /rooms/join`     | `join_room`            | `room_code`: string; `display_name`: string           | HTTP 201 `session_created` |
| `POST /rooms/practice` | `create_practice_room` | `display_name`: string; `difficulty`: string          | HTTP 201 `session_created` |

Trim surrounding whitespace from `display_name`; require 1–32 Unicode code points afterward, reject control characters, and allow duplicate names. The normalized name appears in public member views. Room lookup trims surrounding whitespace and uppercases codes, as the existing manager does. Generated codes have six characters from `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`; responses return the canonical code. An unknown normalized room is `room_not_found`.

Creating admits the creator as unready host and first member. Joining appends an unready member without changing existing readiness; admission is limited to four members and unstarted rooms. Restoration never performs a new join. A practice room is created, filled, and started in one step: the creator is host in seat 0, three bots of the requested `difficulty` take seats 1–3 as Bot Ace, Bot King, and Bot Queen, and the game starts with the default rules. It is otherwise a normal room: it has a room code, follows every room rule, and rejects a join as `room_started`. A failure at any step creates nothing and is `internal_error`. Registration schedules no bot move; the first `authenticate` does, as described under the bot-turn rules above.

A `session_created` response has these required fields in addition to `version` and `type`:

| Field           | Type          | Meaning                                |
| --------------- | ------------- | -------------------------------------- |
| `command_id`    | UUID string   | Registration request correlation       |
| `session_token` | opaque string | Private reusable membership credential |
| `room_code`     | string        | Public canonical room code             |
| `player_id`     | opaque string | Public registering player identity     |

For example, `registration_requests.create_room` and `registration_responses.create_room` in the [shared fixture file](../tests/protocol/fixtures.json) are a complete request/response pair. The corresponding `.join_room` and `.create_practice_room` entries demonstrate joining and practice creation. Fixture tokens are synthetic.

Request bodies are validated as strictly as WebSocket commands: valid UTF-8, one JSON object without duplicate keys, exactly the listed keys with string fields (`difficulty` must be `"easy"` or `"hard"`, otherwise `invalid_message`), and the same precedence (`unsupported_version` for any integer version other than 2). A `type` other than `create_room`, `join_room`, or `create_practice_room`, including WebSocket command types, is `unknown_command`; sending another registration type to a route is `invalid_message`. Display names are trimmed and must contain 1–32 code points with no control characters, otherwise `invalid_message`. A successful join sends one complete player-specific `room_updated` to every other connected member of the room; create and practice creation send no event.

Registration failures use the same rejected `command_result` shape as WebSocket errors: correlate a valid command ID when possible, otherwise use `command_id: null`; unavailable room/game context is explicitly null. Applicable HTTP status mappings are:

| Error code                                                  | HTTP status |
| ----------------------------------------------------------- | ----------- |
| `invalid_message`, `unsupported_version`, `unknown_command` | 400         |
| `room_not_found`                                            | 404         |
| `room_full`, `room_started`                                 | 409         |
| `internal_error`                                            | 500         |

Anonymous registration IDs provide correlation, not idempotency. Clients must not automatically retry uncertain create/join/practice requests: a repeated registration can create another membership. `events.registration_rejected` is a full HTTP error-body example in the [fixtures](../tests/protocol/fixtures.json).

## WebSocket commands

`GET /ws` upgrades the connection; the PWA connects through `/api/ws`. Authentication is the first application command and presents the stored token in the message body within five seconds of opening. Credentials must never appear in URLs, shared state, logs, or errors. Before authentication succeeds, expose no room/private state and deny all other application commands with `invalid_session` and close 4003. Authentication timeout also uses invalid-session handling. A successful authentication returns a correlated accepted result followed by a full current `state_snapshot`; the client waits for this recovery before sending mutations.

Members start disconnected. Authentication changes presence to connected; active transport loss changes it to disconnected. Each actual transition advances room revision once and sends a complete player-specific `room_updated` to every other active member. The authenticating socket receives its result and snapshot first. Seamless replacement preserves connected presence and revisions, fences old work/cleanup, and closes the previous socket with 4001.

On an active socket, repeated `authenticate` for the same membership is a recovery read: accepted result then fresh snapshot, with no new connection claim or revision change. Invalid credentials or credentials for another membership produce null-context `invalid_session` and close 4003 without switching membership or displacing another socket.

Browser Origin must be a valid HTTP(S) origin whose host and port match the upgrade request, or an exact configured `WS_ALLOWED_ORIGINS` entry. Malformed, `null`, and unlisted origins receive HTTP 403 before upgrade. Requests without Origin are accepted subject to authentication. The optional environment allowlist is comma-separated, trims surrounding entry whitespace, and rejects empty entries, wildcards, userinfo, paths (including trailing `/`), query, and fragment; invalid configuration fails startup. A reverse proxy must preserve public Host and browser Origin, or explicitly allow the exact public origin. Forwarded headers do not establish trust. Vite's `/api/ws` and `/api` proxies preserve both headers while forwarding to the Go routes. Registration `POST` requests use the same check and allowlist, with rejection as HTTP 403 before the body is decoded.

Every command requires `version: 2`, its listed `type`, and a UUID `command_id`; only the `heartbeat` echo has no `command_id`. No client-supplied room/player/seat identity is accepted: the server derives the actor and membership from the authenticated session. The one client-supplied player ID is `remove_bot.player_id`, which names the target of the host's command, never the actor.

| `type`            | Additional required fields                                                        | Preconditions and accepted outcome                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| ----------------- | --------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `authenticate`    | `session_token`: string                                                           | Validate the reusable credential; result then `state_snapshot`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `set_ready`       | `expected_room_revision`: revision; `ready`: boolean                              | Lobby only; set acting member's readiness; changed state emits `room_updated`                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `set_rules`       | `expected_room_revision`: revision; `rules`: Rules                                | Host and lobby only; an actual change clears every human's readiness and emits `room_updated`; same rules preserve readiness                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `leave_room`      | `expected_room_revision`: revision (checked only in a lobby)                      | Invalidate membership. In a lobby, or after a game has completed: remove member, preserve survivor order, clear survivor human readiness, and make the earliest surviving human host; `room_updated` to survivors. After a completed game, also discard the game and return to the lobby with the rules kept. In an unfinished game with another human remaining: a bot takes the leaver's seat (see below) and the game continues; `room_updated` to survivors. If only bots would remain, the room is deleted instead; there are no survivors to notify |
| `add_bot`         | `expected_room_revision`: revision; `difficulty`: `"easy"` or `"hard"`            | Host and lobby only; fewer than four members; append a ready, disconnected bot named from the pool in Members and emit `room_updated`. Any other `difficulty` is `invalid_message`                                                                                                                                                                                                                                                                                                                                                                        |
| `remove_bot`      | `expected_room_revision`: revision; `player_id`: non-empty string                 | Host and lobby only; `player_id` must name a bot in the room; remove it, preserve the order of the rest, clear every human's readiness, and emit `room_updated`. Any other target (unknown, human, or the host) is `invalid_message`                                                                                                                                                                                                                                                                                                                      |
| `start_game`      | `expected_room_revision`: revision                                                | Host, unstarted room, exactly four members, all ready; initialize game in join-order seats and emit `game_started`                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `play`            | `game_id`: opaque string; `expected_game_revision`: revision; `cards`: Card array | Active game, correct game/revision/turn; valid owned selection under canonical rules; emit `state_updated` or winning `game_completed`                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `pass`            | `game_id`: opaque string; `expected_game_revision`: revision                      | Active game, correct game/revision/turn; legal pass under canonical rules; emit `state_updated`                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `request_rematch` | `game_id`: opaque string                                                          | Current game complete; mark acting member ready (a repeat is a successful no-op); when the fourth member is ready, start a new game in the same transaction and emit `game_started`; otherwise emit `room_updated`                                                                                                                                                                                                                                                                                                                                        |
| `return_to_lobby` | `game_id`: opaque string                                                          | Current game complete and the actor is the host (no consent from others); discard the game, keep members in order, rules and host, clear every human's readiness (bots stay ready), advance the room revision once, and emit `room_updated` with `started: false` and `game: null`; a repeat of the same `command_id` replays its outcome                                                                                                                                                                                                                 |
| `sync_state`      | none                                                                              | Valid authenticated membership; result then full `state_snapshot`; no revision precondition                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| `heartbeat`       | `payload`: non-empty string; no `command_id`                                      | Authenticated echo of the server heartbeat; not a command, so no result, revision change, retained outcome, or log line (see Heartbeat)                                                                                                                                                                                                                                                                                                                                                                                                                   |

Readiness and rules operations, departure, and start preserve the existing room policy. Joining does not reset others' readiness. Actual rule changes, departures other than a mid-game takeover, bot removals, and a host's `return_to_lobby` reset every human's readiness; bots are always ready and are never reset. A departure that leaves only bots deletes the room, so later registration against its code is `room_not_found` and the leaver's token is `invalid_session`; a room whose last member leaves with no bots present is kept, as before. Setting the existing ready/rules value is a successful no-op. No new join, start, or disconnect gameplay policy is introduced. The sole rule is `allow_triplets`, default false. Failed initialization preserves lobby state. Start requires four ready members; this contract adds no connected-member condition. Every successful start, including a rematch start, resets every human's readiness; once a game has started, `ready` means only readiness for a rematch. Rematch readiness cannot be withdrawn, is not cleared by presence changes, and is gated on `game_id` rather than room revision. The last unready member (bots count as ready, so the last human to request) starts the next game without the host and without regard to presence, with a fresh shuffle, new `game_id`, `game_revision` 1, the same seats, and the same rules. `set_ready`, `set_rules`, and `start_game` remain `room_started` after a start.

`play.cards` selects distinct, valid cards from the actor's hand, with length 1, 2, 3, or 5 and legality governed by [rules.md](rules.md), including disabled standalone triplets, opening card, combination strength, and passed-player restrictions. A player cannot pass while leading an empty trick. Invalid selection is `invalid_play`; illegal pass is `invalid_pass`.

A successful leave, in the lobby or after a start, invalidates membership immediately. Its private accepted result contains the canonical room code and post-departure room revision, with null game fields and error, before normally closing the departing connection (1000). Only remaining members receive the updated room state. A leave from an unfinished game while another human remains is a takeover: the leaver's member slot is replaced in place by a new bot with a new `player_id`, the next free pool name, `ready: true`, `connected: false`, and the `difficulty` of the first other bot in member order (`easy` if there is none). The game, `game_id`, `game_revision`, hands, and turn are unchanged, so the bot holds the leaver's cards and place in turn; survivors receive one `room_updated` with `started: true` and the current game, and the room revision advances once. The host moves to the earliest remaining human only if the leaver was host, and no one's readiness changes. The bot is an ordinary bot member afterwards, including for a rematch. A leave from a completed game discards it and returns the room to the lobby: survivors receive `started: false` and `game: null`, and the room accepts joins again. Membership invalidation ends retained command outcomes; the departed token cannot restore membership. Ordinary accepted mutations send the sender's private result before its resulting state event.

Each `commands.<type>` entry in the [fixtures](../tests/protocol/fixtures.json) is a complete valid shape for the corresponding command; fixtures demonstrate representation rather than an executable transaction sequence.

## Command results and errors

`command_result` is private to the requesting connection. It never replaces authoritative client state. All fields below are required in addition to `version: 2` and `type: "command_result"`:

| Field           | Type                         | Meaning                                                                               |
| --------------- | ---------------------------- | ------------------------------------------------------------------------------------- |
| `command_id`    | UUID string or null          | Accepted results require a string; rejected input that cannot be correlated uses null |
| `status`        | `"accepted"` or `"rejected"` | Terminal outcome                                                                      |
| `room_code`     | string or null               | Result's applicable public room context                                               |
| `room_revision` | revision or null             | Resulting applicable room revision                                                    |
| `game_id`       | string or null               | Result's applicable game context; null before game start                              |
| `game_revision` | revision or null             | Resulting applicable game revision; null before game start                            |
| `error`         | Error or null                | Accepted requires null; rejected requires Error                                       |

There is one Error shape across both transports: required `code` (one of the stable strings below), `message` (human-readable string), and `reason` (a string or `null`; see [Play rejection reasons](#play-rejection-reasons)). Copy may vary; clients branch on `code`. Messages never disclose credentials, private cards, or raw internal errors. Invalid-session results expose no room/private view and use null room/game context. WebSocket results have no HTTP status.

| Code                  | Meaning                                                                                                                                                                                                                                                       |
| --------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `invalid_message`     | Malformed JSON, duplicate keys, missing/unknown fields, wrong types, invalid UUID/ranges/enums/name, an `add_bot` `difficulty` other than `"easy"` or `"hard"`, a `remove_bot` target that is not a bot in the room, or other structural constraint violation |
| `unsupported_version` | Message version other than 2                                                                                                                                                                                                                                  |
| `unknown_command`     | Unsupported command discriminator for the transport                                                                                                                                                                                                           |
| `invalid_session`     | Authentication required or credential missing, malformed, unknown, revoked, expired-room, or invalidated by restart                                                                                                                                           |
| `room_not_found`      | Registration references an unknown room                                                                                                                                                                                                                       |
| `room_full`           | Registration or `add_bot` room already has four members                                                                                                                                                                                                       |
| `room_started`        | Join or lobby-only operation attempted after start                                                                                                                                                                                                            |
| `forbidden`           | Acting member lacks required host permission (including `add_bot` and `remove_bot`)                                                                                                                                                                           |
| `room_not_ready`      | Start requires exactly four ready members                                                                                                                                                                                                                     |
| `game_not_started`    | Game action requested before initialization                                                                                                                                                                                                                   |
| `game_complete`       | Play/pass attempted after completion                                                                                                                                                                                                                          |
| `game_not_complete`   | Rematch or return to the lobby requested before the current game is complete                                                                                                                                                                                  |
| `not_your_turn`       | Acting seat is not the current turn                                                                                                                                                                                                                           |
| `invalid_play`        | Card selection or play is illegal under canonical rules                                                                                                                                                                                                       |
| `invalid_pass`        | Pass is illegal under canonical rules                                                                                                                                                                                                                         |
| `stale_room_revision` | Lobby mutation's expected room revision does not match (never for `leave_room` in a started game)                                                                                                                                                             |
| `stale_game_revision` | Game action's expected game revision does not match                                                                                                                                                                                                           |
| `game_mismatch`       | Game ID is unknown or does not match the current game                                                                                                                                                                                                         |
| `command_id_conflict` | Retained mutation ID reused with different command content                                                                                                                                                                                                    |
| `internal_error`      | Internal failure with sanitized copy                                                                                                                                                                                                                          |

The complete examples `events.accepted`, `.accepted_lobby`, `.rejected`, and `.uncorrelated_error` in the [fixtures](../tests/protocol/fixtures.json) cover game/lobby results and nullable correlation. For example:

```json
{
  "version": 2,
  "type": "command_result",
  "command_id": null,
  "status": "rejected",
  "room_code": null,
  "room_revision": null,
  "game_id": null,
  "game_revision": null,
  "error": {
    "code": "invalid_message",
    "message": "The message is malformed.",
    "reason": null
  }
}
```

### Play rejection reasons

`error.reason` is required and nullable. It is set only when `code` is `invalid_play`; every other Error, including `invalid_pass` and every registration error, sends `"reason": null`. `message` is the same generic text for every `invalid_play`; the reason carries the cause. When several checks would fail, the reason is the first failing check in this order:

| Reason                      | Meaning                                                                                   |
| --------------------------- | ----------------------------------------------------------------------------------------- |
| `already_passed`            | The seat already passed in the current trick                                              |
| `invalid_card_count`        | The selection is not 1, 2, 3, or 5 cards                                                  |
| `triplets_disabled`         | The selection is a standalone triplet and the room's rules disable triplets               |
| `not_a_combination`         | The cards form no legal combination, including duplicate cards and invalid ranks or suits |
| `card_not_in_hand`          | A selected card is not in the actor's hand                                                |
| `missing_three_of_diamonds` | The opening play does not include the 3 of Diamonds                                       |
| `card_count_mismatch`       | The play has a different card count from the current play                                 |
| `does_not_beat`             | The play has the right card count but does not beat the current play                      |

Reasons may be added without a version bump. Clients must tolerate a missing or unknown `reason` on `invalid_play` and fall back to generic copy. A retained rejection replays with its original `reason`.

For structurally valid authenticated lobby mutations, errors take precedence in this order: `room_started` (never for `leave_room`), `forbidden` for host-only rules/bot/start commands, `stale_room_revision` (not for `leave_room` once a game has started, because bot moves advance the room revision; the field is still required), then `room_full` for `add_bot`, `invalid_message` for a `remove_bot` target that is not a bot member, or `room_not_ready` for start. Play/pass check `game_not_started`, `game_mismatch`, `stale_game_revision`, `game_complete`, `not_your_turn`, then `invalid_play` or `invalid_pass`. `request_rematch` checks `game_not_started`, `game_mismatch`, then `game_not_complete`; `return_to_lobby` checks the same three, then `forbidden` for a non-host. Internal failures use sanitized `internal_error`. A revision or game-ID mismatch sends the private rejected result followed by a current player-specific `state_snapshot`, without mutation.

Other well-formed command rejections keep the authenticated socket usable. Malformed or unknown authenticated application commands report structured errors without mutation. Unsupported version, binary, size, invalid-session, and replacement handling have the close semantics below.

## Complete player-specific state

Every state event has required `version: 2`, `type` from the table, and `state`: RoomState. These are complete replacements, not patches.

| `type`           | Occasion                                                                                                                                             |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| `state_snapshot` | Authentication, `sync_state`, duplicate replay, mismatch recovery                                                                                    |
| `room_updated`   | Changed lobby state or presence; accepted rematch readiness; the host's return to the lobby; a membership change in a started game (a seat takeover) |
| `game_started`   | Accepted initial start; the rematch start of a new game                                                                                              |
| `state_updated`  | Accepted play/pass, including trick reset                                                                                                            |
| `game_completed` | Winning play, final state                                                                                                                            |

The server also sends `heartbeat` messages (see Heartbeat); they carry no `state`, are not state events, and are never retained or replayed.

A mutation that changes visible state emits exactly one appropriate state event per recipient. A winning play emits `game_completed`, with no separate `state_updated` for that mutation; the readiness that starts a rematch emits `game_started`, with no separate `room_updated`. Successful no-ops neither advance revisions nor require a broadcast. Results precede resulting state events for the sender. State events are ordered by room revision within the valid membership and active connection; older snapshots/events never replace newer client state. A delayed old command result must never roll state back. A server-applied bot turn emits the same state event to each connected human, with no `command_result`.

RoomState fields are all required:

| Field            | Type              | Meaning                                                                |
| ---------------- | ----------------- | ---------------------------------------------------------------------- |
| `room_code`      | string            | Canonical public room code                                             |
| `host_id`        | string            | Public host player identity                                            |
| `self_player_id` | string            | Authenticated viewer identity                                          |
| `members`        | Member array      | Join order; array positions become fixed seats at start                |
| `rules`          | Rules             | Room rule selection                                                    |
| `started`        | boolean           | Whether game initialization occurred                                   |
| `room_revision`  | revision          | Current externally visible room/game revision                          |
| `game`           | GameState or null | Explicit null in lobby; complete viewer-specific game once initialized |

Member fields are required `player_id` (public opaque string), `display_name` (normalized string), `ready` (boolean), `connected` (boolean presence), `kind` (`"human"` or `"bot"`), `difficulty` (`"easy"` or `"hard"` for a bot, `null` for a human), and `stand_in` (boolean: `true` only while a bot plays for this disconnected human, otherwise `false`, always `false` for a bot). A bot is always `ready: true` and `connected: false`, takes the next seat in member order, and never becomes host. Bot names come from the ordered pool `Bot Ace`, `Bot King`, `Bot Queen`, `Bot Jack`: a new bot takes the first name no other bot in the room uses. Bot player IDs are opaque, like human ones. Rules has required `allow_triplets` (boolean). No other V0 settings exist. Lobby state invents no hands or hand counts.

GameState fields are all required:

| Field           | Type                       | Meaning                                                               |
| --------------- | -------------------------- | --------------------------------------------------------------------- |
| `game_id`       | opaque string              | Identity of this game                                                 |
| `game_revision` | revision                   | Accepted play/pass revision                                           |
| `seat`          | integer 0–3                | Viewer seat                                                           |
| `hand`          | Card array                 | Only viewer's remaining cards, preserving existing hand order         |
| `hand_counts`   | exactly four integers 0–13 | Remaining card counts indexed by seat                                 |
| `rules`         | Rules                      | Game rules fixed at initialization                                    |
| `turn`          | integer 0–3 or -1          | Current turn; -1 after completion                                     |
| `current_play`  | Combination                | Last/current public combination; empty trick uses type 0 and cards [] |
| `last_player`   | integer 0–3 or -1          | Last successful player; -1 before any play                            |
| `opening`       | boolean                    | Whether opening-play requirement still applies                        |
| `passed`        | exactly four booleans      | Passed flags indexed by seat                                          |
| `pass_count`    | integer 0–3                | Passes after most recent successful play                              |
| `complete`      | boolean                    | Game ended after first empty hand                                     |
| `winner`        | integer 0–3 or -1          | Winner; -1 before completion                                          |

A Combination has required `type` (numeric CombinationType) and `cards` (Card array). A Card has required numeric `rank` and `suit` from the tables below. State must preserve domain sentinels, trick-reset behavior, and game completion behavior; it does not calculate scores or placements.

Use safe player projections, never serialize full internal room/game snapshots. No state payload includes opponent hands, session tokens, or credential digests. Opponents' remaining cards stay hidden even after completion. Public current-play cards are visible to all recipients.

The [fixtures](../tests/protocol/fixtures.json) contain full examples at `events.lobby` (game null), `.room_updated`, `.game_started` (13-card own hand), `.move`, `.trick_reset` (empty current play), `.game_completed` (empty winner hand), and `.recovery` (presence changed). These exact fixture sections are the representative snapshots; their full bodies are intentionally kept in one shared file.

## Numeric enum mappings

These are the existing domain enum values, ascending in card comparison order. The rank numbers are wire enum values, not printed card labels.

| Rank value | Card label |
| ---------- | ---------- |
| 1          | 3          |
| 2          | 4          |
| 3          | 5          |
| 4          | 6          |
| 5          | 7          |
| 6          | 8          |
| 7          | 9          |
| 8          | 10         |
| 9          | Jack       |
| 10         | Queen      |
| 11         | King       |
| 12         | Ace        |
| 13         | 2          |

| Suit value | Suit     |
| ---------- | -------- |
| 1          | Diamonds |
| 2          | Clubs    |
| 3          | Hearts   |
| 4          | Spades   |

| Combination value | Type                                                              |
| ----------------- | ----------------------------------------------------------------- |
| 0                 | Empty/invalid combination; empty current play only in valid state |
| 1                 | Single                                                            |
| 2                 | Pair                                                              |
| 3                 | Standalone triplet                                                |
| 4                 | Straight                                                          |
| 5                 | Flush                                                             |
| 6                 | Full house                                                        |
| 7                 | Four of a kind                                                    |
| 8                 | Straight flush                                                    |

## Revisions, deduplication, and recovery

`room_revision` starts at 1 and advances once per transaction changing externally visible room/game state. `game_revision` starts at 1 on game start and advances once per accepted play/pass, including a trick reset or win. Presence changes advance only room revision. Rejections, duplicate retries, reads, and successful no-ops advance neither revision.

Lobby mutations require `expected_room_revision`; play/pass require `game_id` and `expected_game_revision`; `request_rematch` and `return_to_lobby` require `game_id` only. Authentication and recovery reads require neither expected revision. Play/pass are not gated on room revision: presence-only changes cannot invalidate a current game action. Unknown/mismatched game ID or stale expected revision rejects without mutation and sends a current player-specific snapshot for a valid authenticated membership.

For well-formed authenticated mutation commands, retain terminal accepted and rejected outcomes for the membership lifetime, including successful no-ops and sanitized `internal_error` outcomes, across transport loss, socket replacement, game start, and completion. Validate active membership/connection ownership before retained lookup. Resolve retained IDs before phase, permission, game identity, revision, turn, or legality checks. An identical retry returns its exact original command result, including original ID spelling and revision context, then a fresh full player-specific snapshot, without reapplying the mutation, broadcasting another mutation event, or advancing revisions. A retained rejection remains that rejection even if its original failure condition clears; revised intent requires a new ID.

Command IDs identify UUID values, so hexadecimal letter case is ignored. Compare validated typed command content: command type, the applicable expected revision, exact opaque game ID, and payload. JSON whitespace, object-key order, and equivalent decoded string encodings are insignificant. Card-array order remains significant. Reusing the ID with changed content returns only a private rejected `command_result` with `command_id_conflict`, the incoming ID spelling, and current room/game context. It sends no snapshot or mutation broadcast, preserves the original retained outcome, and leaves the socket usable.

Deduplication is scoped to membership and ends on invalidation or room removal; a successful leave does not make revoked membership replayable. It excludes anonymous registration, malformed/unauthenticated commands, and the authentication and `sync_state` reads. History is process-local and retains compact intent/result data rather than historical snapshots or credentials. There is no TTL, eviction, or capacity limit: memory grows with the number and size of distinct mutation IDs until departure or room removal, including idle expiration. Restart loses the history along with rooms and membership.

After a transport failure, reconnect and authenticate with the stored token. Wait for the correlated accepted result and authoritative snapshot, replace stale local state, then resend any uncertain pending authenticated mutation unchanged with its original ID. New intent requires a new ID. A valid new connection replaces and disables the old connection for that membership; only the active connection participates in current ordering and command access. Restoration reuses the same room/player slot and does not join again or change readiness, host, rules, or gameplay. Presence is separately observable.

Missing, malformed, unknown, revoked, expired-room, and restart-invalidated credentials share the single `invalid_session` category with no membership disclosure. This includes an absent, empty, or non-string `session_token` during `authenticate`, taking precedence over the general `invalid_message` field-validation category. The valid authentication shape still requires a string `session_token`. Send the private rejected result (null correlation if unavailable), expose no room/private state, and close 4003. The client requires explicit registration; it must not silently create/join another player. Recovery works only while the owning server process retains the room and membership. Server restart loses that process-local state.

| Close code | Meaning                                                              | Client behavior                                    |
| ---------- | -------------------------------------------------------------------- | -------------------------------------------------- |
| 1001       | Service shutdown                                                     | Reconnect only to a running service                |
| 1013       | Pending output queue overflow                                        | Retry after transport recovery                     |
| 1000       | Normal departure after successful `leave_room`                       | Membership ended; no restoration with old token    |
| 1003       | Binary/unsupported data                                              | Correct transport input before reconnecting        |
| 1009       | Message exceeds 16 KiB                                               | Correct message size                               |
| 4001       | Connection replaced by another valid connection                      | Stop automatic reconnecting on replaced connection |
| 4002       | Unsupported application version                                      | Require compatible protocol                        |
| 4003       | Invalid session, preauthentication denial, or authentication timeout | Explicit registration required                     |

Each application write has a five-second deadline; pending output is FIFO and bounded to 32 messages. Overflow disconnects only that client and attempts close 1013; stalled network I/O cannot hold authoritative state locks or block healthy clients.

Shutdown stops admission and application work, sends close 1001 to authenticated and anonymous sockets, allows at most one second for close handshakes, then force-closes unresponsive peers. HTTP draining and connection cleanup run concurrently inside the service's five-second budget, and completion waits for connection workers. Force-closing unresponsive peers is expected; cleanup failures remain service errors. Unexpected serving failure also forces connection cleanup. A once-a-minute sweep removes a room that has had no connected member for 30 minutes in a lobby, 2 hours during a game, or 15 minutes after a finished game (no rematch started). The idle period starts at room creation, a successful join, or when the last connected member disconnects or leaves; a reconnect or join before the timeout keeps the room and restarts the period later. Bots are never connected, so they do not keep a room alive; a room whose humans are all disconnected is idle however many bots it has, and its logged member count includes bots. A room with a connected member is never removed. Removal revokes all credentials and releases command history, so a later `authenticate` fails as `invalid_session` (4003) and registration against the code fails as `room_not_found`, as for any removed room. Each removal logs `room expired` with room code, state, member count, and idle seconds only. The disconnect gameplay policy is to wait, then stand in: the server never skips or auto-passes a disconnected human before a stand-in starts, and bots keep taking their turns while humans are away, so the game advances through bot turns and then stops at a human's turn. From there the game state and `game_revision` stay unchanged until that human returns, a stand-in starts, or the room expires after 2 hours with nobody connected; only presence (and with it `room_revision`) changes. A stand-in starts when the disconnected human has been on turn for 60 seconds (counted from the later of the turn reaching them and their disconnect) in an unfinished game with at least one other human connected; the wait is cancelled, or never starts, if they reconnect, the turn moves on, no other human is connected, the game completes, or they leave. The server then sets that member's `stand_in` to `true`, advancing the room revision once and sending each connected human one `room_updated`, and plays their turns as a bot of the first bot's difficulty in member order (`easy` if there is none), each after the bot delay with no further wait. The member, `player_id`, token, seat and hand are unchanged, and a stand-in never marks the member ready for a rematch. An accepted `authenticate` for a stand-in member sets `stand_in` to `false` and `connected` to `true` in one revision, cancels a stand-in move that has not yet been applied, and sends the others one `room_updated`; the returning human then plays the turn, and a move already applied stands. An active stand-in pauses while no human is connected, cancelling its unapplied move, and resumes at the bot delay when a human authenticates. A leave by another member puts a bot in that member's seat (see `leave_room`) but does not advance the game. A bot win while every human is away makes the room finished, so it expires after 15 minutes instead.

## Heartbeat

The server detects a dead client with a JSON heartbeat, not WebSocket protocol Ping/Pong: a proxy such as Cloudflare answers protocol Pings itself, so a Pong proves nothing about the browser. The server sends no protocol Pings and handles no Pongs.

| Direction       | Shape                                                          |
| --------------- | -------------------------------------------------------------- |
| Server → client | `{"version":2,"type":"heartbeat","payload":"<opaque string>"}` |
| Client → server | `{"version":2,"type":"heartbeat","payload":"<same string>"}`   |

- After authentication, the server sends a heartbeat every 20 seconds, but only when none is outstanding. The payload is an opaque non-empty string that is fresh for each heartbeat; clients must not interpret it. A heartbeat goes through the same FIFO output queue as every other message and counts toward its 32-message bound.
- The client answers each heartbeat immediately from its message handler with an echo carrying the identical payload. The echo has exactly the keys `version`, `type`, and `payload`, and no `command_id`. It is not a command: it gets no `command_result`, changes no revision, is not retained or deduplicated, and writes no log line. The client does not deliver heartbeats to the UI.
- Only an echo with the outstanding payload received within 10 seconds of the send satisfies the check. Application traffic, other payloads, late echoes, and echoes with nothing outstanding do not, and are otherwise ignored.
- If no matching echo arrives in time, the server closes the connection with 1001, logs `connection closed` with `reason=heartbeat_timeout`, and publishes the presence change as for any disconnect. A dead client is therefore noticed within 30 seconds.
- Validation follows the usual precedence. An unauthenticated heartbeat is `invalid_session` and closes 4003; a version other than 2 is `unsupported_version` and closes 4002. A malformed echo (missing, non-string, or empty `payload`, or any extra key including `command_id`) gets a rejected `invalid_message` result, correlated only by a valid `command_id` if one is present and `null` otherwise, and the socket stays open.

## Browser client recovery

After the first ready, the same client instance recovers from connection loss without a page reload and reports status `reconnecting` while it does. It keeps the last room state and never calls registration; every attempt authenticates with the stored token and becomes ready only after the accepted result and a state snapshot, which replaces the stale state.

- **Retry:** close 1001, 1013, and any unclassified code (such as 1006) are retried after 0.5 s, 1 s, 2 s, 4 s, 8 s, then every 10 s, each wait scaled by a random factor between 0.8 and 1.2. Retrying never gives up while the page is visible and pauses while it is hidden. The client does not close its socket when the page is hidden.
- **Resume triggers:** the page becoming visible, `pageshow`, and `online` start an attempt at once and reset the backoff when the client is waiting to retry. They are ignored while an attempt is in flight.
- **Dead-socket probe:** on a ready connection, the same triggers, a sent command with no result for 5 s, or 30 s with no frame of any kind from the current socket (heartbeats count, and every frame restarts that timer; it runs only while ready), make the client send `sync_state`. If no frame arrives within 5 s, the client abandons that socket, ignores anything it still reports, and reconnects at once.
- **Re-send:** every mutation (`set_ready`, `set_rules`, `start_game`, `leave_room`, `play`, `pass`, `request_rematch`, `return_to_lobby`) without a result is re-sent unchanged, with its original `command_id` and in its original order, after the client is ready again. A stale re-send gets the usual rejection, not a second play.
- **Close codes:** 4001 (replaced), 4002 (incompatible), 1003 and 1009 (protocol error), and 1000 (membership ended) are terminal and not retried. The first 4003 after a ready connection is retried once, since it also covers an authentication timeout on a slow network; a second consecutive 4003 is terminal.
- **UI:** while reconnecting, the board or lobby stays visible with a "Reconnecting…" strip and Play, Pass, Rematch, Back to lobby, and the lobby controls are disabled; card selection is kept and the strip leaves silently on recovery. After 60 s of continuous reconnecting the strip adds **Try again** (an immediate attempt) and **Start over**, while retrying continues. Close 4002 shows "This app is out of date. Reload to update." with **Reload**; a terminal 4003 shows "This game is no longer available" with **Start over**.

## Invalid examples and proof boundary

The `invalid` array in the [shared fixtures](../tests/protocol/fixtures.json) preserves original message strings, transport, expected error code, and nullable close code. It includes malformed JSON, duplicate keys, missing/unknown fields, an invalid registration name, unsupported version/type, invalid-session handling, and binary input. Live transport also enforces UUID syntax, numeric enum/range validation, and complete-message size limits including fragmented input. The existing game engine enforces domain card-selection legality after structural validation. As a separate prose example, a `pass` without `expected_game_revision` is `invalid_message`; that example is not in the fixture array. The array does include a valid-shaped command with `version: 1`, which is `unsupported_version` with close 4002. These fixtures specify expected outcomes; separate live tests exercise transport enforcement.

`make protocol-check` compiles real shared JSON literals against TypeScript unions with negative assignability cases. `cd tests && go test ./backend/protocol` checks complete Go serialization against those fixtures, enum bindings, explicit nulls/empty arrays/sentinels, and complete-payload private-card/credential safety. `make verify` includes these checks alongside repository checks. The representation checks do not prove execution. `cd tests && go test ./backend/rooms ./backend/live ./backend/service ./backend/httpapi` additionally proves manager metadata/revisions, live authentication and recovery, privacy, replacement, presence, validation, origin admission, heartbeat, slow-client isolation, and service shutdown against real manager/network boundaries. The development proxy has separate smoke verification. Live mutation tests additionally prove all seven command types, atomic revision preconditions, rejection precedence, no-ops, result/event ordering, trick reset, winning completion, recipient privacy, departure result-before-close, and mutation-before-overflow-cleanup ordering. Retained-outcome tests additionally prove accepted/rejected/no-op replay, sanitized internal failures without repeating providers, typed equality/conflicts, membership isolation and invalidation, reconnect/replacement, double submissions, concurrent ID resolution, and recovery after uncertain delivery.
