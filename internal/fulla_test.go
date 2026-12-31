package fulla

import (
	"os"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	example, err := os.ReadFile("../fulla.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("FULLA_CONFIG_FILE", "")
	t.Setenv("FULLA_DATABASE_URL", "postgres://db.example.org/fulla")
	t.Setenv("FULLA_PRIVATE_KEY", "{}")
	for input, want := range map[string]string{
		string(example): "",
		"version: 1\nurl: https://fulla.example.org": "",
		"newer: x":                    "fulla.yaml: unsupported config version (none); expected 1",
		"version: 2\nnewer: x":        "fulla.yaml: unsupported config version 2; expected 1",
		"version: 1\ntypo: x":         "field typo not found",
		"version: 1\nurl: [":          "fulla.yaml: yaml:",
		"version: 1\n---\nversion: 1": "fulla.yaml: expected one YAML document",
	} {
		if err := os.WriteFile("fulla.yaml", []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := load(true)
		if (err == nil) != (want == "") || err != nil && (!strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "fulla.yaml: ")) {
			t.Errorf("%q: %v", input, err)
		}
	}
	for _, name := range []string{"FULLA_DATABASE_URL", "FULLA_PRIVATE_KEY"} {
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile("fulla.yaml", example, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(false); err != nil {
		t.Fatal(err)
	}
	if _, err := load(true); err == nil {
		t.Fatal("accepted missing server variables")
	}
}
