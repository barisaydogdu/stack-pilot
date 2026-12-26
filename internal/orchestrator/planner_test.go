package orchestrator

import (
	"fmt"
	"testing"

	"stackpilot/internal/dependency"
	"stackpilot/internal/service"
)

func BenchmarkPlan(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		var nodes []service.Service
		var edges []dependency.Edge
		for i := range n {
			id := fmt.Sprint(i)
			nodes = append(nodes, service.Service{ID: id, WorkspaceID: "w", Trusted: true, Config: service.Config{Mode: "local", Enabled: true, Executable: "worker", Directory: "/tmp"}})
			if i > 0 {
				edges = append(edges, dependency.Edge{Workspace: "w", Source: id, Target: "0", Enabled: true, Kind: "required", Condition: "running", Timeout: 30000, Auto: true})
			}
		}
		g, err := dependency.New(nodes, edges)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if p, err := plan(Snapshot{Graph: g}, Request{Action: "start", IDs: g.IDs[1:]}, view{}); err != nil || len(p.Steps) != n {
					b.Fatal(err)
				}
			}
		})
	}
}
