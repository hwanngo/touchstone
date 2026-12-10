package secretpath_test

import (
	"testing"

	"github.com/hwanngo/touchstone/internal/secretpath"
)

func TestIsSecret(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{".env", true},
		{".ENV", true},
		{".env~", true},
		{"README.md~", false},
		{".env.example", false},
		{".env.example~", false},
		{".env.example.bak", false},
		{".example.env", false},
		{".env-example", false},
		{".env_sample", false},
		{"examples.env", true},
		{"prod-example.env", true},
		{"my-example.env", true},
		{".env.bak", true},
		{".envrc", true},
		{".flaskenv", true},
		{"env.prod", true},
		{"env.local", true},
		{"src/env.ts", false},
		{"env.d.ts", false},
		{"src/env.mjs", false},
		{"", false},
		{"~", false},
		{"tests/fixtures/.env", true},
	}
	for _, c := range cases {
		if got := secretpath.IsSecret(c.path); got != c.want {
			t.Errorf("IsSecret(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}
