package connection

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"github.com/yourname/lazydb/internal/provider"
)

const ConnectTimeout = 5 * time.Second

var ErrNeedSecret = errors.New("credential required")

type Manager struct {
	Providers provider.Registry
	Store     interface{ Save([]Profile) error }
	Secrets   interface {
		Get(string) (string, error)
		Set(string, string) error
		Delete(string) error
	}
}

func (m Manager) Connect(ctx context.Context, p Profile, secret *string) (provider.Session, error) {
	driver, err := m.Providers.Get(p.Provider)
	if err != nil {
		return nil, err
	}
	if secret == nil && p.SecretKind != "" {
		if p.SecretRef == "" {
			return nil, ErrNeedSecret
		}
		value, err := m.Secrets.Get(p.SecretRef)
		if err != nil {
			return nil, ErrNeedSecret
		}
		secret = &value
	}
	var value string
	if secret != nil {
		value = *secret
	}
	uri, err := p.URI(value)
	if err != nil {
		return nil, err
	}
	s, err := driver.Connect(ctx, uri)
	if err == nil {
		err = s.Ping(ctx)
		if err == nil {
			return s, nil
		}
		Close(s)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Driver connection errors can embed the URI or authentication options.
	return nil, errors.New("connection failed; check endpoint, credentials, and TLS settings")
}

func Close(s provider.Session) {
	if s != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	}
}

func (m Manager) Save(profiles []Profile, p Profile, secret *string) ([]Profile, string, error) {
	next := slices.Clone(profiles)
	index := slices.IndexFunc(next, func(existing Profile) bool { return existing.ID == p.ID })
	oldRef := ""
	if index >= 0 {
		oldRef = next[index].SecretRef
	} else {
		p.ID = rand.Text()
	}
	warning := ""
	if secret != nil && p.SecretKind != "" {
		p.SecretRef = rand.Text()
		if err := m.Secrets.Set(p.SecretRef, *secret); err != nil {
			p.SecretRef = ""
			warning = "Secure storage unavailable; credential will be requested on connect"
		}
	}
	if index < 0 {
		next = append(next, p)
	} else {
		next[index] = p
	}
	if err := m.Store.Save(next); err != nil {
		if p.SecretRef != "" && p.SecretRef != oldRef {
			_ = m.Secrets.Delete(p.SecretRef)
		}
		return nil, "", err
	}
	if oldRef != "" && oldRef != p.SecretRef && m.Secrets.Delete(oldRef) != nil {
		warning = "Saved profile; could not clear previous credential from keyring"
	}
	return next, warning, nil
}

func (m Manager) Remove(profiles []Profile, index int) ([]Profile, error) {
	ref := profiles[index].SecretRef
	if ref != "" {
		if err := m.Secrets.Delete(ref); err != nil {
			return nil, errors.New("could not remove credential; unlock keyring and retry")
		}
	}
	next := slices.Delete(slices.Clone(profiles), index, index+1)
	if err := m.Store.Save(next); err != nil {
		return nil, err
	}
	return next, nil
}
