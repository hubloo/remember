package project_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/project"
)

func TestIsZero(t *testing.T) {
	t.Parallel()
	assert.True(t, project.Project{}.IsZero())
	assert.False(t, project.Project{Key: "folder:notes", Name: "notes"}.IsZero())
	assert.False(t, project.Project{
		Key:          "github.com/golang/go",
		Organization: "github.com/golang",
		Name:         "go",
	}.IsZero())
}

func TestNameOf(t *testing.T) {
	t.Parallel()
	for key, name := range map[string]string{
		"folder:notes":                  "notes",
		"folder:":                       "",
		"github.com/golang/go":          "go",
		"gitlab.com/group/sub/repo":     "repo",
		"example.com/repo":              "repo",
		"folder:with/a/slash/elsewhere": "with/a/slash/elsewhere",
	} {
		assert.Equal(t, name, project.NameOf(key), key)
	}
}
