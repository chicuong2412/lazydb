package config

import (
	"errors"

	"github.com/zalando/go-keyring"
)

type Secrets struct{}

func (Secrets) Get(ref string) (string, error) { return keyring.Get("lazydb", ref) }
func (Secrets) Set(ref, value string) error    { return keyring.Set("lazydb", ref, value) }
func (Secrets) Delete(ref string) error {
	err := keyring.Delete("lazydb", ref)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}
