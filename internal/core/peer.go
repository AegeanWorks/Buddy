package core

const (
	// PeerCap bounds the remembered peer table (oldest peer evicted on overflow).
	PeerCap = 16
	// PeerMaxLen bounds a peer identifier (ASCII lowercase/digits/underscore/dash).
	PeerMaxLen = 32
)

// ValidPeerID reports whether id is a safe peer identifier: 1..32 bytes, ASCII
// lowercase letters/digits/_/-, starting with a letter or digit. Peer ids are
// untrusted metadata (filename prefix or log field) and never path segments.
func ValidPeerID(id string) bool {
	if len(id) < 1 || len(id) > PeerMaxLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i > 0 {
			ok = ok || c == '_' || c == '-'
		}
		if !ok {
			return false
		}
	}
	return true
}

// NormalizePeer maps an untrusted peer id to a safe identifier ("unknown" when
// invalid); it never drops or rewrites valid ids.
func NormalizePeer(id string) string {
	if ValidPeerID(id) {
		return id
	}
	return "unknown"
}

// recordPeerReceived folds one inbound message from id. Caller must have cloned
// State (Peers is an aliasable slice) before calling.
func (s *State) recordPeerReceived(id string, seq uint64) {
	for i := range s.Peers {
		if s.Peers[i].ID == id {
			s.Peers[i].Received++
			s.Peers[i].LastSeq = seq
			return
		}
	}
	p := Peer{ID: id, Received: 1, LastSeq: seq}
	if len(s.Peers) >= PeerCap {
		n := len(s.Peers)
		copy(s.Peers, s.Peers[n-PeerCap+1:])
		s.Peers[PeerCap-1] = p
		s.Peers = s.Peers[:PeerCap]
		return
	}
	s.Peers = append(s.Peers, p)
}

// recordPeerSent folds one outbound reply to id. Caller must have cloned State.
func (s *State) recordPeerSent(id string) {
	for i := range s.Peers {
		if s.Peers[i].ID == id {
			s.Peers[i].Sent++
			return
		}
	}
	p := Peer{ID: id, Sent: 1}
	if len(s.Peers) >= PeerCap {
		n := len(s.Peers)
		copy(s.Peers, s.Peers[n-PeerCap+1:])
		s.Peers[PeerCap-1] = p
		s.Peers = s.Peers[:PeerCap]
		return
	}
	s.Peers = append(s.Peers, p)
}
