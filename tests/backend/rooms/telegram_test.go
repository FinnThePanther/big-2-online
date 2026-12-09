package rooms_test

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/rooms"
)

func telegramManager(now *time.Time) *rooms.Manager {
	opts := rooms.Options{
		NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil },
	}
	if now != nil {
		opts.Now = func() time.Time { return *now }
	}
	return rooms.New(opts)
}

// finishGame plays a deterministic cards.NewDeck() game to completion by having
// seats 0, 1, and 2 empty their suits with flushes, a pair, and a single.
func finishGame(t *testing.T, m *rooms.Manager, roomCode string, claims []rooms.Connection) {
	t.Helper()
	handChunks := [][]cards.Rank{
		{cards.Three, cards.Four, cards.Five, cards.Six, cards.Seven},
		{cards.Eight, cards.Nine, cards.Ten, cards.Jack, cards.Queen},
		{cards.King},
		{cards.Ace},
		{cards.Two},
	}
	suits := []cards.Suit{cards.Diamonds, cards.Clubs, cards.Hearts}
	for seat, suit := range suits {
		for ci, chunk := range handChunks {
			snap, err := m.Lookup(roomCode)
			must(t, err)
			playCards := make([]cards.Card, len(chunk))
			for i, r := range chunk {
				playCards[i] = cards.Card{Rank: r, Suit: suit}
			}
			cmd := rooms.Command{
				Kind:                 rooms.Play,
				GameID:               snap.GameID,
				ExpectedGameRevision: snap.GameRevision,
				Cards:                playCards,
			}
			if claims[seat] != (rooms.Connection{}) {
				_, err = m.Execute(claims[seat], cmd)
			} else {
				_, err = m.ExecuteBot(roomCode, snap.Members[seat].ID, cmd)
			}
			must(t, err)
			if seat == 2 && ci == len(handChunks)-1 {
				break
			}
			for other := seat + 1; other < 4; other++ {
				snap, err := m.Lookup(roomCode)
				must(t, err)
				pass := rooms.Command{
					Kind:                 rooms.Pass,
					GameID:               snap.GameID,
					ExpectedGameRevision: snap.GameRevision,
				}
				if claims[other] != (rooms.Connection{}) {
					_, err = m.Execute(claims[other], pass)
				} else {
					_, err = m.ExecuteBot(roomCode, snap.Members[other].ID, pass)
				}
				must(t, err)
			}
		}
	}
	snap, err := m.Lookup(roomCode)
	must(t, err)
	if snap.Game == nil || !snap.Game.Complete {
		t.Fatalf("expected completed game in %s, got %+v", roomCode, snap.Game)
	}
}

func TestTelegramCreatePracticeJoinAndMixedRooms(t *testing.T) {
	m := telegramManager(nil)

	// Invalid TelegramUserID (<= 0) is rejected everywhere.
	if _, _, err := m.LookupTelegramSession(0); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("LookupTelegramSession(0) err = %v, want ErrInvalidCommand", err)
	}
	if _, err := m.CreateTelegramSession(-1, "Ada"); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("CreateTelegramSession(-1) err = %v, want ErrInvalidCommand", err)
	}
	if _, err := m.CreateTelegramPracticeSession(0, "Ada", rooms.Easy); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("CreateTelegramPracticeSession(0) err = %v, want ErrInvalidCommand", err)
	}
	if _, err := m.JoinTelegramSession(0, "ABCDEF", "Ada"); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("JoinTelegramSession(0) err = %v, want ErrInvalidCommand", err)
	}
	if _, err := m.LeaveTelegramSession(0, "ABCDEF"); !errors.Is(err, rooms.ErrInvalidCommand) {
		t.Fatalf("LeaveTelegramSession(0) err = %v, want ErrInvalidCommand", err)
	}

	// Create room for Telegram user 101 and mix with anonymous web user + second Telegram user.
	created, err := m.CreateTelegramSession(101, "Ada")
	must(t, err)
	if created.Reclaimed || created.AutoLeft != nil {
		t.Fatalf("unexpected create flags: %+v", created)
	}
	roomCode := created.Session.Identity.RoomCode

	webGuest, err := m.JoinSession(roomCode, "Web Guest")
	must(t, err)
	tgGuest, err := m.JoinTelegramSession(202, "  "+roomCode+"  ", "Grace")
	must(t, err)
	if tgGuest.Reclaimed {
		t.Fatalf("fresh join unexpectedly marked Reclaimed")
	}

	snap, err := m.Lookup(roomCode)
	must(t, err)
	if len(snap.Members) != 3 {
		t.Fatalf("members = %d, want 3", len(snap.Members))
	}
	if snap.Members[0].TelegramUserID != 101 || snap.Members[1].TelegramUserID != 0 || snap.Members[2].TelegramUserID != 202 {
		t.Fatalf("unexpected TelegramUserIDs: %+v", snap.Members)
	}
	if snap.Members[1].ID != webGuest.Identity.PlayerID {
		t.Fatalf("anonymous web guest slot mismatch")
	}

	// Practice room binds only human seat 0; bots have TelegramUserID == 0.
	practice, err := m.CreateTelegramPracticeSession(303, "Linus", rooms.Hard)
	must(t, err)
	pSnap, err := m.Lookup(practice.Session.Identity.RoomCode)
	must(t, err)
	if !pSnap.Started || len(pSnap.Members) != 4 {
		t.Fatalf("practice room not started with 4 members: %+v", pSnap)
	}
	if pSnap.Members[0].TelegramUserID != 303 {
		t.Fatalf("practice host TelegramUserID = %d, want 303", pSnap.Members[0].TelegramUserID)
	}
	for i := 1; i < 4; i++ {
		if pSnap.Members[i].Kind != rooms.BotMember || pSnap.Members[i].TelegramUserID != 0 {
			t.Fatalf("practice bot %d = %+v, want BotMember with TelegramUserID 0", i, pSnap.Members[i])
		}
	}
}

func TestTelegramLookupAndSameRoomReclaimRotateTokenWithoutMutatingState(t *testing.T) {
	m := telegramManager(nil)

	if _, found, err := m.LookupTelegramSession(501); err != nil || found {
		t.Fatalf("LookupTelegramSession(501) = found:%v err:%v, want false, nil", found, err)
	}

	created, err := m.CreateTelegramSession(501, "Original Name")
	must(t, err)
	roomCode := created.Session.Identity.RoomCode
	firstToken := created.Session.Token

	// Connect and execute a retained mutation so we can verify history survives rotation.
	claim, _, err := m.ConnectSession(firstToken)
	must(t, err)
	const retryID = "11111111-1111-4111-8111-111111111111"
	firstExec, err := m.Execute(claim, rooms.Command{
		ID:                   retryID,
		Kind:                 rooms.SetReady,
		ExpectedRoomRevision: 2,
		Ready:                true,
	})
	must(t, err)
	if !firstExec.Changed {
		t.Fatalf("expected initial SetReady to change room")
	}

	// Fill the room and start the game so we prove reclaim works on full+started rooms too.
	var p2Session rooms.Session
	for i, name := range []string{"P2", "P3", "P4"} {
		s, err := m.JoinSession(roomCode, name)
		must(t, err)
		if i == 0 {
			p2Session = s
		}
		must(t, m.SetReady(roomCode, s.Identity.PlayerID, true))
	}
	must(t, m.Start(roomCode, created.Session.Identity.PlayerID))
	beforeReclaim, err := m.Lookup(roomCode)
	must(t, err)

	// Lookup rotates token, revokes old token, preserves revision, DisplayName, and existing claim.
	lookedUp, found, err := m.LookupTelegramSession(501)
	must(t, err)
	if !found || lookedUp.Identity != created.Session.Identity || lookedUp.Token == firstToken {
		t.Fatalf("LookupTelegramSession = %+v (found=%v), want rotated token for %+v", lookedUp, found, created.Session.Identity)
	}
	if _, err := m.RestoreSession(firstToken); !errors.Is(err, rooms.ErrInvalidSession) {
		t.Fatalf("revoked firstToken still resolved: err=%v", err)
	}
	// Existing active connection claim remains valid until the new token connects.
	if _, err := m.ViewConnection(claim); err != nil {
		t.Fatalf("existing connection claim invalidated prematurely by lookup: %v", err)
	}

	// Same-room join on a full, started room reclaims the seat and keeps Original Name.
	reclaimed, err := m.JoinTelegramSession(501, roomCode, "Changed Telegram Name")
	must(t, err)
	if !reclaimed.Reclaimed || reclaimed.Session.Identity != created.Session.Identity || reclaimed.Session.Token == lookedUp.Token {
		t.Fatalf("JoinTelegramSession reclaim = %+v, want reclaimed rotated token", reclaimed)
	}
	if _, err := m.RestoreSession(lookedUp.Token); !errors.Is(err, rooms.ErrInvalidSession) {
		t.Fatalf("prior lookup token was not revoked on reclaim: err=%v", err)
	}

	afterReclaim, err := m.Lookup(roomCode)
	must(t, err)
	if afterReclaim.RoomRevision != beforeReclaim.RoomRevision {
		t.Fatalf("room revision changed on reclaim: %d -> %d", beforeReclaim.RoomRevision, afterReclaim.RoomRevision)
	}
	if afterReclaim.Members[0].DisplayName != "Original Name" {
		t.Fatalf("display name mutated on reclaim: got %q, want %q", afterReclaim.Members[0].DisplayName, "Original Name")
	}

	// Connecting with the rotated token replaces the old claim seamlessly and preserves retained history.
	newClaim, _, err := m.ConnectSession(reclaimed.Session.Token)
	must(t, err)
	if _, err := m.ViewConnection(claim); !errors.Is(err, rooms.ErrInactiveConnection) {
		t.Fatalf("old claim err = %v, want ErrInactiveConnection", err)
	}
	replayed, err := m.Execute(newClaim, rooms.Command{
		ID:                   retryID,
		Kind:                 rooms.SetReady,
		ExpectedRoomRevision: 2,
		Ready:                true,
	})
	must(t, err)
	if !replayed.Replay {
		t.Fatalf("retained command history was lost across token rotation: %+v", replayed)
	}

	// Stand-in seat recovery: disconnect host while P2 is connected so
	// StartStandIn marks seat 0 as StandIn; Telegram lookup still recovers the
	// seat without clearing StandIn until ConnectSession runs.
	_, _, err = m.ConnectSession(p2Session.Token)
	must(t, err)
	_, err = m.DisconnectSession(newClaim)
	must(t, err)
	_, err = m.StartStandIn(roomCode, created.Session.Identity.PlayerID)
	must(t, err)
	standInRecovered, found, err := m.LookupTelegramSession(501)
	must(t, err)
	if !found || standInRecovered.Identity != created.Session.Identity {
		t.Fatalf("LookupTelegramSession on stand-in seat = %+v (found=%v)", standInRecovered, found)
	}
	standInSnap, err := m.Lookup(roomCode)
	must(t, err)
	if !standInSnap.Members[0].StandIn {
		t.Fatalf("LookupTelegramSession unexpectedly cleared StandIn before ConnectSession")
	}
	_, view, err := m.ConnectSession(standInRecovered.Token)
	must(t, err)
	if view.Members[0].StandIn || !view.Members[0].Connected {
		t.Fatalf("ConnectSession after stand-in recovery did not restore control: %+v", view.Members[0])
	}
}

func TestTelegramConflictAndTargetBeforeConflictPrecedence(t *testing.T) {
	m := telegramManager(nil)

	roomA, err := m.CreateTelegramSession(601, "Ada")
	must(t, err)
	codeA := roomA.Session.Identity.RoomCode
	snapA, err := m.Lookup(codeA)
	must(t, err)

	// Create and practice both return ConflictError carrying room A context.
	for _, fn := range []func() error{
		func() error { _, err := m.CreateTelegramSession(601, "Ada"); return err },
		func() error { _, err := m.CreateTelegramPracticeSession(601, "Ada", rooms.Easy); return err },
	} {
		err := fn()
		var conflict *rooms.ConflictError
		if !errors.Is(err, rooms.ErrAlreadyInRoom) || !errors.As(err, &conflict) {
			t.Fatalf("err = %v, want *ConflictError wrapping ErrAlreadyInRoom", err)
		}
		if conflict.RoomCode != codeA || conflict.RoomRevision != snapA.RoomRevision || conflict.GameID != "" || conflict.GameRevision != 0 {
			t.Fatalf("conflict = %+v, want lobby room A %s rev %d", conflict, codeA, snapA.RoomRevision)
		}
	}

	// Target room B errors take precedence over conflict with room A:
	// 1) missing room B -> ErrRoomNotFound
	if _, err := m.JoinTelegramSession(601, "ZZZZZZ", "Ada"); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("join missing room err = %v, want ErrRoomNotFound", err)
	}

	// 2) started room B -> ErrRoomStarted
	startedB, err := m.CreatePracticeSession("BotHost", rooms.Easy)
	must(t, err)
	if _, err := m.JoinTelegramSession(601, startedB.Identity.RoomCode, "Ada"); !errors.Is(err, rooms.ErrRoomStarted) {
		t.Fatalf("join started room err = %v, want ErrRoomStarted", err)
	}

	// 3) full lobby room B -> ErrRoomFull
	fullB, err := m.CreateSession("H")
	must(t, err)
	for _, name := range []string{"G1", "G2", "G3"} {
		_, err := m.JoinSession(fullB.Identity.RoomCode, name)
		must(t, err)
	}
	if _, err := m.JoinTelegramSession(601, fullB.Identity.RoomCode, "Ada"); !errors.Is(err, rooms.ErrRoomFull) {
		t.Fatalf("join full room err = %v, want ErrRoomFull", err)
	}

	// 4) joinable room B -> ConflictError (with game context once room A starts)
	joinableB, err := m.CreateSession("OpenHost")
	must(t, err)
	for _, name := range []string{"A2", "A3", "A4"} {
		s, err := m.JoinSession(codeA, name)
		must(t, err)
		must(t, m.SetReady(codeA, s.Identity.PlayerID, true))
	}
	must(t, m.SetReady(codeA, roomA.Session.Identity.PlayerID, true))
	must(t, m.Start(codeA, roomA.Session.Identity.PlayerID))
	startedSnapA, err := m.Lookup(codeA)
	must(t, err)

	_, err = m.JoinTelegramSession(601, joinableB.Identity.RoomCode, "Ada")
	var conflict *rooms.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("join joinable B err = %v, want *ConflictError", err)
	}
	if conflict.RoomCode != codeA || conflict.RoomRevision != startedSnapA.RoomRevision ||
		conflict.GameID != startedSnapA.GameID || conflict.GameRevision != startedSnapA.GameRevision {
		t.Fatalf("conflict = %+v, want started room A (%s rev %d game %s rev %d)",
			conflict, codeA, startedSnapA.RoomRevision, startedSnapA.GameID, startedSnapA.GameRevision)
	}
}

func TestTelegramFinishedRoomAutoLeaveAndAtomicity(t *testing.T) {
	m := telegramManager(nil)

	// Start and complete a solo practice room for Telegram user 701.
	practice, err := m.CreateTelegramPracticeSession(701, "Ada", rooms.Easy)
	must(t, err)
	oldCode := practice.Session.Identity.RoomCode
	claim0, _, err := m.ConnectSession(practice.Session.Token)
	must(t, err)
	finishGame(t, m, oldCode, []rooms.Connection{claim0, {}, {}, {}})

	// Lookup and same-room join still restore the finished room.
	if _, found, err := m.LookupTelegramSession(701); err != nil || !found {
		t.Fatalf("lookup finished room = found:%v err:%v, want true, nil", found, err)
	}
	reclaimed, err := m.JoinTelegramSession(701, oldCode, "Ada")
	must(t, err)
	if !reclaimed.Reclaimed || reclaimed.AutoLeft != nil {
		t.Fatalf("same-room join on finished room = %+v, want Reclaimed with nil AutoLeft", reclaimed)
	}

	// Joining a missing room must NOT auto-leave the finished room.
	if _, err := m.JoinTelegramSession(701, "NOPE99", "Ada"); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("join missing err = %v, want ErrRoomNotFound", err)
	}
	if _, found, err := m.LookupTelegramSession(701); err != nil || !found {
		t.Fatalf("finished room was unexpectedly left after failed join")
	}

	// Joining a valid joinable room B auto-leaves the solo finished room (deleting it as bots-only).
	roomB, err := m.CreateSession("Friend")
	must(t, err)
	joined, err := m.JoinTelegramSession(701, roomB.Identity.RoomCode, "Ada")
	must(t, err)
	if joined.Reclaimed || joined.AutoLeft == nil || joined.AutoLeft.Identity.RoomCode != oldCode {
		t.Fatalf("joined = %+v, want AutoLeft for %s", joined, oldCode)
	}
	if _, err := m.Lookup(oldCode); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("bots-only finished room still exists after auto-leave: err=%v", err)
	}

	// Post-conflict provider failure (GenerateToken error) must NOT commit the
	// prepared finished-room auto-leave.
	failTokens := false
	tokenCalls := 0
	mFail := rooms.New(rooms.Options{
		NewDeck: func() ([]cards.Card, error) { return cards.NewDeck(), nil },
		GenerateToken: func() (string, error) {
			if failTokens {
				return "", errors.New("token provider failure")
			}
			tokenCalls++
			// Generate deterministic valid 43-char base64url tokens (32 bytes).
			raw := make([]byte, 32)
			raw[0] = byte(tokenCalls)
			return base64.RawURLEncoding.EncodeToString(raw), nil
		},
	})
	finishedSolo, err := mFail.CreateTelegramPracticeSession(703, "Solo", rooms.Easy)
	must(t, err)
	soloCode := finishedSolo.Session.Identity.RoomCode
	soloClaim, _, err := mFail.ConnectSession(finishedSolo.Session.Token)
	must(t, err)
	finishGame(t, mFail, soloCode, []rooms.Connection{soloClaim, {}, {}, {}})
	failTokens = true
	if _, err := mFail.CreateTelegramSession(703, "Solo"); err == nil {
		t.Fatalf("expected CreateTelegramSession to fail when GenerateToken fails")
	}
	failTokens = false
	if _, err := mFail.Lookup(soloCode); err != nil {
		t.Fatalf("finished room was unexpectedly left on post-conflict token failure: %v", err)
	}
	if _, found, err := mFail.LookupTelegramSession(703); err != nil || !found {
		t.Fatalf("telegram seat binding was unexpectedly lost on post-conflict token failure: found=%v err=%v", found, err)
	}

	// Also verify multiplayer finished room auto-leave on CreateTelegramSession returns survivors to lobby.
	mpRoom, err := m.CreateTelegramSession(702, "Host")
	must(t, err)
	mpCode := mpRoom.Session.Identity.RoomCode
	mpGuest, err := m.JoinSession(mpCode, "Survivor")
	must(t, err)
	mpHostClaim, _, err := m.ConnectSession(mpRoom.Session.Token)
	must(t, err)
	mpGuestClaim, _, err := m.ConnectSession(mpGuest.Token)
	must(t, err)
	// Add two bots, ready humans, start, finish.
	snap, _ := m.Lookup(mpCode)
	_, err = m.Execute(mpHostClaim, rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: snap.RoomRevision, Difficulty: rooms.Easy})
	must(t, err)
	snap, _ = m.Lookup(mpCode)
	_, err = m.Execute(mpHostClaim, rooms.Command{Kind: rooms.AddBot, ExpectedRoomRevision: snap.RoomRevision, Difficulty: rooms.Easy})
	must(t, err)
	must(t, m.SetReady(mpCode, mpRoom.Session.Identity.PlayerID, true))
	must(t, m.SetReady(mpCode, mpGuest.Identity.PlayerID, true))
	must(t, m.Start(mpCode, mpRoom.Session.Identity.PlayerID))
	finishGame(t, m, mpCode, []rooms.Connection{mpHostClaim, mpGuestClaim, {}, {}})

	createdNew, err := m.CreateTelegramSession(702, "Host")
	must(t, err)
	if createdNew.AutoLeft == nil || createdNew.AutoLeft.Identity.RoomCode != mpCode {
		t.Fatalf("expected AutoLeft for multiplayer finished room %s, got %+v", mpCode, createdNew.AutoLeft)
	}
	survivorSnap, err := m.Lookup(mpCode)
	must(t, err)
	if survivorSnap.Started || survivorSnap.HostID != mpGuest.Identity.PlayerID {
		t.Fatalf("multiplayer finished room did not return to lobby with survivor host: %+v", survivorSnap)
	}
}

func TestTelegramRemovalPathsReleaseBindingsAndMidGameLeaveIsPermanent(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	m := telegramManager(&now)

	// 1) LeaveTelegramSession rejects wrong room code and releases binding on matching code.
	r1, err := m.CreateTelegramSession(801, "Ada")
	must(t, err)
	if _, err := m.LeaveTelegramSession(801, "WRONG9"); !errors.Is(err, rooms.ErrRoomNotFound) {
		t.Fatalf("LeaveTelegramSession wrong code err = %v, want ErrRoomNotFound", err)
	}
	left, err := m.LeaveTelegramSession(801, r1.Session.Identity.RoomCode)
	must(t, err)
	if left.Identity != r1.Session.Identity || !left.Result.Left {
		t.Fatalf("unexpected leave result: %+v", left)
	}
	if _, found, err := m.LookupTelegramSession(801); err != nil || found {
		t.Fatalf("binding remained after LeaveTelegramSession")
	}

	// 1b) Direct Manager.Leave (shared with WS leave_room) also releases binding.
	r1b, err := m.CreateTelegramSession(801, "Ada")
	must(t, err)
	must(t, m.Leave(r1b.Session.Identity.RoomCode, r1b.Session.Identity.PlayerID))
	if _, found, err := m.LookupTelegramSession(801); err != nil || found {
		t.Fatalf("binding remained after Manager.Leave")
	}

	// 2) Expire releases binding.
	r2, err := m.CreateTelegramSession(802, "Bob")
	must(t, err)
	must(t, m.Expire(r2.Session.Identity.RoomCode))
	if _, found, err := m.LookupTelegramSession(802); err != nil || found {
		t.Fatalf("binding remained after Expire")
	}

	// 3) ExpireIdle releases binding.
	r3, err := m.CreateTelegramSession(803, "Cy")
	must(t, err)
	now = now.Add(31 * time.Minute)
	if expired := m.ExpireIdle(); len(expired) == 0 {
		t.Fatalf("expected ExpireIdle to remove idle room %s", r3.Session.Identity.RoomCode)
	}
	if _, found, err := m.LookupTelegramSession(803); err != nil || found {
		t.Fatalf("binding remained after ExpireIdle")
	}

	// 4) Explicit mid-game leave puts a bot in the seat and rejects subsequent rejoin with ErrRoomStarted.
	r4, err := m.CreateTelegramSession(804, "Dee")
	must(t, err)
	code4 := r4.Session.Identity.RoomCode
	for _, name := range []string{"H2", "H3", "H4"} {
		s, err := m.JoinSession(code4, name)
		must(t, err)
		must(t, m.SetReady(code4, s.Identity.PlayerID, true))
	}
	must(t, m.SetReady(code4, r4.Session.Identity.PlayerID, true))
	must(t, m.Start(code4, r4.Session.Identity.PlayerID))

	takeoverLeave, err := m.LeaveTelegramSession(804, code4)
	must(t, err)
	if takeoverLeave.Result.Takeover == nil || takeoverLeave.Result.Takeover.Seat != 0 {
		t.Fatalf("expected bot takeover at seat 0, got %+v", takeoverLeave.Result.Takeover)
	}
	if _, found, err := m.LookupTelegramSession(804); err != nil || found {
		t.Fatalf("binding remained after mid-game takeover leave")
	}
	if _, err := m.JoinTelegramSession(804, code4, "Dee"); !errors.Is(err, rooms.ErrRoomStarted) {
		t.Fatalf("rejoin after explicit mid-game leave err = %v, want ErrRoomStarted", err)
	}
}
