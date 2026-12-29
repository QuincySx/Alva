package kit

const defaultNavStackLimit = 64

// NavStack is a bounded browser-style back/forward navigation stack.
// Moving to a new destination pushes the current entry onto the back stack and
// clears the forward stack. Replacing the current entry (such as switching
// peer categories inside Settings) updates the current location without adding
// another return step.
type NavStack[T comparable] struct {
	hasCurrent bool
	current    T
	back       []T
	forward    []T
	limit      int
}

// Current reports the active route and whether the stack has been initialized.
func (s *NavStack[T]) Current() (T, bool) {
	return s.current, s.hasCurrent
}

// Reset sets the active route and clears both back and forward histories.
func (s *NavStack[T]) Reset(entry T) {
	s.current = entry
	s.hasCurrent = true
	s.back = nil
	s.forward = nil
}

// Push records a navigation to entry. Pushing the already-current entry is a
// no-op. Any forward history is cleared on a new forward navigation.
func (s *NavStack[T]) Push(entry T) {
	if !s.hasCurrent {
		s.current = entry
		s.hasCurrent = true
		return
	}
	if s.current == entry {
		return
	}
	s.back = append(s.back, s.current)
	limit := s.limit
	if limit <= 0 {
		limit = defaultNavStackLimit
	}
	if len(s.back) > limit {
		s.back = append([]T(nil), s.back[len(s.back)-limit:]...)
	}
	s.current = entry
	s.forward = nil
}

// Replace updates the active route in place without appending a back entry.
// Forward history is preserved only if entry equals the previous current.
func (s *NavStack[T]) Replace(entry T) {
	if !s.hasCurrent {
		s.current = entry
		s.hasCurrent = true
		return
	}
	if s.current == entry {
		return
	}
	s.current = entry
	s.forward = nil
}

// CanBack reports whether Back will move to a previous entry.
func (s *NavStack[T]) CanBack() bool {
	return len(s.back) > 0
}

// CanForward reports whether Forward will move to a next entry.
func (s *NavStack[T]) CanForward() bool {
	return len(s.forward) > 0
}

// Previous returns the top entry of the back stack without popping it.
func (s *NavStack[T]) Previous() (T, bool) {
	var zero T
	if len(s.back) == 0 {
		return zero, false
	}
	return s.back[len(s.back)-1], true
}

// Next returns the top entry of the forward stack without popping it.
func (s *NavStack[T]) Next() (T, bool) {
	var zero T
	if len(s.forward) == 0 {
		return zero, false
	}
	return s.forward[len(s.forward)-1], true
}

// Back pops the most recent entry from the back stack, pushing the previous
// current entry onto the forward stack.
func (s *NavStack[T]) Back() (T, bool) {
	var zero T
	if len(s.back) == 0 {
		return zero, false
	}
	n := len(s.back) - 1
	target := s.back[n]
	s.back = s.back[:n]
	if s.hasCurrent {
		s.forward = append(s.forward, s.current)
	}
	s.current = target
	s.hasCurrent = true
	return target, true
}

// Forward pops the next entry from the forward stack, pushing the previous
// current entry back onto the back stack.
func (s *NavStack[T]) Forward() (T, bool) {
	var zero T
	if len(s.forward) == 0 {
		return zero, false
	}
	n := len(s.forward) - 1
	target := s.forward[n]
	s.forward = s.forward[:n]
	if s.hasCurrent {
		s.back = append(s.back, s.current)
	}
	s.current = target
	s.hasCurrent = true
	return target, true
}

// BackDepth returns the number of entries available to go back.
func (s *NavStack[T]) BackDepth() int { return len(s.back) }

// ForwardDepth returns the number of entries available to go forward.
func (s *NavStack[T]) ForwardDepth() int { return len(s.forward) }
