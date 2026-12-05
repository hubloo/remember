package app

import (
	"fmt"
	"os"
	"os/user"
	"strings"

	"github.com/hubloo/remember/internal/person"
)

// newOwner is the account the server runs under, which the server makes its owner at its first
// start: named after the account, its own machine after the host.
func newOwner() (person.Owner, error) {
	account, err := user.Current()
	if err != nil {
		return person.Owner{}, fmt.Errorf("find the account of the server: %w", err)
	}
	host, err := os.Hostname()
	if err != nil {
		return person.Owner{}, fmt.Errorf("find the name of the host: %w", err)
	}
	return ownerOf(account.Username, host), nil
}

// ownerOf is the owner of the account named name on host. A Mac names its host on the local
// network with .local, which says nothing of the machine.
func ownerOf(name, host string) person.Owner {
	return person.Owner{Name: name, Machine: strings.TrimSuffix(host, ".local")}
}
