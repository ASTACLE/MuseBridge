package activity

// Live push (2026-12-13): the UI used to poll /local/v1/activity
// every 2s. Subscribers now get the new version the moment any
// mutation bumps it; the UI refetches the snapshot on push and
// keeps only a slow fallback poll for connection state.

func (s *Store) bumpLocked() {
	s.version++
	for ch := range s.subs {
		select {
		case ch <- s.version:
		default: // slow subscriber: it refetches anyway, drop
		}
	}
}

// Subscribe returns a channel receiving the store version on every
// change, plus a cancel func. Buffered so bursts coalesce.
func (s *Store) Subscribe() (<-chan int64, func()) {
	ch := make(chan int64, 1)
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[chan int64]struct{}{}
	}
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// Version returns the current store version.
func (s *Store) Version() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}
