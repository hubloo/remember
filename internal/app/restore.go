package app

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"

	apiadmin "github.com/hubloo/remember/internal/api/admin"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/records"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// ErrInvalidRestoreFile is returned for a file of records the restore cannot send as it is.
var ErrInvalidRestoreFile = errors.New("INVALID_RESTORE_FILE")

const (
	// restoreBytes is the most the records of one request of a restore weigh, encoded as the
	// client sends them: the limit of the route, less the room of the rest of the request.
	restoreBytes = apiadmin.MaxRestore - 64<<10
	// restoreTimeout bounds one request of a restore.
	restoreTimeout = 5 * time.Minute
)

// restoreCommand is `remember restore <file>`: it writes the records of a file, a RestoredRecord
// in JSON on each line, into the memory of a person, in batches the server takes at once.
func restoreCommand(sys system) *cobra.Command {
	var (
		person string
		from   int
	)
	cmd := &cobra.Command{
		Use:   "restore <file>",
		Short: "Restore records into the memory of a person, from a file of JSON lines",
		Long: "Restore the records of a file into the memory of a person, the owner unless --person\n" +
			"names another, with their original dates. Each line of the file is a RestoredRecord of\n" +
			"the API in JSON; a fact replaced names the ref of the fact that replaced it.\n\n" +
			"The records go in batches, each written together or not at all. A restore run again\n" +
			"writes nothing twice: the server answers the records it holds already. --from starts at\n" +
			"the line a failed restore gives.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := config.LoadHome()
			if err != nil {
				return refused(err)
			}
			batches, total, err := readBatches(args[0], from)
			if err != nil {
				return refused(err)
			}
			return restore(cmd, sys.admin(home), person, batches, total, args[0])
		},
	}
	cmd.Flags().StringVar(&person, "person", "", "the person whose memory gets the records; the owner by default")
	cmd.Flags().IntVar(&from, "from", 1, "start at this line of the file, as a failed restore says")
	return cmd
}

// restore sends batches into the memory of person, the owner when empty, and says how far it got.
func restore(cmd *cobra.Command, admin client.Admin, person string, batches []batch, total int, file string) error {
	out := cmd.OutOrStdout()
	if person == "" {
		ctx, cancel := withTimeout(cmd)
		owner, err := ownerName(ctx, admin)
		cancel()
		if err != nil {
			return adminError("find the owner of the server", err)
		}
		person = owner
	}
	done := 0
	for _, b := range batches {
		ctx, cancel := context.WithTimeout(cmd.Context(), restoreTimeout)
		_, err := admin.Restore(ctx, &rememberv1.RestoreRequest{Person: person, Records: b.records})
		cancel()
		if err != nil {
			return fmt.Errorf("%w; %d of %d are restored: go on with `remember restore %s --from %d`",
				adminError(fmt.Sprintf("restore the records from line %d", b.from), err), done, total, file, b.from)
		}
		done += len(b.records)
		_, _ = fmt.Fprintf(out, "Restored %d of %d records.\n", done, total)
	}
	_, _ = fmt.Fprintf(out, "The memory of %s holds the %d records of %s.\n", person, done, file)
	return nil
}

// ownerName returns the name of the owner of the server: the person of its own machine, the one
// without a key.
func ownerName(ctx context.Context, admin client.Admin) (string, error) {
	listed, err := admin.ListPeople(ctx, &rememberv1.ListPeopleRequest{})
	if err != nil {
		return "", err //nolint:wrapcheck // adminError says what failed
	}
	for _, p := range listed.GetPeople() {
		for _, m := range p.GetMachines() {
			if m.GetKeyId() == "" {
				return p.GetPerson().GetName(), nil
			}
		}
	}
	return "", fmt.Errorf("%w: the server lists no machine of its own", client.ErrUnexpectedAnswer)
}

// line is a record of the file, at its line, and its weight in a request.
type line struct {
	n      int
	record *rememberv1.RestoredRecord
	size   int
}

// batch is the records of one request of a restore, and the line of the file it starts at.
type batch struct {
	from    int
	records []*rememberv1.RestoredRecord
}

// readBatches reads the file at path and returns the batches of its records from the line from,
// and how many records they hold.
func readBatches(path string, from int) ([]batch, int, error) {
	f, err := os.Open(path) //nolint:gosec // the file the person named
	if err != nil {
		return nil, 0, fmt.Errorf("open the records: %w", err)
	}
	defer func() { _ = f.Close() }()
	lines, err := readLines(f)
	if err != nil {
		return nil, 0, err
	}
	return batchesOf(lines, from, records.RestoreLimit, restoreBytes)
}

// readLines reads a RestoredRecord in JSON from each line of r that is not blank.
func readLines(r io.Reader) ([]line, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64<<10), restoreBytes)
	encode := protojson.MarshalOptions{UseProtoNames: true}
	var lines []line
	n := 0
	for scanner.Scan() {
		n++
		text := bytes.TrimSpace(scanner.Bytes())
		if len(text) == 0 {
			continue
		}
		record := &rememberv1.RestoredRecord{}
		if err := protojson.Unmarshal(text, record); err != nil {
			return nil, fmt.Errorf("%w: line %d is no RestoredRecord: %w", ErrInvalidRestoreFile, n, err)
		}
		encoded, err := encode.Marshal(record)
		if err != nil {
			return nil, fmt.Errorf("encode the record of line %d: %w", n, err)
		}
		lines = append(lines, line{n: n, record: record, size: len(encoded) + 1})
	}
	if errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return nil, fmt.Errorf("%w: line %d is over %d bytes, more than a restore sends",
			ErrInvalidRestoreFile, n+1, restoreBytes)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read the records: %w", err)
	}
	return lines, nil
}

// batchesOf packs the records of lines into batches of limit records and maxBytes at most, in the
// order of the file, from the line from on. Records linked by their refs, a fact and the fact that
// replaced it, go in the same batch, which the server needs to link them; a group of them starts
// at its first line, and a restore from a line leaves out the groups that start before it, which a
// batch before wrote whole.
func batchesOf(lines []line, from, limit, maxBytes int) ([]batch, int, error) {
	groups, err := groupsOf(lines)
	if err != nil {
		return nil, 0, err
	}
	var (
		batches []batch
		current batch
		weight  int
		total   int
	)
	for _, g := range groups {
		if lines[g[0]].n < from {
			continue
		}
		size := 0
		for _, i := range g {
			size += lines[i].size
		}
		if len(g) > limit || size > maxBytes {
			return nil, 0, fmt.Errorf("%w: the %d records linked by their refs from line %d weigh more than a restore sends at once",
				ErrInvalidRestoreFile, len(g), lines[g[0]].n)
		}
		if len(current.records)+len(g) > limit || weight+size > maxBytes {
			batches = append(batches, current)
			current, weight = batch{}, 0
		}
		if len(current.records) == 0 {
			current.from = lines[g[0]].n
		}
		for _, i := range g {
			current.records = append(current.records, lines[i].record)
		}
		weight += size
		total += len(g)
	}
	if len(current.records) > 0 {
		batches = append(batches, current)
	}
	return batches, total, nil
}

// groupsOf returns the places in lines of the records linked by their refs, each group in the order
// of the file, and the groups in the order of their first line.
func groupsOf(lines []line) ([][]int, error) {
	refs := make(map[string]int, len(lines))
	for i, l := range lines {
		ref := l.record.GetRef()
		if ref == "" {
			continue
		}
		if j, twice := refs[ref]; twice {
			return nil, fmt.Errorf("%w: the ref of line %d is the ref of line %d already", ErrInvalidRestoreFile, l.n, lines[j].n)
		}
		refs[ref] = i
	}
	root := make([]int, len(lines))
	for i := range root {
		root[i] = i
	}
	find := func(i int) int {
		for root[i] != i {
			root[i] = root[root[i]]
			i = root[i]
		}
		return i
	}
	for i, l := range lines {
		ref := l.record.GetReplacedByRef()
		if ref == "" {
			continue
		}
		j, ok := refs[ref]
		if !ok {
			return nil, fmt.Errorf("%w: the replaced_by_ref of line %d names no ref of the file", ErrInvalidRestoreFile, l.n)
		}
		a, b := find(i), find(j)
		root[max(a, b)] = min(a, b)
	}
	byRoot := map[int][]int{}
	for i := range lines {
		r := find(i)
		byRoot[r] = append(byRoot[r], i)
	}
	groups := make([][]int, 0, len(byRoot))
	for _, g := range byRoot {
		groups = append(groups, g)
	}
	slices.SortFunc(groups, func(a, b []int) int { return cmp.Compare(a[0], b[0]) })
	return groups, nil
}
