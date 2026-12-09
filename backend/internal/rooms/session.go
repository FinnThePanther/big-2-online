package rooms

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
)

// ErrInvalidSession rejects missing, malformed, unknown, or revoked credentials
// without disclosing membership details.
var ErrInvalidSession = errors.New("invalid session")

// Identity contains public room membership identifiers, never credentials.
type Identity struct {
	RoomCode string
	PlayerID string
}

// Session is a private registration result for the registering player. Its
// bearer token must not be included in shared room or game snapshots.
type Session struct {
	Token    string
	Identity Identity
}

// The map retains digest-only tombstones for all successfully issued tokens for
// the manager's lifetime. Revocation clears the record, releasing room/game
// references while preventing old credentials from ever being issued again.
type sessionRecord struct {
	room     *room
	playerID string
}

// CreateSession atomically creates a lobby and issues its host's credential.
func (m *Manager) CreateSession(displayName string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	displayName, err := normalizeName(displayName)
	if err != nil {
		return Session{}, err
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return Session{}, err
	}
	playerID, nextPlayerID, err := m.playerID(m.nextPlayerID)
	if err != nil {
		return Session{}, err
	}
	view, err := m.create(playerID, displayName)
	if err != nil {
		// Trusted Create preserves callback errors; the session boundary must
		// not expose a code generator's potentially secret-bearing details.
		return Session{}, errors.New("session room creation failed")
	}
	m.nextPlayerID = nextPlayerID
	return m.bindSession(token, digest, m.rooms[view.Code], playerID), nil
}

// CreatePracticeSession atomically creates a started room: the caller hosts
// seat 0 and three bots of the given difficulty fill the rest. Any failure
// leaves no room, no session, and no consumed player or game identifier.
func (m *Manager) CreatePracticeSession(displayName string, difficulty Difficulty) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	displayName, err := normalizeName(displayName)
	if err != nil {
		return Session{}, err
	}
	if difficulty != Easy && difficulty != Hard {
		return Session{}, ErrInvalidCommand
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return Session{}, err
	}
	var ids [4]string
	nextPlayerID := m.nextPlayerID
	for i := range ids {
		if ids[i], nextPlayerID, err = m.playerID(nextPlayerID); err != nil {
			return Session{}, err
		}
	}
	// Trusted callbacks may fail with secret-bearing details; the session
	// boundary must not expose them.
	failed := errors.New("practice session creation failed")
	r, err := m.newRoom(ids[0], displayName)
	if err != nil {
		return Session{}, failed
	}
	for _, id := range ids[1:] {
		if err := r.addBot(id, difficulty); err != nil {
			return Session{}, failed
		}
	}
	r.members[0].Ready = true // start requires it; start clears it again
	if err := m.start(r); err != nil {
		return Session{}, failed
	}
	m.rooms[r.code] = r
	m.nextPlayerID = nextPlayerID
	m.nextGameID++
	return m.bindSession(token, digest, r, ids[0]), nil
}

// JoinSession atomically admits a new member and issues an independent token.
func (m *Manager) JoinSession(code, displayName string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	displayName, err := normalizeName(displayName)
	if err != nil {
		return Session{}, err
	}
	token, digest, err := m.availableToken()
	if err != nil {
		return Session{}, err
	}
	playerID, nextPlayerID, err := m.playerID(m.nextPlayerID)
	if err != nil {
		return Session{}, err
	}
	if err := m.join(code, playerID, displayName); err != nil {
		return Session{}, err
	}
	r, _ := m.find(code) // Successful join establishes membership under this lock.
	m.nextPlayerID = nextPlayerID
	return m.bindSession(token, digest, r, playerID), nil
}

// RestoreSession reads the existing binding without joining, changing readiness,
// generating credentials, or changing connection state. Started rooms qualify.
func (m *Manager) RestoreSession(token string) (Identity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.resolveSession(token)
	if err != nil {
		return Identity{}, err
	}
	return Identity{RoomCode: record.room.code, PlayerID: record.playerID}, nil
}

// LeaveSession derives the departing member solely from its credential. A
// rejected departure preserves the session.
func (m *Manager) LeaveSession(token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.resolveSession(token)
	if err != nil {
		return err
	}
	return m.leave(record.room.code, record.playerID)
}

// Session helpers require m.mu to be held.
func (m *Manager) availableToken() (string, [32]byte, error) {
	for attempt := 0; attempt <= collisionRetries; attempt++ {
		token, err := m.options.GenerateToken()
		if err != nil {
			return "", [32]byte{}, errors.New("session token generation failed")
		}
		digest, valid := tokenDigest(token)
		if !valid {
			return "", [32]byte{}, errors.New("generated session token is invalid")
		}
		if _, issued := m.sessions[digest]; !issued {
			return token, digest, nil
		}
	}
	return "", [32]byte{}, errors.New("session token collisions exhausted ten retries")
}

// playerID returns the first unused identifier after the counter value after.
func (m *Manager) playerID(after uint64) (string, uint64, error) {
	for next := after; next < math.MaxUint64; {
		next++
		id := fmt.Sprintf("player-%d", next)
		used := false
		for _, r := range m.rooms {
			if r.memberIndex(id) >= 0 {
				used = true
				break
			}
		}
		if !used {
			return id, next, nil
		}
	}
	return "", 0, errors.New("session player identifiers exhausted")
}

func (m *Manager) bindSession(token string, digest [32]byte, r *room, playerID string) Session {
	m.sessions[digest] = sessionRecord{room: r, playerID: playerID}
	return Session{Token: token, Identity: Identity{RoomCode: r.code, PlayerID: playerID}}
}

func (m *Manager) resolveSession(token string) (sessionRecord, error) {
	digest, valid := tokenDigest(token)
	if valid {
		record := m.sessions[digest]
		if record.room != nil && m.rooms[record.room.code] == record.room && record.room.memberIndex(record.playerID) >= 0 {
			return record, nil
		}
	}
	return sessionRecord{}, ErrInvalidSession
}

func (m *Manager) revokeSessions(r *room, playerID string) {
	if playerID == "" {
		r.history = nil
	} else {
		delete(r.history, playerID)
	}
	for digest, record := range m.sessions {
		if record.room == r && (playerID == "" || record.playerID == playerID) {
			m.sessions[digest] = sessionRecord{}
		}
	}
	for telegramUserID, record := range m.telegramSeats {
		if record.room == r && (playerID == "" || record.playerID == playerID) {
			delete(m.telegramSeats, telegramUserID)
		}
	}
}

// revokeSessionTokensOnly revokes prior bearer token digests for a seat without
// ending membership, clearing retained command history, or dropping its
// Telegram seat binding.
func (m *Manager) revokeSessionTokensOnly(r *room, playerID string) {
	for digest, record := range m.sessions {
		if record.room == r && record.playerID == playerID {
			m.sessions[digest] = sessionRecord{}
		}
	}
}

func tokenDigest(token string) ([32]byte, bool) {
	if len(token) != 43 {
		return [32]byte{}, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != token {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(token)), true
}

func generateToken() (string, error) {
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(entropy[:]), nil
}
