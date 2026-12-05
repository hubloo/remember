package convert

import (
	"github.com/hubloo/remember/internal/person"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// Person returns p as the schema carries it.
func Person(p person.Person) *rememberv1.Person {
	return &rememberv1.Person{Id: WireID(p.ID), Name: p.Name}
}

// Machine returns m as the schema carries it: the key id of its key, none for the server's own
// machine; when it was last seen, unset for a machine that made no request since it joined.
func Machine(m person.Machine) *rememberv1.Machine {
	return &rememberv1.Machine{
		Id: WireID(m.ID), Name: m.Name, KeyId: m.KeyID(), JoinedAt: Timestamp(m.JoinedAt), LastSeenAt: Timestamp(m.LastSeenAt),
	}
}
