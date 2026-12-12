package tui

import (
	"errors"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/yourname/lazydb/internal/connection"
)

const (
	nameField = iota
	providerField
	hostField
	portField
	databaseField
	userField
	passwordField
	uriField
	fieldCount
)

var labels = [fieldCount]string{"Name", "Provider", "Host", "Port", "Database", "Username", "Password", "URI"}

type form struct {
	profile connection.Profile
	inputs  []textinput.Model
	field   int
	request *connectRequest
}

func newForm(p connection.Profile) *form {
	if p.ID == "" {
		p.Provider, p.Host = "postgres", "localhost"
	}
	f := &form{profile: p, inputs: make([]textinput.Model, fieldCount)}
	values := [fieldCount]string{p.Name, p.Provider, p.Host, "", p.Database, p.Username}
	if p.Port != 0 {
		values[portField] = strconv.Itoa(p.Port)
	}
	for i := range f.inputs {
		f.inputs[i] = textinput.New()
		f.inputs[i].SetValue(values[i])
	}
	f.inputs[providerField].Placeholder = "postgres or mongodb"
	f.inputs[portField].Placeholder = "default for provider"
	f.inputs[databaseField].Placeholder = "optional; choose in sidebar"
	f.inputs[passwordField].EchoMode = textinput.EchoPassword
	f.inputs[uriField].EchoMode = textinput.EchoPassword
	f.inputs[uriField].Placeholder = "optional; overrides fields except name"
	if p.Endpoint != "" {
		f.inputs[uriField].Placeholder = "blank keeps saved URI; Ctrl+U switches to fields"
	}
	return f
}

func (f *form) focus(index int) tea.Cmd {
	f.inputs[f.field].Blur()
	f.field = (index + len(f.inputs)) % len(f.inputs)
	return f.inputs[f.field].Focus()
}

func (f *form) read() (connection.Profile, *string, error) {
	p := f.profile
	p.Name = strings.TrimSpace(f.inputs[nameField].Value())
	if p.Name == "" {
		return p, nil, errors.New("enter a connection name")
	}
	if raw := strings.TrimSpace(f.inputs[uriField].Value()); raw != "" {
		secret, err := p.FromURI(raw)
		if secret == "" {
			return p, nil, err
		}
		return p, &secret, err
	}
	password := f.inputs[passwordField].Value()
	if p.Endpoint != "" {
		if password != "" && p.SecretKind == connection.URISecret {
			return p, nil, errors.New("replace the full URI to change its credentials")
		}
	} else {
		p.Provider = strings.ToLower(strings.TrimSpace(f.inputs[providerField].Value()))
		p.Host = strings.TrimSpace(f.inputs[hostField].Value())
		p.Database = strings.TrimSpace(f.inputs[databaseField].Value())
		p.Username = strings.TrimSpace(f.inputs[userField].Value())
		switch p.Provider {
		case "postgres":
			p.Port = 5432
		case "mongodb":
			p.Port = 27017
		default:
			return p, nil, errors.New("provider must be postgres or mongodb")
		}
		if value := strings.TrimSpace(f.inputs[portField].Value()); value != "" {
			port, err := strconv.Atoi(value)
			if err != nil || port < 1 || port > 65535 {
				return p, nil, errors.New("enter a port from 1 to 65535")
			}
			p.Port = port
		}
		if p.Provider != f.profile.Provider || p.Username != f.profile.Username || p.Host != f.profile.Host || p.Port != f.profile.Port {
			p.SecretRef, p.SecretKind = "", ""
		}
		if _, err := p.URI(""); err != nil {
			return p, nil, err
		}
	}
	if password != "" {
		if p.Username == "" {
			return p, nil, errors.New("enter a username for this password")
		}
		p.SecretKind = connection.PasswordSecret
		return p, &password, nil
	}
	return p, nil, nil
}
