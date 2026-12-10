# Game Feel

This document defines how game actions and state changes must feel in Big 2 Online. It does not define exact animation durations, easing, or implementation techniques. A later issue can add those when it needs them.

Product-level UI rules are defined in [principles.md](principles.md). The required process for UI work is defined in [workflow.md](workflow.md).

A rules change requires an explicit update to this document.

## Scope

These rules apply to the active game, as defined in [principles.md](principles.md#scope).

## Feedback

- Player actions must give immediate visual feedback.
- Selected cards must have a clear visual position. When practical, a selected card visibly moves from its normal position in the hand.
- Turn changes must be easy to notice.

## Motion

- Motion must help explain a state change. It shows the player what changed and why.
- Decorative motion is not required. Do not add motion that communicates no game state.
- Played cards must keep spatial continuity when practical. A played card moves from the player's hand toward the current play area.
- Remaining cards must reflow after a successful play. The hand visibly closes the gap that the played cards leave.
- Trick changes must use a clear visual transition.

## Server authority

- The server remains the source of truth.
- Local motion must not create a second game state. Animations, temporary visual feedback, and local interaction state must not become a separate version of authoritative game state.
- A play must not appear permanently accepted until the server accepts it.
- When local visuals and server-confirmed state disagree, the server-confirmed state wins.

## Reduced motion

- The UI must support reduced-motion preferences.
- The game must remain understandable when nonessential motion is reduced or removed. State changes that motion normally explains must still be visible without it.

## V0 non-goals

V0 does not require sound, haptics, or drag-to-play on the standalone web client.

Telegram Mini App builds add optional native haptic feedback on supported clients. Haptics fire on card selection, accepted plays and passes, rejected or unsent plays and passes, and 1st-place wins. Server authority and standalone web behavior stay unchanged.
