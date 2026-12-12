package provider

import "fmt"

type Registry map[string]Provider

func NewRegistry() Registry { return make(Registry) }

func (r Registry) Register(p Provider) { r[p.Name()] = p }

func (r Registry) Get(name string) (Provider, error) {
	if p, ok := r[name]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("unsupported provider: %s", name)
}
