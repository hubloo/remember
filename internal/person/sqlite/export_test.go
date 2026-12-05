package sqlite

import (
	"database/sql"

	"github.com/hubloo/remember/internal/person"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// Outside returns the repositories on db, outside units of work.
func Outside(db *sql.DB) (person.PersonRepository, person.MachineRepository, person.CodeRepository) {
	conn := storesqlite.NewConn(db)
	return newPeople(conn), newMachines(conn), newCodes(conn)
}
