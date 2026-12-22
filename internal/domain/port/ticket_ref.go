package port

import (
	"fmt"
	"strings"
)

// TicketRef points at one ticket. The ticket tracker returns it, and its ID is
// unique among the tickets the tracker returns. Repository and Number name the
// issue that holds the ticket.
type TicketRef struct {
	ID         string
	Repository string
	Number     int
}

func NewTicketRef(id string, repository string, number int) (TicketRef, error) {
	if id == "" || id != strings.TrimSpace(id) {
		return TicketRef{}, fmt.Errorf("ticket id %q must be non-empty without surrounding spaces", id)
	}
	if !validRepository(repository) {
		return TicketRef{}, fmt.Errorf("ticket repository %q must be <owner>/<repo>", repository)
	}
	if number < 1 {
		return TicketRef{}, fmt.Errorf("ticket number must be positive, got %d", number)
	}
	return TicketRef{ID: id, Repository: repository, Number: number}, nil
}

func validRepository(repository string) bool {
	owner, name, found := strings.Cut(repository, "/")
	if !found || owner == "" || name == "" || strings.Contains(name, "/") {
		return false
	}
	return !strings.ContainsFunc(repository, func(r rune) bool { return r <= ' ' })
}
