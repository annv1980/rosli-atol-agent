package agent

import "sync/atomic"

// A process can use exactly one of these destinations. Both the setup and
// the worker start unbound. Loading a different installation must fail closed.
func endpoint(environment string) string {
	switch environment {
	case "production":
		return "https://app.example.invalid/api/v1/integrations/atol/"
	case "staging":
		return "https://stage.example.invalid/api/v1/integrations/atol/"
	case "local":
		return "https://local.example.invalid/api/v1/integrations/atol/"
	}
	return ""
}

type binding struct{ name atomic.Pointer[string] }

func (b *binding) current() string {
	if name := b.name.Load(); name != nil {
		return *name
	}
	return ""
}

func (b *binding) selectEnvironment(name string) bool {
	return endpoint(name) != "" && (b.name.CompareAndSwap(nil, &name) || b.current() == name)
}

var server binding

func SelectEnvironment(name string) bool { return server.selectEnvironment(name) }
func Environment() string                { return server.current() }
