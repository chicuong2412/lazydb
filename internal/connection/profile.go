package connection

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	PasswordSecret = "password"
	URISecret      = "uri"
)

type Profile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port,omitempty"`
	Database   string `json:"database,omitempty"`
	Username   string `json:"username,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	SecretKind string `json:"secret_kind,omitempty"`
	SecretRef  string `json:"secret_ref,omitempty"`
}

// FromURI separates public connection metadata from anything that can hold a secret.
func (p *Profile) FromURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || u.Fragment != "" {
		return "", errors.New("invalid connection URI")
	}
	switch u.Scheme {
	case "postgres", "postgresql":
		p.Provider = "postgres"
	case "mongodb", "mongodb+srv":
		p.Provider = "mongodb"
	default:
		return "", errors.New("use a PostgreSQL or MongoDB connection URI")
	}
	database := strings.TrimPrefix(u.Path, "/")
	if strings.Contains(database, "/") {
		return "", errors.New("URI must specify a single database")
	}
	p.Host, p.Port, p.Database = "", 0, database
	p.Username = u.User.Username()
	p.SecretRef, p.SecretKind = "", ""
	secret, hasPassword := u.User.Password()
	if u.RawQuery != "" {
		// Driver options such as sslpassword and authMechanismProperties may contain credentials.
		p.SecretKind, secret = URISecret, raw
	} else if hasPassword || p.Username != "" {
		p.SecretKind = PasswordSecret
	}
	if u.User != nil {
		u.User = url.User(p.Username)
	}
	u.RawQuery, u.ForceQuery = "", false
	p.Endpoint = u.String()
	return secret, nil
}

func (p Profile) URI(secret string) (string, error) {
	if p.SecretKind == URISecret {
		copy := p
		if _, err := copy.FromURI(secret); err != nil || copy.Endpoint != p.Endpoint {
			return "", errors.New("enter the full URI for this saved endpoint")
		}
		return secret, nil
	}
	var u *url.URL
	if p.Endpoint != "" {
		var err error
		u, err = url.Parse(p.Endpoint)
		if err != nil {
			return "", errors.New("invalid saved endpoint")
		}
	} else {
		host := strings.TrimPrefix(strings.TrimSuffix(p.Host, "]"), "[")
		if host == "" || strings.ContainsAny(host, "/?#@ \t\r\n") || p.Port < 1 || p.Port > 65535 {
			return "", errors.New("enter a valid host and port (1–65535)")
		}
		u = &url.URL{Scheme: p.Provider, Host: net.JoinHostPort(host, strconv.Itoa(p.Port)), Path: "/" + p.Database}
	}
	if p.SecretKind == PasswordSecret && (secret != "" || p.Username == "" && u.User != nil) {
		u.User = url.UserPassword(p.Username, secret)
	} else if p.Username != "" {
		u.User = url.User(p.Username)
	}
	return u.String(), nil
}
