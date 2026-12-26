package process

// Port is one container port. HostPort is zero when it is only exposed.
type Port struct {
	Container string `json:"container_port"`
	Protocol  string `json:"protocol"`
	HostIP    string `json:"host_ip"`
	HostPort  int    `json:"host_port"`
	// Address is the host a local application should dial.
	Address string `json:"address"`
	// Dynamic marks a host port that Docker assigns at the next start.
	Dynamic bool `json:"dynamic,omitempty"`
}

// Container is the approved Docker metadata behind a service. The original
// Docker state stays separate from the mapped service state.
type Container struct {
	ID           string `json:"id"`
	Short        string `json:"short_id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	State        string `json:"state"`
	Health       string `json:"health"`
	RestartCount int    `json:"restart_count"`
	Ports        []Port `json:"ports"`
	LogError     string `json:"log_error,omitempty"`
}

// Active reports a live native process group or a container that holds resources.
func (s Status) Active() bool {
	if s.Container != nil {
		switch s.Container.State {
		case "running", "paused", "restarting":
			return true
		}
	}
	return s.PID != nil
}
