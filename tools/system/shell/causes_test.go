package shell

import (
	"slices"
	"testing"
)

func TestPolicyNamesThePartsItAsksAbout(t *testing.T) {
	for line, want := range map[string][]string{
		"ls; echo a; chmod +x b | head":    {"chmod +x b"},
		"ls > out.txt; go build ./...":     {"> out.txt", "go build ./..."},
		"chmod +x a; ls; git fetch; ls":    {"git fetch", "chmod +x a"},
		"chmod +x a; ls; chmod +x b":       {"chmod +x a", "chmod +x b"},
		"chmod +x $(cat list)":             {"chmod +x $(cat list)"},
		"cd app && GOFLAGS=-exec=x go vet": {"GOFLAGS=-exec=x go vet"},
		"ls {a,b}":                         {"{a,b}"},
		"ls | head":                        nil,
	} {
		pol, err := classify(t, line)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if !slices.Equal(pol.causes, want) {
			t.Errorf("%q: causes = %q, want %q", line, pol.causes, want)
		}
	}
}
