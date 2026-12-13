package config

import (
	"errors"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type settings struct {
	Editor                 string `yaml:"editor"`
	PostgresLanguageServer bool   `yaml:"postgres_language_server"`
}

func (s Store) settings() (settings, error) {
	var cfg settings
	data, err := os.ReadFile(filepath.Join(filepath.Dir(string(s)), "config.yml"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cfg, err
	}
	if yaml.Unmarshal(data, &cfg) != nil {
		return cfg, errors.New("invalid config.yml")
	}
	return cfg, nil
}

func (s Store) PostgresLanguageServer() (bool, error) {
	cfg, err := s.settings()
	return cfg.PostgresLanguageServer, err
}

func (s Store) RecordEditor() (string, error) {
	cfg, err := s.settings()
	if err != nil {
		return "", err
	}
	switch cfg.Editor {
	case "":
		return "vim", nil
	case "vim", "nano":
		return cfg.Editor, nil
	default:
		return "", errors.New("config.yml: editor must be vim or nano")
	}
}
