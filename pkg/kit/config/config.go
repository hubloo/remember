// Package config loads configuration structs from the environment and from a YAML file. It is the
// one package allowed to read the environment and the one that reads a configuration file: every
// other package receives its configuration through a struct, or the whole environment through
// Environ.
package config

import (
	"fmt"
	"os"

	"github.com/caarlos0/env/v11"
)

// Load fills a new T from the environment, through the env and envDefault tags of its fields.
func Load[T any]() (T, error) {
	var cfg T
	if err := env.Parse(&cfg); err != nil {
		return cfg, fmt.Errorf("load the configuration: %w", err)
	}
	return cfg, nil
}

// Environ returns the whole environment of the process as KEY=value entries, for the processes it
// starts to build theirs from.
func Environ() []string {
	return os.Environ()
}

// Home returns the home folder of the user, which the data folder of remember and the settings of the
// agents default to.
func Home() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder: %w", err)
	}
	return home, nil
}

// TempDir returns the folder of the temporary files of the user, where `go run` builds the program
// it runs.
func TempDir() string {
	return os.TempDir()
}
