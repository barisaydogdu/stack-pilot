package dependency

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"stackpilot/internal/service"
)

func node(i int) service.Service {
	id := fmt.Sprint(i)
	return service.Service{ID: id, WorkspaceID: "w", Config: service.Config{Name: id, Mode: "local", Enabled: true}}
}

func link(i, j int) Edge {
	return Edge{Workspace: "w", Source: fmt.Sprint(i), Target: fmt.Sprint(j), Kind: "required", Enabled: true, Condition: "running", Timeout: 1000, Auto: true}
}

func TestOrders(t *testing.T) {
	for _, tc := range []struct {
		n     int
		edges []Edge
		want  []string
	}{
		{0, nil, nil}, {1, nil, []string{"0"}}, {3, []Edge{link(0, 1), link(1, 2)}, []string{"2", "1", "0"}},
		{5, []Edge{link(0, 1), link(0, 2), link(1, 3), link(2, 3)}, []string{"3", "1", "2", "0", "4"}},
	} {
		var nodes []service.Service
		for i := range tc.n {
			nodes = append(nodes, node(i))
		}
		g, err := New(nodes, tc.edges)
		if err != nil {
			t.Fatal(err)
		}
		for range 3 {
			order, err := g.Order(g.IDs)
			if err != nil || !slices.Equal(order, tc.want) {
				t.Fatal(order, err)
			}
		}
		if tc.n == 5 && (!g.Shared("3") || !g.Isolated("4") || len(g.Closure([]string{"3"}, true)) != 4 || len(g.Closure([]string{"1", "2"}, false)) != 3) {
			t.Fatal(g)
		}
	}
}

func TestCyclesAndValidation(t *testing.T) {
	nodes := []service.Service{node(0), node(1), node(2)}
	for _, end := range []int{1, 2} {
		edges := []Edge{link(0, 1)}
		if end == 2 {
			edges = append(edges, link(1, 2))
		}
		for _, k := range []string{"required", "optional", "informational", "disabled"} {
			back := link(end, 0)
			back.Auto = false
			if k == "disabled" {
				back.Enabled = false
			} else {
				back.Kind = k
			}
			g, err := New(nodes, append(edges, back))
			if err != nil {
				t.Fatal(err)
			}
			_, err = g.Order(g.IDs)
			var cycle *Cycle
			if k == "required" {
				if !errors.As(err, &cycle) || len(cycle.IDs) != end+2 || cycle.IDs[0] != cycle.IDs[end+1] {
					t.Fatal(err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	ep := link(0, 1)
	ep.Condition = "ready"
	ep.Endpoint = "other"
	for _, e := range [][]Edge{{link(0, 0)}, {link(0, 3)}, {ep}, {link(0, 1), link(0, 1)}} {
		if _, err := New(nodes, e); err == nil {
			t.Fatal(e)
		}
	}
	nodes[1].WorkspaceID = "x"
	if _, err := New(nodes, []Edge{link(0, 1)}); err == nil {
		t.Fatal("cross workspace")
	}
}

func large(n int, cycle bool) *Graph {
	var nodes []service.Service
	var edges []Edge
	for i := range n {
		nodes = append(nodes, node(i))
		if i+1 < n {
			edges = append(edges, link(i, i+1))
		}
		if i+2 < n {
			edges = append(edges, link(i, n-1))
		}
	}
	if cycle {
		edges = append(edges, link(n-1, 0))
	}
	g, err := New(nodes, edges)
	if err != nil {
		panic(err)
	}
	return g
}

func TestLarge(t *testing.T) {
	g := large(5000, false)
	if order, err := g.Order([]string{"0"}); err != nil || len(order) != 5000 {
		t.Fatal(err)
	}
}

func BenchmarkGraph(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		g := large(n, false)
		cycle := large(n, true)
		for k, fn := range map[string]func(){
			"Resolve":         func() { g.Closure(g.IDs[:1], false) },
			"Order":           func() { g.Order(g.IDs) },
			"Cycle":           func() { cycle.Order(cycle.IDs) },
			"MultiRootShared": func() { g.Closure(g.IDs[:n/2], false) },
		} {
			b.Run(fmt.Sprintf("%s/%d", k, n), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					fn()
				}
			})
		}
	}
}
