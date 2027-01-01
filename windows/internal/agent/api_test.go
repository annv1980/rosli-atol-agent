package agent

import "testing"

const expectedAPI = "https://app.example.invalid/api/v1/integrations/atol/"
const api = expectedAPI

func init() { SelectEnvironment("production") }

func TestEnvironmentBinding(t *testing.T) {
	for name, address := range map[string]string{
		"production": expectedAPI,
		"staging":    "https://stage.example.invalid/api/v1/integrations/atol/",
		"local":      "https://local.example.invalid/api/v1/integrations/atol/",
	} {
		var b binding
		if b.selectEnvironment("") || b.selectEnvironment(address) || endpoint(b.current()) != "" {
			t.Fatal("bound without a valid environment")
		}
		if !b.selectEnvironment(name) || !b.selectEnvironment(name) || endpoint(b.current()) != address {
			t.Fatal(name)
		}
		for _, other := range []string{"local", "production", "staging", "invalid"} {
			if b.selectEnvironment(other) != (other == name) || b.current() != name {
				t.Fatal("changed environment")
			}
		}
	}
}
