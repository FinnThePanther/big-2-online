# Big 2 V0 Rules

This document is the canonical V0 rules contract. Code and tests must follow it. A rules change requires an explicit update to this document.

DEV-73 is the source of the V0 rules recorded here.

## Scope

V0 supports exactly four players and one 52-card deck. Do not use jokers. Deal 13 cards to each player.

Turns follow a fixed seat order. After the fourth seat, play returns to the first seat.

V0 uses the `allow_triplets` setting for standalone triplets. It does not calculate scores after a player wins.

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

Use this sequence order from highest to lowest:

1. 2-3-4-5-6
2. A-K-Q-J-10
3. K-Q-J-10-9
4. Continue downward in sequence.
5. A-2-3-4-5 is the lowest valid sequence.

These sequences are not valid:

- 2-A-K-Q-J
- 3-2-A-K-Q
- 4-3-2-A-K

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

- **Straight:** First compare the rank sequence using the order listed under [Straight](#straight). If both use the same sequence, compare the suit of the highest-ranked card in that sequence. For this tie-break, use the rank order in [Rank order](#rank-order). The highest-ranked card in both 2-3-4-5-6 and A-2-3-4-5 is the 2. The higher suit wins.
- **Flush:** Compare cards from highest to lowest. Compare rank first and suit second until one flush is higher.
- **Full house:** Compare the rank of the three matching cards.
- **Four of a kind:** Compare the rank of the four matching cards. The fifth card does not set the hand rank.
- **Straight flush:** Use the straight rule above, including its tie-break card and suit order.

## Turn flow

When a trick is empty, its lead player must play a legal combination. The lead player cannot pass.

After a play, each active player can play a higher legal play or pass. Follow the fixed seat order. A player who passes cannot play again in the current trick. A player who passed earlier may pass again after another player makes a successful play.

For the first play of the game, use the opening-play rule: the play must contain the 3 of Diamonds. After a trick resets, the leader can play any legal combination.

## Passing

A player can pass after another player has made a play. A player cannot pass when leading an empty trick.

After a player passes, that player cannot play again in the same trick. If another player later makes a successful play, a player who passed earlier may pass again. That pass counts after the latest successful play.

## Trick reset

After a successful play, reset the pass count to zero. Only passes made after the most recent successful play count toward ending the trick. Earlier passes do not carry forward after another player makes a successful play.

The trick ends after every other active player passes after the most recent successful play. For example:

```text
A plays
B passes
C plays higher
D passes
A passes
B passes
The trick ends.
C leads the next trick.
```

B's first pass does not count after C's successful play.

The player who made the last successful play leads the new trick. The new trick has no combination restriction. Its leader can play any legal combination.

## Winning the game

A player wins immediately after making a legal play that leaves no cards in that player's hand. The game ends when the first player has no cards.

V0 does not calculate scores after the first player wins. DEV-73 defines no further placements after the game ends.

If a player leaves a room after its game has started and before the game ends, a bot takes that player's seat. The bot keeps the player's cards and place in the turn order, and the game continues. If only bots would remain, the room closes instead. If a player leaves after the game has ended, the room returns to the lobby with the remaining players.

If it is the turn of a player who has been disconnected, while another player is connected, and that player has not reconnected within 60 seconds, a bot plays for them until they reconnect. The player keeps their seat and cards and plays again as soon as they reconnect.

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
