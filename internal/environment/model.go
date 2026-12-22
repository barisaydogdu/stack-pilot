// Package environment resolves layered configuration into one process
// environment. It never executes a shell and never changes os.Environ.
package environment

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Sources in ascending precedence.
const (
	System         = "system"
	Workspace      = "workspace"
	File           = "environment_file"
	Service        = "service"
	Profile        = "profile"
	ProfileService = "profile_service"
	Runtime        = "runtime"
)

const (
	Plain        = "plain"
	Interpolated = "interpolated"
	Secret       = "secret"
)

const (
	maxValue  = 64 << 10
	maxDepth  = 32
	maxExpand = 10000
	// MaxVariables bounds each configured scope and each environment file.
	MaxVariables = 1000
)

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ValidName(s string) bool { return len(s) <= 256 && name.MatchString(s) }

// Variable is a persisted definition. A nil value declares the key without
// defining it, which differs from an empty string.
type Variable struct {
	ID          string  `json:"id,omitempty"`
	Scope       string  `json:"scope,omitempty"`
	Service     string  `json:"service_id,omitempty"`
	Profile     string  `json:"profile_id,omitempty"`
	Key         string  `json:"key"`
	Type        string  `json:"type"`
	Value       *string `json:"value"`
	Secret      string  `json:"secret_id,omitempty"`
	Description string  `json:"description"`
	Required    bool    `json:"required"`
	Enabled     bool    `json:"enabled"`
	// Reviewed confirms that a value resembling a credential is not one.
	Reviewed bool   `json:"not_sensitive,omitempty"`
	Created  string `json:"created_at,omitempty"`
	Updated  string `json:"updated_at,omitempty"`
}

var (
	sensitiveName = regexp.MustCompile(`(?i)passw(or)?d|passphrase|token|secret|api[_-]?key|access[_-]?key|private[_-]?key|encryption[_-]?key|credential|cookie|session[_-]?id|(^|_)(auth|dsn|pwd)$`)
	harmless      = regexp.MustCompile(`(?i)^(true|false|yes|no|on|off|[0-9.]+(ms|s|m|h|d)?)?$`)
	credentialURL = regexp.MustCompile(`://[^/\s:@]*:[^/\s@]+@`)
	reference     = regexp.MustCompile(`\$\{[^{}]*\}`)
	knownToken    = regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+|-----BEGIN [A-Z ]*PRIVATE KEY|(?:gh[pousr]_|github_pat_|xox[baprs]-|AKIA)[A-Za-z0-9_-]{10,}`)
)

// LooksSensitive is a heuristic. It ignores references, whose sensitivity is
// tracked by the resolver.
func LooksSensitive(key, value string) bool {
	literal := reference.ReplaceAllString(value, "")
	if credentialURL.MatchString(literal) || knownToken.MatchString(literal) {
		return true
	}
	if u, err := url.Parse(literal); err == nil {
		for k, v := range u.Query() {
			if len(v) > 0 && !harmless.MatchString(v[0]) && sensitiveName.MatchString(k) {
				return true
			}
		}
	}
	return sensitiveName.MatchString(key) && !harmless.MatchString(literal)
}

// Frontend build tools copy variables with these prefixes into public code.
var clientPrefixes = []string{"VITE_", "VUE_APP_", "NEXT_PUBLIC_", "REACT_APP_", "NUXT_PUBLIC_"}

func ClientExposed(key string) bool {
	return slices.ContainsFunc(clientPrefixes, func(p string) bool { return strings.HasPrefix(key, p) })
}

// visible lists host variables that developers commonly need to inspect. All
// others can be inherited but are never named or shown by the API.
var visible = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`PATH HOME USER LOGNAME LANG LANGUAGE SHELL TERM COLORTERM TMPDIR TZ EDITOR HOSTNAME
 GOPATH GOROOT GOBIN GOCACHE GOMODCACHE GOTOOLCHAIN GOFLAGS GOPROXY GOPRIVATE GONOSUMDB GOSUMDB GOOS GOARCH CGO_ENABLED CC CXX
 JAVA_HOME MAVEN_HOME GRADLE_HOME GRADLE_USER_HOME SDKMAN_DIR NODE_ENV NODE_PATH NODE_OPTIONS NVM_DIR NVM_BIN FNM_DIR VOLTA_HOME PNPM_HOME BUN_INSTALL COREPACK_HOME
 PYENV_ROOT VIRTUAL_ENV PYTHONPATH CARGO_HOME RUSTUP_HOME DOTNET_ROOT RBENV_ROOT ASDF_DIR ASDF_DATA_DIR MISE_DATA_DIR
 DISPLAY WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS SSH_AUTH_SOCK HTTP_PROXY HTTPS_PROXY NO_PROXY ALL_PROXY http_proxy https_proxy no_proxy all_proxy SSL_CERT_FILE SSL_CERT_DIR`) {
		visible[k] = true
	}
}

func shown(key string) bool {
	return visible[key] || strings.HasPrefix(key, "LC_") || strings.HasPrefix(key, "XDG_")
}

// Inherit filters the host environment. StackPilot's own settings and probe
// credentials never reach managed processes.
func Inherit(environ []string, policy string) map[string]string {
	result := map[string]string{}
	for _, item := range environ {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" || key == "PWD" || strings.HasPrefix(key, "STACKPILOT_") || policy == "minimal" && !shown(key) {
			continue
		}
		result[key] = value
	}
	return result
}
