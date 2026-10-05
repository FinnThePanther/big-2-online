# UI Design Principles

This document defines the product-level UI rules for Big 2 Online. It says what the UI must achieve. It does not define exact colors, fonts, spacing values, sizes, positions, or component structures.

How game actions and state changes must feel is defined in [game-feel.md](game-feel.md). The required process for UI work is defined in [workflow.md](workflow.md).

A rules change requires an explicit update to this document.

## Scope

The rules are in two groups:

- **Baseline rules** apply to every screen in the app.
- **Game-board rules** apply to the active game. The active game includes the game-complete state.

## Baseline rules

These rules apply to every screen.

- Big 2 Online must feel like a mobile card game, not like a responsive website.
- Portrait phones are the main design target for V0. Optimize for portrait play before landscape, tablet, or desktop layouts.
- Important controls must work well with touch. They must be comfortable to reach and to use on a touch screen.
- Required actions must not depend on hover.
- Important state must not use color as its only signal.
- The layout must respect device safe areas.
- Interactive controls and cards must have accessible labels where appropriate.

## Game-board rules

These rules apply to the active game.

- During play, the screen is the game board.
- The local hand is the main visual anchor.
- The current trick is the main center focus.
- Opponents must stay easy to identify. They must not take attention away from the local hand and the current trick.
- Active play must avoid normal dashboard-style web UI. Do not use persistent navigation bars, dashboard panels, large content cards, or similar web application patterns unless gameplay needs them.
- The active game must avoid normal document scrolling on the reference viewport. The reference viewport is defined in [workflow.md](workflow.md#reference-viewport).

### State at a glance

During the active game, the player must be able to understand this state at a glance:

- Whose turn it is.
- The current play.
- The local player's selected cards.
- Each opponent's remaining card count.
- Which players have passed, when that matters.
- Whether Play or Pass is available.
- Whether the game is reconnecting or waiting for a disconnected player.

### Interaction model

V0 uses simple touch-first controls:

- Tap a card to select it.
- Tap a selected card again to clear its selection.
- Use explicit Play and Pass controls to act.

### Connection state

Show reconnection and disconnected-player state without replacing the main game experience. The game board stays visible.
