import assert from "node:assert/strict";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const directory = dirname(fileURLToPath(import.meta.url));
const root = resolve(directory, "../..");
const fixtures = JSON.parse(
  await readFile(join(directory, "fixtures.json"), "utf8"),
);
const types = resolve(root, "frontend/src/protocol/types");
const compiler = resolve(root, "frontend/node_modules/typescript/bin/tsc");

const requestTypes = {
  create_room: "CreateRoomRequest",
  join_room: "JoinRoomRequest",
  create_practice_room: "CreatePracticeRoomRequest",
};
const telegramRequestTypes = {
  telegram_session: "TelegramSessionRequest",
  telegram_create_room: "TelegramCreateRoomRequest",
  telegram_join_room: "TelegramJoinRoomRequest",
  telegram_create_practice_room: "TelegramCreatePracticeRoomRequest",
  telegram_leave_room: "TelegramLeaveRoomRequest",
  telegram_prepare_invite: "TelegramPrepareInviteRequest",
};
const telegramResponseTypes = {
  telegram_session_active: "TelegramSessionResponse",
  telegram_session_empty: "TelegramSessionResponse",
  telegram_create_room: "RegistrationResponse",
  telegram_join_room: "RegistrationResponse",
  telegram_create_practice_room: "RegistrationResponse",
  telegram_leave_room: "CommandResult",
  telegram_prepare_invite: "TelegramPrepareInviteResponse",
};
const commandTypes = {
  authenticate: "AuthenticateCommand",
  set_ready: "SetReadyCommand",
  set_rules: "SetRulesCommand",
  leave_room: "LeaveRoomCommand",
  start_game: "StartGameCommand",
  play: "PlayCommand",
  pass: "PassCommand",
  request_rematch: "RequestRematchCommand",
  return_to_lobby: "ReturnToLobbyCommand",
  rematch_with_difficulty: "RematchWithDifficultyCommand",
  add_bot: "AddBotCommand",
  remove_bot: "RemoveBotCommand",
  sync_state: "SyncStateCommand",
  heartbeat: "HeartbeatMessage",
};
assert.deepEqual(
  Object.keys(fixtures.registration_requests).sort(),
  Object.keys(requestTypes).sort(),
);
assert.deepEqual(
  Object.keys(fixtures.commands).sort(),
  Object.keys(commandTypes).sort(),
);
assert.deepEqual(
  Object.keys(fixtures.registration_responses).sort(),
  Object.keys(requestTypes).sort(),
);
assert.deepEqual(
  Object.keys(fixtures.telegram_requests).sort(),
  Object.keys(telegramRequestTypes).sort(),
);
assert.deepEqual(
  Object.keys(fixtures.telegram_responses).sort(),
  Object.keys(telegramResponseTypes).sort(),
);

const importedTypes = [
  ...Object.values(requestTypes),
  ...Object.values(telegramRequestTypes),
  ...Object.values(commandTypes),
  "RegistrationRequest",
  "TelegramRequest",
  "RegistrationResponse",
  "TelegramSessionResponse",
  "TelegramPrepareInviteResponse",
  "ClientCommand",
  "CommandResult",
  "StateEvent",
  "ServerEvent",
  "Card",
  "Member",
  "GameState",
  "Rank",
  "Suit",
  "CombinationType",
];
const source = [
  `import type { ${importedTypes.join(", ")} } from ${JSON.stringify(types)}`,
];
let messageCount = 0;
function checkLiteral(name, message, type, union) {
  // Embedding the literal preserves every required field and discriminator.
  // An imported JSON value with a type assertion would bypass this proof.
  source.push(`const ${name} = ${JSON.stringify(message)} satisfies ${type}`);
  if (union) source.push(`${name} satisfies ${union}`);
  messageCount++;
}
for (const [name, message] of Object.entries(fixtures.registration_requests)) {
  checkLiteral(
    `request_${name}`,
    message,
    requestTypes[name],
    "RegistrationRequest",
  );
}
for (const [name, message] of Object.entries(fixtures.commands)) {
  // The echo is a client message but not a command: it has no command_id.
  checkLiteral(
    `command_${name}`,
    message,
    commandTypes[name],
    name === "heartbeat" ? undefined : "ClientCommand",
  );
}
for (const [name, message] of Object.entries(fixtures.registration_responses)) {
  checkLiteral(`response_${name}`, message, "RegistrationResponse");
}
for (const [name, message] of Object.entries(fixtures.telegram_requests)) {
  checkLiteral(
    `telegram_request_${name}`,
    message,
    telegramRequestTypes[name],
    "TelegramRequest",
  );
}
for (const [name, message] of Object.entries(fixtures.telegram_responses)) {
  checkLiteral(
    `telegram_response_${name}`,
    message,
    telegramResponseTypes[name],
  );
}
const stateDiscriminators = new Set();
for (const [name, message] of Object.entries(fixtures.events)) {
  const type =
    message.type === "command_result"
      ? "CommandResult"
      : message.type === "heartbeat"
        ? "HeartbeatMessage"
        : "StateEvent";
  if (type === "StateEvent") stateDiscriminators.add(message.type);
  checkLiteral(`event_${name}`, message, type, "ServerEvent");
}
assert.deepEqual(
  [...stateDiscriminators].sort(),
  [
    "state_snapshot",
    "room_updated",
    "game_started",
    "state_updated",
    "game_completed",
  ].sort(),
);
// These are representation values; no UUID, revision-range or runtime validator
// is implied by assignability. Invalid raw fixtures remain documentation only.
source.push(
  "const wireRanks = [1,2,3,4,5,6,7,8,9,10,11,12,13] satisfies readonly Rank[]",
);
source.push("const wireSuits = [1,2,3,4] satisfies readonly Suit[]");
source.push(
  "const wireCombinationTypes = [0,1,2,3,4,5,6,7,8] satisfies readonly CombinationType[]",
);

const negativeCases = [
  [
    "another command cannot supply acting identity",
    { ...fixtures.commands.pass, player_id: "player-b" },
    "ClientCommand",
  ],
  [
    "card rank outside the domain enum is rejected",
    { rank: 14, suit: 1 },
    "Card",
  ],
  [
    "a bot can only be added at a difficulty the server supports",
    { ...fixtures.commands.add_bot, difficulty: "medium" },
    "AddBotCommand",
  ],
  [
    "a member must state its difficulty, null for a human",
    {
      player_id: "player-a",
      display_name: "Ada",
      ready: false,
      connected: true,
      kind: "human",
    },
    "Member",
  ],
  [
    "seat counts require exactly four entries",
    [13, 13, 13],
    "GameState['hand_counts']",
  ],
  [
    "an accepted result cannot carry an error",
    {
      ...fixtures.events.accepted,
      error: { code: "invalid_play", message: "Rejected.", reason: null },
    },
    "CommandResult",
  ],
  [
    "an error must state its reason, null when there is none",
    { code: "invalid_play", message: "Rejected." },
    "NonNullable<CommandResult['error']>",
  ],
  [
    "telegram room creation cannot supply a display_name override",
    {
      ...fixtures.telegram_requests.telegram_create_room,
      display_name: "Custom",
    },
    "TelegramRequest",
  ],
  [
    "telegram session response cannot mix null and non-null seat fields",
    {
      ...fixtures.telegram_responses.telegram_session_empty,
      room_code: "ABCDEF",
    },
    "TelegramSessionResponse",
  ],
];
for (const [index, [reason, message, type]] of negativeCases.entries()) {
  source.push(`// @ts-expect-error ${reason}`);
  source.push(
    `const negative_${index} = ${JSON.stringify(message)} satisfies ${type}`,
  );
}

let temporaryDirectory;
try {
  temporaryDirectory = await mkdtemp(join(tmpdir(), "big2-protocol-contract-"));
  const temporarySource = join(temporaryDirectory, "contract.ts");
  await writeFile(temporarySource, `${source.join("\n")}\n`);
  const result = spawnSync(
    process.execPath,
    [
      compiler,
      "--noEmit",
      "--strict",
      "--skipLibCheck",
      "--target",
      "ES2022",
      "--module",
      "ESNext",
      "--moduleResolution",
      "bundler",
      temporarySource,
    ],
    { cwd: root, stdio: "inherit" },
  );
  if (result.error) throw result.error;
  if (result.signal)
    throw new Error(`TypeScript compiler terminated by ${result.signal}`);
  process.exitCode = result.status ?? 1;
  if (result.status === 0) {
    console.log(
      `Protocol contract: ${messageCount} shared literals and ${negativeCases.length} negative type cases passed.`,
    );
  }
} finally {
  if (temporaryDirectory)
    await rm(temporaryDirectory, { recursive: true, force: true });
}
