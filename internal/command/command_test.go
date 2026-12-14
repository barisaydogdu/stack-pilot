package command

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	for text, want := range map[string][]string{
		"make run dev":             {"make", "run", "dev"},
		"make run-local":           {"make", "run-local"},
		"make run ENV=development": {"make", "run", "ENV=development"},
		"go run ./cmd/api":         {"go", "run", "./cmd/api"},
		"npm run dev":              {"npm", "run", "dev"},
		"pnpm dev":                 {"pnpm", "dev"},
		"go run ./cmd/api --config \"config/local settings.yaml\"": {"go", "run", "./cmd/api", "--config", "config/local settings.yaml"},
		"'./my tools/run' '' a\\ b 'a|b'":                          {"./my tools/run", "", "a b", "a|b"},
		"./start.sh":                                               {"./start.sh"},
	} {
		got, err := Parse(text)
		if err != nil || got.Executable != want[0] || !slices.Equal(got.Arguments, want[1:]) || got.Arguments == nil {
			t.Errorf("%s: %+v %v", text, got, err)
		}
	}
	for _, text := range []string{"", "''", "make \"run", "make 'run", "make \\", "cmd | sh", "a && b", "cmd >file", "cmd $(whoami)", "cmd `pwd`", "a;b", "a\nb", "cmd $PATH", "cmd *.sh"} {
		if _, err := Parse(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}
