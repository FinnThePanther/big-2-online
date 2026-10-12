package rooms

import (
	"errors"
	"math"
)

// ErrInactiveConnection rejects replaced or already disconnected claims.
var ErrInactiveConnection = errors.New("inactive connection")

// Connection is an opaque ownership claim. It contains no credential or socket.
// A claim is valid only for its issuing manager, live membership, and generation.
type Connection struct {
	manager    *Manager
	room       *room
	playerID   string
	generation uint64
}

// Identity returns only the claim's public membership identifiers.
func (c Connection) Identity() Identity {
	if c.room == nil {
		return Identity{}
	}
	return Identity{RoomCode: c.room.code, PlayerID: c.playerID}
}

// ConnectSession atomically replaces ownership and returns a detached safe view.
// Seamless replacement does not change presence or the room revision. A member
// who was standing in stops doing so in the same revision as connecting.
func (m *Manager) ConnectSession(token string) (Connection, PlayerView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.resolveSession(token)
	if err != nil {
		return Connection{}, PlayerView{}, err
	}
	r := record.room
	index := r.memberIndex(record.playerID)
	if m.nextConnection == math.MaxUint64 {
		return Connection{}, PlayerView{}, errors.New("connection identifiers exhausted")
	}
	if !r.members[index].Connected {
		if err := r.canChange(); err != nil {
			return Connection{}, PlayerView{}, err
		}
	}
	// Build the projection before committing ownership so projection failure is atomic.
	view, err := r.playerView(record.playerID)
	if err != nil {
		return Connection{}, PlayerView{}, errors.New("connection view failed")
	}
	m.nextConnection++
	claim := Connection{manager: m, room: r, playerID: record.playerID, generation: m.nextConnection}
	r.connections[record.playerID] = claim.generation
	if !r.members[index].Connected {
		r.members[index].Connected, r.members[index].StandIn = true, false
		r.revision++
		view.Members[index].Connected, view.Members[index].StandIn = true, false
		view.RoomRevision = r.revision
	}
	return claim, view, nil
}

// ViewConnection reads only while the claim still owns its live membership.
func (m *Manager) ViewConnection(connection Connection) (PlayerView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.resolveConnection(connection); err != nil {
		return PlayerView{}, err
	}
	view, err := connection.room.playerView(connection.playerID)
	if err != nil {
		return PlayerView{}, errors.New("connection view failed")
	}
	return view, nil
}

// DisconnectSession clears only current ownership; stale cleanup changes nothing.
func (m *Manager) DisconnectSession(connection Connection) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.resolveConnection(connection); err != nil {
		return false, err
	}
	r := connection.room
	if err := r.canChange(); err != nil {
		return false, err
	}
	index := r.memberIndex(connection.playerID)
	delete(r.connections, connection.playerID)
	r.members[index].Connected = false
	r.revision++
	if !r.anyConnected() {
		r.idleSince = m.options.Now()
	}
	return true, nil
}

// resolveConnection requires m.mu. Check membership before ownership so removal
// and room-code reuse cannot turn an invalid claim into a merely stale claim.
func (m *Manager) resolveConnection(connection Connection) error {
	r := connection.room
	if connection.manager != m || r == nil || m.rooms[r.code] != r || r.memberIndex(connection.playerID) < 0 {
		return ErrInvalidSession
	}
	if connection.generation == 0 || r.connections[connection.playerID] != connection.generation {
		return ErrInactiveConnection
	}
	return nil
}
