// Package sqlite keeps the journal in the SQLite database of the server: the pending traces in the
// table traces, the journal entries in the table entries. Each repository is bound to a unit of
// work of the store, and scoped to a person but for Traces.Due, which finds what waits across
// people and reads the person and the row of each alone.
package sqlite
