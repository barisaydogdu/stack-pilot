package server

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"stackpilot/internal/process"
	"stackpilot/internal/service"
	"stackpilot/internal/workspace"
)

func TestRuntimeAPI(t *testing.T) {
	dir := t.TempDir()
	h, done := testAPI(t, filepath.Join(dir, "test.db"))
	defer done()
	req := httptest.NewRequest("GET", "http://localhost:9473"+endpoint, nil)
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != 401 {
		t.Fatal(out.Code)
	}
	w := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"Test"}`, 201))
	base := endpoint + "/" + w.ID
	create := func(name, exe string) service.Service {
		body := fmt.Sprintf(`{"name":%q,"working_directory":%q,"executable":%q,"arguments":["60"]}`, name, dir, exe)
		return decode[service.Service](t, call(t, h, "POST", base+"/services", body, 201))
	}
	local := create("Local", "sleep")
	url := "/api/v1/services/" + local.ID
	trust := func(s service.Service, want int) {
		call(t, h, "POST", "/api/v1/services/"+s.ID+"/trust", fmt.Sprintf(`{"updated_at":%q}`, s.UpdatedAt.Format(time.RFC3339Nano)), want)
	}
	call(t, h, "POST", url+"/start", "", 409)
	trust(local, 204)
	copy := decode[service.Service](t, call(t, h, "POST", url+"/duplicate", "", 201))
	if copy.Trusted {
		t.Fatal("approval copied")
	}
	call(t, h, "DELETE", "/api/v1/services/"+copy.ID, "", 204)
	call(t, h, "POST", url+"/start", `{"executable":"other"}`, 400)
	ctx, cancel := context.WithCancel(t.Context())
	req = httptest.NewRequestWithContext(ctx, "POST", "http://localhost:9473"+url+"/start", nil)
	req.Header.Set("Authorization", "Bearer test")
	out = httptest.NewRecorder()
	h.ServeHTTP(out, req)
	cancel()
	original := decode[process.Status](t, out.Body.Bytes())
	if out.Code != 200 || original.PID == nil {
		t.Fatal(out.Body)
	}
	pid := *original.PID
	get := func() process.Status { return decode[process.Status](t, call(t, h, "GET", url+"/runtime", "", 200)) }
	if unix.Kill(pid, 0) != nil || *get().PID != pid {
		t.Fatal("lost process on cancellation")
	}
	for _, path := range []string{base, url} {
		call(t, h, "DELETE", path, "", 409)
	}
	call(t, h, "PATCH", url, `{"execution_mode":"external"}`, 409)
	changed := decode[service.Service](t, call(t, h, "PATCH", url, `{"arguments":["55"]}`, 200))
	if changed.Trusted || !get().RestartRequired {
		t.Fatal(changed)
	}
	trust(local, 409)
	call(t, h, "POST", url+"/restart", "", 409)
	if *get().PID != pid {
		t.Fatal("rejected restart stopped current process")
	}
	trust(changed, 204)
	restarted := decode[process.Status](t, call(t, h, "POST", url+"/restart", "", 200))
	if restarted.RestartRequired || *restarted.PID == pid || unix.Kill(pid, 0) != unix.ESRCH {
		t.Fatal(restarted)
	}
	call(t, h, "PATCH", url, `{"enabled":false}`, 200)
	call(t, h, "POST", base+"/stop", "", 200)
	if get().State != "stopped" {
		t.Fatal(get())
	}
	call(t, h, "POST", url+"/start", "", 409)
	external := decode[service.Service](t, call(t, h, "POST", base+"/services", `{"execution_mode":"external","name":"IDE"}`, 201))
	for _, op := range []string{"start", "stop", "restart"} {
		call(t, h, "POST", "/api/v1/services/"+external.ID+"/"+op, "", 409)
	}
	second := create("Worker", "sleep")
	trust(second, 204)
	invalid := create("Broken", "no-such-program-for-stackpilot")
	trust(invalid, 204)
	other := decode[workspace.Workspace](t, call(t, h, "POST", endpoint, `{"name":"Other"}`, 201))
	foreign := decode[service.Service](t, call(t, h, "POST", endpoint+"/"+other.ID+"/services", `{"execution_mode":"external","name":"Other"}`, 201))
	selected := base + "/services/actions"
	call(t, h, "POST", selected, fmt.Sprintf(`{"action":"start","service_ids":[%q,%q]}`, second.ID, foreign.ID), 422)
	call(t, h, "POST", selected, `{"action":"start","service_ids":[]}`, 422)
	for _, op := range []string{"start", "restart", "stop"} {
		want := map[string]string{"start": "started", "restart": "restarted", "stop": "stopped"}[op]
		body := fmt.Sprintf(`{"action":%q,"service_ids":[%q,%q]}`, op, second.ID, external.ID)
		result := string(call(t, h, "POST", selected, body, 200))
		if !strings.Contains(result, "skipped") || !strings.Contains(result, want) {
			t.Fatal(result)
		}
	}
	all := string(call(t, h, "POST", base+"/start", "", 200))
	if strings.Count(all, "skipped") != 2 || !strings.Contains(all, "failed") || !strings.Contains(all, "started") {
		t.Fatal(all)
	}
	if !strings.Contains(string(call(t, h, "POST", base+"/start", "", 200)), "already_running") {
		t.Fatal("duplicate launch")
	}
	states := decode[[]process.Status](t, call(t, h, "GET", base+"/runtime", "", 200))
	if len(states) != 4 {
		t.Fatal(states)
	}
	call(t, h, "POST", base+"/restart", "", 200)
	call(t, h, "POST", base+"/stop", "", 200)
	call(t, h, "DELETE", url, "", 204)
	call(t, h, "DELETE", base, "", 204)
}
