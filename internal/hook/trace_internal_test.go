package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

func TestHardenCutsThePartThatWeighsMostFirst(t *testing.T) {
	t.Parallel()
	heavyFiles := &rememberv1.TurnTrace{Actions: []*rememberv1.Action{{Tool: "Bash"}}, FilesTouched: []string{strings.Repeat("f", 1000)}}
	l := limits{input: 1024, output: 2048, actions: 1, files: 8}

	require.True(t, l.harden(heavyFiles))

	assert.Equal(t, limits{input: 1024, output: 2048, actions: 1, files: 4}, l)
}

func TestHardenCutsTheActionsThenTheirCount(t *testing.T) {
	t.Parallel()
	trace := &rememberv1.TurnTrace{Actions: []*rememberv1.Action{{Tool: "Bash", Output: strings.Repeat("x", 1000)}}}
	l := limits{input: 256, output: 256, actions: 6}

	require.True(t, l.harden(trace))
	assert.Equal(t, limits{input: minAction, output: minAction, actions: 6}, l)
	require.True(t, l.harden(trace))
	assert.Equal(t, limits{input: minAction, output: minAction, actions: 3}, l)
}

func TestHardenStopsWhenNothingCanBeCutFurther(t *testing.T) {
	t.Parallel()
	l := limits{input: minAction, output: minAction}

	assert.False(t, l.harden(&rememberv1.TurnTrace{UserMessage: "hi", FilesTouched: []string{"a.go"}}))
}

func TestEndsKeepsTheFirstAndTheLast(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []int{1, 2, 5}, ends([]int{1, 2, 3, 4, 5}, 3))
	assert.Equal(t, []int{1, 2}, ends([]int{1, 2}, 3))
	assert.Empty(t, ends([]int{1, 2}, 0))
}

func TestRootIsTheTopOfTheCheckout(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	top := filepath.Join(home, "code", "go")
	require.NoError(t, os.MkdirAll(filepath.Join(top, "src", "cmd"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(top, ".git"), []byte("gitdir: elsewhere"), 0o600))

	assert.Equal(t, top, root(filepath.Join(top, "src", "cmd"), home), "a linked worktree has a .git file")
	assert.Equal(t, home, root(home, home))
	assert.Equal(t, filepath.Join(home, "notes"), root(filepath.Join(home, "notes"), home))
	assert.Equal(t, "/", root("/", ""))
}

func TestRelativeLeavesOutWhatIsNotUnderTheRoot(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"", "/elsewhere/main.go", "/code/go", "../outside.go"} {
		_, ok := relative("/code/go", "/code/go", file)
		assert.False(t, ok, file)
	}
	_, ok := relative("", "/code/go", "main.go")
	assert.False(t, ok, "no root")
	_, ok = relative("/missing/root", "/missing/root", "/elsewhere/main.go")
	assert.False(t, ok, "a root that does not exist")
	rel, ok := relative("/code/go", "/code/go/src", "main.go")
	assert.True(t, ok)
	assert.Equal(t, "src/main.go", rel)
}
