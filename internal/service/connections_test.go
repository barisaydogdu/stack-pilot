package service

import (
	"slices"
	"testing"
)

func TestAddresses(t *testing.T) {
	for text, want := range map[string][]string{
		"":                                       nil,
		"8080":                                   nil,
		"true":                                   nil,
		"a:b@c:d":                                nil,
		"localhost:5432":                         {"localhost:5432"},
		"[::1]:5432":                             {"localhost:5432"},
		"0.0.0.0:80":                             {"localhost:80"},
		"http://127.0.0.1:8080/v1?x=1":           {"localhost:8080"},
		"https://API.example.com/v1":             {"api.example.com:443"},
		"postgres://u:p@localhost/db":            {"localhost:5432"},
		"postgres://u:p%40@localhost:6000/db":    {"localhost:6000"},
		"jdbc:postgresql://db.test:5433/shop":    {"db.test:5433"},
		"user:pass@tcp(127.0.0.1:3306)/shop":     {"localhost:3306"},
		"broker:9092, localhost:9093":            {"broker:9092", "localhost:9093"},
		"mongodb://u:p@one:27017,two:27018/shop": {"one:27017", "two:27018"},
		"host=localhost port=5432 user=app":      {"localhost:5432"},
	} {
		if got := addresses(text); !slices.Equal(got, want) {
			t.Errorf("%q: got %q want %q", text, got, want)
		}
	}
}
