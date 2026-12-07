# Big 2 V0 Rules

This document is the canonical V0 rules contract. Code and tests must follow it. A rules change requires an explicit update to this document.

DEV-73 is the source of the V0 rules recorded here.

## Scope

V0 supports exactly four players and one 52-card deck. Do not use jokers. Deal 13 cards to each player.

Turns follow a fixed seat order. After the fourth seat, play returns to the first seat.

V0 uses the `allow_triplets` setting for standalone triplets. It records finish placements from 1st to 4th and does not calculate scores after the game ends.

## Card order

### Rank order

Ranks go from highest to lowest:

1. 2
2. Ace
3. King
4. Queen
5. Jack
6. 10
7. 9
8. 8
9. 7
10. 6
11. 5
12. 4
13. 3

Compare rank first. The 3 of Diamonds is the lowest card.

### Suit order

Suits go from highest to lowest:

1. Spades
2. Hearts
3. Clubs
4. Diamonds

If two cards have the same rank, compare their suits.

## Game setup

Use exactly four players and four fixed seats. Assign players to seats in join order: the first player to join is seat 0, then seat 1, seat 2, and seat 3.

Use one standard 52-card deck with no jokers. Shuffle the deck before each game. Normal games use a shuffled deck. Tests may use a fixed deck order or a deterministic seed.

Deal one card at a time, starting with seat 0, then seat 1, seat 2, and seat 3. After seat 3, return to seat 0. Repeat this order until each player has 13 cards.

## Starting player and opening play

The player who holds the 3 of Diamonds starts the game.

The first play must contain the 3 of Diamonds. It can be any legal combination that contains that card.

## Legal plays

### Single

A single is one card.

### Pair

A pair is two cards of the same rank.

### Triplet

A triplet is three cards of the same rank. A standalone triplet is legal only when `allow_triplets` is enabled. See [Standalone triplets](#standalone-triplets).

### Five-card hands

A five-card hand must match one of these types.

#### Straight

A straight is five cards in a valid rank sequence. The cards must not all have the same suit.

A valid rank sequence is five consecutive ranks in the [Rank order](#rank-order). A sequence does not wrap past the 2. Use this sequence order from highest to lowest:

1. 2-A-K-Q-J
2. A-K-Q-J-10
3. K-Q-J-10-9
4. Continue downward in sequence.
5. 7-6-5-4-3 is the lowest valid sequence.

These sequences are not valid:

- 3-2-A-K-Q
- 4-3-2-A-K
- 5-4-3-2-A
- 6-5-4-3-2

#### Flush

A flush is five cards of the same suit that are not in sequence.

#### Full house

A full house is three cards of one rank and two cards of another rank.

#### Four of a kind

Four of a kind is four cards of one rank and one other card. The fifth card does not set the hand rank.

#### Straight flush

A straight flush is five cards in a valid rank sequence and one suit. Use the straight sequence rules above.

## Comparing plays

A play must have the same number of cards as the current play. Singles can beat only singles. Pairs can beat only pairs. Triplets can beat only triplets. Any five-card hand can beat a weaker five-card hand.

Five-card types go from weakest to strongest:

1. Straight
2. Flush
3. Full house
4. Four of a kind
5. Straight flush

### Singles

Compare rank first. If ranks match, compare suit.

### Pairs

Compare the pair rank. If ranks match, compare the highest suit in each pair.

### Triplets

Compare the triplet rank.

### Five-card hands

Compare the five-card type first. If both hands have the same type, use that type's rule:

- **Straight:** First compare the rank sequence using the order listed under [Straight](#straight). If both use the same sequence, compare the suit of the highest-ranked card in that sequence. The higher suit wins.
- **Flush:** Compare cards from highest to lowest. Compare rank first and suit second until one flush is higher.
- **Full house:** Compare the rank of the three matching cards.
- **Four of a kind:** Compare the rank of the four matching cards. The fifth card does not set the hand rank.
- **Straight flush:** Use the straight rule above, including its tie-break card and suit order.

## Turn flow

When a trick is empty, its lead player must play a legal combination. The lead player cannot pass.

After a play, each remaining active player (a player who still holds at least one card) can play a higher legal play or pass. Follow the fixed seat order. A player who passes is out of the current trick, and turns skip that player until the trick resets. Turns also skip players who have already emptied their hands.

For the first play of the game, use the opening-play rule: the play must contain the 3 of Diamonds. After a trick resets, the leader can play any legal combination.

## Passing

A player can pass after another player has made a play. A player cannot pass when leading an empty trick.

A pass lasts until the trick resets. After a player passes, that player gets no more turns in the same trick, even if another player later makes a successful play.

## Trick reset

The trick ends when every remaining active player except the one who made the last successful play has passed. For example:

```text
A plays
B passes
C plays higher
D passes
A passes
The trick ends.
C leads the next trick.
```

B passed earlier in the trick, so B's turn is skipped.

When a player empties their hand in 1st or 2nd place, the current trick continues so remaining active players who have not passed can beat that play or pass. If all remaining active players pass, the trick ends and the next active seat clockwise after the player who made the last successful play leads the new trick.

If a play leaves no other active player who can respond in the current trick (because every other active player already passed earlier in that trick), the trick resets immediately. The player who just played leads the new trick if they still hold cards; otherwise the next active seat clockwise leads.

When the player who made the last successful play still holds cards, that player leads the new trick. The new trick has no combination restriction. Its leader can play any legal combination.

## Winning the game

A player finishes as soon as a legal play leaves no cards in that player's hand. The first player to empty their hand finishes 1st (the winner), the second finishes 2nd, and the third finishes 3rd.

The game ends immediately when the third player empties their hand. The sole remaining player holding cards takes 4th place.

V0 does not calculate scores after the game ends.

If a player leaves a room after its game has started and before the game ends, a bot takes that player's seat. The bot keeps the player's cards, placement, and place in the turn order, and the game continues. If only bots would remain, the room closes instead. If a player leaves after the game has ended, the room returns to the lobby with the remaining players.

If every remaining active seat is a bot (for example, after the human finishes in solo practice), the server finishes the remaining bot turns immediately to determine the final placements. A disconnected human with a stand-in bot still counts as a human seat and keeps normal turn pacing so they can reconnect.

If it is the turn of a player who has been disconnected, while another player is connected, and that player has not reconnected within 60 seconds, a bot plays for them until they reconnect. The player keeps their seat and cards and plays again as soon as they reconnect. Finished players never receive a turn and never trigger a stand-in.

## V0 rule settings

### Standalone triplets

`allow_triplets` is the only V0 rule setting. Its default value is `false`.

- When `allow_triplets` is `false`, a standalone three-card triplet is not legal.
- When `allow_triplets` is `true`, a standalone three-card triplet is legal.
- This setting does not affect full houses. A full house remains legal when `allow_triplets` is `false`.
- To compare two standalone triplets, compare their ranks.

## Unsupported rule variations

V0 does not support:

- Two-player or three-player games.
- Two-pair plays or four-card plays.
- Jokers.
- A different rank order.
- A different suit order.
- A different opening card.
- Re-entering a trick after passing.
- Alternate straight sequences or straight ranking.
- Disabling flushes.
- Four of a kind without a fifth card.
- Special plays that beat combinations with a different card count.
- Dragon or other instant-win hands.
- Match scoring or gambling rules.
- Rule settings other than `allow_triplets`.
