package proposals

import (
	"time"

	"github.com/google/uuid"
)

// SetTryPageSize sets how many proposals a try reads at a time, so a test
// can cross pages with a few rows; it returns a function that restores it.
func SetTryPageSize(n int32) func() {
	before := tryPageSize
	tryPageSize = n
	return func() { tryPageSize = before }
}

// SetTryTimeout sets how long a try may take; it returns a function that
// restores it.
func SetTryTimeout(d time.Duration) func() {
	before := tryTimeout
	tryTimeout = d
	return func() { tryTimeout = before }
}

// HoldTries takes the server's places for tries, as running tries of
// other tenants would, and returns a function that gives them back.
func HoldTries(s *Service) func() {
	for range cap(s.tries) {
		s.tries <- struct{}{}
	}
	return func() {
		for range cap(s.tries) {
			<-s.tries
		}
	}
}

// HoldTenantTry takes a tenant's place, as a try running for it would,
// and returns a function that gives it back.
func HoldTenantTry(s *Service, tenantId uuid.UUID) func() {
	giveBack, err := s.takeTryPlace(tenantId)
	if err != nil {
		panic(err)
	}
	return giveBack
}

// SetTryPlaces gives a service n places for tries, whatever its pool's
// size, and returns a function that restores the places it had. Only while
// no try runs.
func SetTryPlaces(s *Service, n int) func() {
	before := s.tries
	s.tries = make(chan struct{}, n)
	return func() { s.tries = before }
}
