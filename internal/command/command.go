package command

import (
	"errors"
	"strings"
)

type Command struct {
	Executable string   `json:"executable"`
	Arguments  []string `json:"arguments"`
}

func ValidExecutable(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n|;&<>$`") && !strings.HasSuffix(s, "/") && s != "." && s != ".." && (!strings.Contains(s, "=") || strings.Contains(s, "/"))
}

// Parse accepts a single literal argv. It never expands a word or invokes a shell.
func Parse(line string) (Command, error) {
	var word strings.Builder
	words := []string{}
	started, escaped := false, false
	var quote rune
	flush := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range line {
		if r == 0 || r == '\r' || r == '\n' {
			return Command{}, errors.New("Enter a single command on one line")
		}
		if escaped {
			if quote == '"' && !strings.ContainsRune("\\\"$`", r) {
				word.WriteRune('\\')
			}
			word.WriteRune(r)
			escaped = false
			continue
		}
		if quote != 0 && r == quote {
			quote = 0
			continue
		}
		if quote != '\'' {
			if r == '\\' {
				started = true
				escaped = true
				continue
			}
			if r == '$' || r == '`' || (quote == 0 && (strings.ContainsRune("|&;<>()*?[]{}", r) || (!started && (r == '#' || r == '~')))) {
				return Command{}, errors.New("Shell operators and expansions are unsupported. Use an executable script or quote literal values.")
			}
		}
		if quote == 0 {
			if r == ' ' || r == '\t' {
				flush()
				continue
			}
			if r == '\'' || r == '"' {
				quote = r
				started = true
				continue
			}
		}
		started = true
		word.WriteRune(r)
	}
	if quote != 0 || escaped {
		return Command{}, errors.New("Close the quote or complete the escape sequence")
	}
	flush()
	if len(words) == 0 || !ValidExecutable(words[0]) {
		return Command{}, errors.New("Enter a valid executable")
	}
	return Command{words[0], words[1:]}, nil
}
