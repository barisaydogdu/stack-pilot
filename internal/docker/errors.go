package docker

import (
	"context"
	"errors"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// Error is safe to show. It never carries raw daemon output.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

var (
	ErrMissing    = &Error{409, "docker_container_missing", "The registered container no longer exists. Reconnect it to an existing container"}
	ErrInvalid    = &Error{422, "docker_invalid_container", "Select a container by its full 64-character ID"}
	ErrNotFound   = &Error{404, "docker_container_not_found", "Container not found on this Docker Engine"}
	ErrEngine     = &Error{409, "docker_engine_mismatch", "This container was registered on a different Docker Engine. Reconnect it first"}
	ErrMonitor    = &Error{403, "docker_monitor_only", "This container is Monitor Only. Allow StackPilot to manage it before using lifecycle actions"}
	ErrPaused     = &Error{409, "docker_container_paused", "The container is paused. Unpause it in Docker first"}
	ErrRestarting = &Error{409, "docker_container_restarting", "The container is restarting under its Docker restart policy. Inspect its logs"}
	ErrState      = &Error{409, "docker_state_conflict", "Docker cannot perform this action in the container's current state"}
	ErrPort       = &Error{409, "docker_port_conflict", "A published host port is already in use. Free the port and retry"}
	ErrTimeout    = &Error{504, "docker_timeout", "Docker did not finish in time. Refresh the container state before retrying"}
	ErrHealth     = &Error{422, "docker_health_not_configured", "This container has no Docker health check. Choose Container Running or an endpoint check"}
	ErrChanged    = &Error{409, "docker_ownership_changed", "The running instance changed. The container was preserved"}
	ErrBusy       = &Error{409, "docker_container_busy", "Wait for the active container operation to finish"}
)

func unavailable(a Availability) error {
	return &Error{503, "docker_" + a.State, a.Message}
}

// translate classifies daemon failures without exposing their details.
func translate(err error, action string) error {
	var known *Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &known):
		return err
	case errdefs.IsNotFound(err):
		return ErrMissing
	case errors.Is(err, context.DeadlineExceeded):
		return ErrTimeout
	case errors.Is(err, context.Canceled):
		return err
	case client.IsErrConnectionFailed(err):
		return unavailable(unreachable)
	}
	text := err.Error()
	if strings.Contains(text, "port is already allocated") || strings.Contains(text, "address already in use") {
		return ErrPort
	}
	if errdefs.IsConflict(err) {
		return ErrState
	}
	return &Error{422, "docker_" + action + "_failed", "Docker could not " + action + " the container. Check the container logs and Docker Engine"}
}
