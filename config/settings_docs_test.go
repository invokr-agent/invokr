package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// Every setting is in a user document: the ones that matter in the manual, the
// rest in the advanced list, never in both.
func TestEverySettingIsDocumentedOnce(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile("../docs/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	manual, advanced := read("reference.md"), read("advanced-settings.md")
	skip := map[string]bool{"provider.router": true, "agent.reasoning_efforts": true} // written by commands, not by hand
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, prefix string) {
		for i := range typ.NumField() {
			field := typ.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			key := prefix + name
			switch {
			case name == "" || name == "-" || skip[key]:
			case field.Type.Kind() == reflect.Struct:
				walk(field.Type, key+".")
			default:
				row, env := "\n| `"+key+"` |", field.Tag.Get("env")
				if strings.Count(manual+advanced, row) != 1 || !strings.Contains(manual+advanced, env) {
					t.Errorf("%s (%s) must have one row in docs/reference.md or docs/advanced-settings.md", key, env)
				}
			}
		}
	}
	walk(reflect.TypeFor[AppConfig](), "")
}
