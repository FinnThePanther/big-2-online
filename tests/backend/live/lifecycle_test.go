package live_test

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"big2online/backend/internal/cards"
	"big2online/backend/internal/combinations"
	"big2online/backend/internal/live"
	"big2online/backend/internal/protocol"
	"big2online/backend/internal/rooms"
)

func TestAuthenticationAndRecoveryUseSafeCurrentMemberState(t *testing.T) {
	for _, started := range []bool{false, true} {
		name := "lobby"
		if started {
			name = "started game"
		}
		t.Run(name, func(t *testing.T) {
			m, sessions := room(t, 4)
			code, host := sessions[0].Identity.RoomCode, sessions[0].Identity.PlayerID
			must(t, m.SetRules(code, host, combinations.Rules{AllowTriplets: true}))
			for _, s := range sessions {
				must(t, m.SetReady(code, s.Identity.PlayerID, true))
			}
			if started {
				must(t, m.Start(code, host))
			}
			before := lookup(t, m, code)
			c := dial(t, serve(t, m, live.Options{}), nil)
			state, raw := authenticate(t, c, sessions[1].Token)
			if state.RoomCode != code || state.HostID != host || state.SelfPlayerID != sessions[1].Identity.PlayerID || state.Started != started || !state.Rules.AllowTriplets || len(state.Members) != 4 || state.RoomRevision != before.RoomRevision+1 {
				t.Fatalf("authentication selected wrong room/member or mutated lobby: %+v", state)
			}
			for seat, member := range state.Members {
				wantName := "Guest"
				if seat == 0 {
					wantName = "Åda 🐾"
				}
				if member.PlayerID != sessions[seat].Identity.PlayerID || member.DisplayName != wantName || member.Ready == started || member.Connected != (seat == 1) {
					t.Fatalf("wrong member state at seat %d: %+v", seat, member)
				}
			}
			var own []protocol.Card
			if started {
				g := state.Game
				if g == nil || g.GameID == "" || g.GameID != before.GameID || g.GameRevision != 1 || g.Seat != 1 || g.HandCounts != [4]int{13, 13, 13, 13} || !g.Rules.AllowTriplets || g.Turn != 0 || g.LastPlayer != -1 || !g.Opening || g.Passed != [4]bool{} || g.PassCount != 0 || g.Complete || g.Winner != -1 || g.CurrentPlay.Type != 0 || len(g.CurrentPlay.Cards) != 0 {
					t.Fatalf("started recovery lost identity, seat, hand counts or sentinels: %+v", g)
				}
				// Ordered deck deals every fourth card. Seat one owns Clubs in
				// ascending rank order; derive the fixture without calling Deal/View.
				for rank := cards.Rank(1); rank <= 13; rank++ {
					own = append(own, protocol.Card{Rank: rank, Suit: 2})
				}
				if !reflect.DeepEqual([]protocol.Card(g.Hand), own) {
					t.Fatal("recovery changed own hand/order")
				}
				var shape struct {
					State struct {
						Game map[string]json.RawMessage `json:"game"`
					} `json:"state"`
				}
				must(t, json.Unmarshal(raw, &shape))
				for _, field := range []string{"game_id", "game_revision", "seat", "hand", "hand_counts", "rules", "turn", "current_play", "last_player", "opening", "passed", "pass_count", "complete", "winner"} {
					if _, ok := shape.State.Game[field]; !ok {
						t.Fatalf("game snapshot omitted %s", field)
					}
				}
				if !strings.Contains(string(raw), `"cards":[]`) {
					t.Fatal("empty public trick cards are not []")
				}
			} else if state.Game != nil || !strings.Contains(string(raw), `"game":null`) {
				t.Fatal("lobby invented a game or omitted explicit null")
			}
			privatePayload(t, raw, own, sessions)
			if next := syncState(t, c); !reflect.DeepEqual(next, state) {
				t.Fatal("sync_state changed room/game/revisions")
			}
			refreshed, raw := authenticate(t, c, sessions[1].Token)
			if !reflect.DeepEqual(refreshed, state) {
				t.Fatal("same-member reauthentication changed room/game/revisions")
			}
			privatePayload(t, raw, own, sessions)
			after := lookup(t, m, code)
			before.Members[1].Connected = true
			before.RoomRevision++
			if !reflect.DeepEqual(after, before) {
				t.Fatal("recovery changed authoritative state beyond initial presence")
			}
		})
	}
}

func TestInvalidAuthenticationCannotDiscloseOrDisplaceMembership(t *testing.T) {
	unknown := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name, fields                          string
		revoke, expire, restart, uncorrelated bool
	}{
		{name: "missing", fields: ""},
		{name: "empty", fields: `,"session_token":""`},
		{name: "null", fields: `,"session_token":null`},
		{name: "nonstring", fields: `,"session_token":7`},
		{name: "malformed", fields: `,"session_token":"credential-private-sentinel"`},
		{name: "unknown", fields: `,"session_token":"` + unknown + `"`},
		{name: "credential takes precedence over missing id", fields: `{"version":3,"type":"authenticate"}`, uncorrelated: true},
		{name: "revoked", revoke: true},
		{name: "expired room", expire: true},
		{name: "restart", restart: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sessions := room(t, 2)
			url := serve(t, m, live.Options{})
			active := dial(t, url, nil)
			state, _ := authenticate(t, active, sessions[0].Token)
			if tc.revoke {
				must(t, m.LeaveSession(sessions[1].Token))
			}
			if tc.expire {
				must(t, m.Expire(sessions[0].Identity.RoomCode))
			}
			if tc.restart {
				url = serve(t, rooms.New(rooms.Options{}), live.Options{})
			}
			c := dial(t, url, nil)
			raw := command("authenticate", tc.fields)
			if tc.revoke || tc.expire || tc.restart {
				raw = command("authenticate", `,"session_token":"`+sessions[1].Token+`"`)
			}
			correlation := id()
			if tc.uncorrelated {
				raw = tc.fields
				correlation = nil
			}
			send(t, c, raw)
			invalidSession(t, c, correlation, []string{sessions[0].Identity.RoomCode, sessions[0].Identity.PlayerID, sessions[1].Token, "credential-private-sentinel", unknown})
			if !tc.revoke && !tc.expire && !tc.restart {
				if after := syncState(t, active); !reflect.DeepEqual(after, state) {
					t.Fatal("failed authentication displaced or mutated active membership")
				}
			}
		})
	}
}

func TestPreauthenticationDenialAndOpeningDeadline(t *testing.T) {
	for _, kind := range []string{"sync_state", "set_ready", "unknown", "missing command id", "unsupported version", "heartbeat", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			m, sessions := room(t, 1)
			before := lookup(t, m, sessions[0].Identity.RoomCode)
			c := dial(t, serve(t, m, live.Options{AuthenticationTimeout: 50 * time.Millisecond}), nil)
			correlation := id()
			if kind == "timeout" {
				correlation = nil
			} else if kind == "missing command id" {
				correlation = nil
				send(t, c, `{"version":3,"type":"sync_state"}`)
			} else if kind == "heartbeat" {
				correlation = nil
				send(t, c, `{"version":3,"type":"heartbeat","payload":"1"}`)
			} else if kind == "unsupported version" {
				send(t, c, `{"version":1,"type":"sync_state","command_id":"`+commandID+`"}`)
			} else {
				fields := ""
				if kind == "set_ready" {
					fields = `,"expected_room_revision":1,"ready":true`
				}
				send(t, c, command(kind, fields))
			}
			invalidSession(t, c, correlation, []string{sessions[0].Token, sessions[0].Identity.RoomCode})
			if !reflect.DeepEqual(lookup(t, m, sessions[0].Identity.RoomCode), before) {
				t.Fatal("preauth denial changed membership/presence")
			}
		})
	}
}

func TestReplacementFencesOldCleanupAndPublishesOnlyActualPresenceChanges(t *testing.T) {
	m, sessions := room(t, 2)
	url := serve(t, m, live.Options{})
	peer := dial(t, url, nil)
	peerState, _ := authenticate(t, peer, sessions[1].Token)
	old := dial(t, url, nil)
	oldState, _ := authenticate(t, old, sessions[0].Token)
	joined, _ := event(t, peer, "room_updated")
	if joined.RoomRevision != peerState.RoomRevision+1 || joined.SelfPlayerID != sessions[1].Identity.PlayerID || !joined.Members[0].Connected {
		t.Fatal("authentication did not publish exactly the new member's presence")
	}
	replacement := dial(t, url, nil)
	state, _ := authenticate(t, replacement, sessions[0].Token)
	if !reflect.DeepEqual(state, oldState) {
		t.Fatal("replacement changed presence/state/revision")
	}
	closed(t, old, 4001)
	old.Close() // Force late read/cleanup after the replacement has attached.
	if !reflect.DeepEqual(syncState(t, replacement), state) {
		t.Fatal("old cleanup detached replacement")
	}
	if !reflect.DeepEqual(syncState(t, peer), joined) {
		t.Fatal("replacement emitted spurious presence/revision event")
	}
	replacement.Close()
	disconnected, _ := event(t, peer, "room_updated")
	if disconnected.RoomRevision != joined.RoomRevision+1 || disconnected.Members[0].Connected || !disconnected.Members[1].Connected {
		t.Fatal("active disconnect changed wrong member or revision")
	}
	expected := joined
	expected.RoomRevision++
	expected.Members[0].Connected = false
	if !reflect.DeepEqual(disconnected, expected) {
		t.Fatal("disconnect changed membership/readiness/rules/game")
	}
	if !reflect.DeepEqual(syncState(t, peer), disconnected) {
		t.Fatal("disconnect emitted duplicate/out-of-order event")
	}
}

func TestReauthenticationCannotSwitchIdentityOrDisplaceTargetPeer(t *testing.T) {
	for _, tokenKind := range []string{"different membership", "invalid token"} {
		t.Run(tokenKind, func(t *testing.T) {
			m, sessions := room(t, 2)
			url := serve(t, m, live.Options{})
			first, peer := dial(t, url, nil), dial(t, url, nil)
			authenticate(t, first, sessions[0].Token)
			peerState, _ := authenticate(t, peer, sessions[1].Token)
			event(t, first, "room_updated")
			token := sessions[1].Token
			if tokenKind == "invalid token" {
				token = "private-invalid-credential"
			}
			send(t, first, command("authenticate", `,"session_token":"`+token+`"`))
			invalidSession(t, first, id(), []string{token, sessions[0].Identity.RoomCode})
			disconnected, _ := event(t, peer, "room_updated")
			peerState.RoomRevision++
			peerState.Members[0].Connected = false
			if !reflect.DeepEqual(disconnected, peerState) || !reflect.DeepEqual(syncState(t, peer), peerState) {
				t.Fatal("reauthentication switched membership or displaced target peer")
			}
		})
	}
}
