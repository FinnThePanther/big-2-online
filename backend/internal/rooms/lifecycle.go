package rooms

import "strings"

// TableState exposes only the public seat information needed outside the game.
// Winner is a seat index, or -1 until the game ends.
type TableState struct {
	Code, Instance                 string
	Seats                          [4]PublicSeat
	Count                          int
	AllowTriplets, Started, Closed bool
	Winner                         int
}

type PublicSeat struct {
	Name string
	Bot  bool
}

// ObserveTable serializes the initial snapshot with subsequent changes. Both
// callbacks run under the manager lock and must never call back or perform I/O.
// Each room has one observer, shared by all subscribers of the same adapter.
func (m *Manager) ObserveTable(code, instance string, initial, changed func(TableState)) {
	if len(code) != codeLength || strings.Trim(code, codeAlphabet) != "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.rooms[code]
	if r == nil {
		initial(TableState{Code: code, Instance: instance, Closed: true, Winner: -1})
		return
	}
	if r.instance != instance {
		return
	}
	r.observe = changed
	initial(r.tableState())
}

func (r *room) tableState() TableState {
	s := TableState{Code: r.code, Instance: r.instance, Count: len(r.members), AllowTriplets: r.rules.AllowTriplets, Started: r.state != nil, Winner: -1}
	for i, member := range r.members {
		s.Seats[i] = PublicSeat{Name: member.DisplayName, Bot: member.Kind == BotMember}
	}
	if r.state != nil {
		if game, err := r.state.Snapshot(); err == nil && game.Complete {
			s.Winner = game.Winner
		}
	}
	return s
}

func (r *room) notify() {
	if r.observe != nil {
		r.observe(r.tableState())
	}
}

func (m *Manager) remove(r *room) {
	m.revokeSessions(r, "")
	delete(m.rooms, r.code)
	if r.observe != nil {
		r.observe(TableState{Code: r.code, Instance: r.instance, Closed: true, Winner: -1})
	}
}
