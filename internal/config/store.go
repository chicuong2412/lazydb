package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/yourname/lazydb/internal/connection"
)

type Store string

func DefaultStore() (Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return Store(filepath.Join(dir, "lazydb", "connections.json")), nil
}

type file struct {
	Connections []connection.Profile `json:"connections"`
}

func (s Store) Load() ([]connection.Profile, error) {
	data, err := os.ReadFile(string(s))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var config file
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, errors.New("invalid connections.json")
	}
	return config.Connections, nil
}

func (s Store) Save(profiles []connection.Profile) error {
	if profiles == nil {
		profiles = []connection.Profile{}
	}
	data, err := json.MarshalIndent(file{profiles}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(string(s))
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".connections-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(data, '\n')); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), string(s))
}
