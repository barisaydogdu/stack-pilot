package git

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"stackpilot/internal/environment"
)

var (
	secretSuffix = []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".kdbx", ".ppk", ".tfstate", ".tfvars", ".ovpn", ".gpg", ".asc"}
	secretName   = []string{".npmrc", ".pypirc", ".netrc", "_netrc", ".pgpass", ".git-credentials", ".htpasswd", ".dockercfg", "kubeconfig", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "api-token", "credentials"}
	secretPart   = regexp.MustCompile(`(?i)^(secrets?|credentials?|service[-_]?account.*)\.(ya?ml|json|toml|ini|properties|txt|env)$`)
	secretDir    = []string{".ssh", ".gnupg", ".aws", ".kube", ".docker", ".password-store"}
	example      = regexp.MustCompile(`(?i)\.(example|sample|template|dist)$`)
)

// secret names files whose content is never shown, whatever they contain.
func secret(name string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSuffix(name, "/")), "/")
	base := parts[len(parts)-1]
	if slices.ContainsFunc(parts[:len(parts)-1], func(p string) bool { return slices.Contains(secretDir, p) }) {
		return true
	}
	if example.MatchString(base) {
		return false // documented placeholders, still redacted line by line
	}
	return strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".env") || strings.HasPrefix(base, "env.") && path.Ext(base) != ".ts" && path.Ext(base) != ".js" && path.Ext(base) != ".go" ||
		slices.Contains(secretName, base) || slices.Contains(secretSuffix, path.Ext(base)) || secretPart.MatchString(base)
}

var (
	assignment = regexp.MustCompile(`([\w.-]+)(["']?\s*(?::=|=>|[:=])\s*)(["'\x60])([^"'\x60]{6,})(["'\x60])`)
	plain      = regexp.MustCompile(`^(\s*(?:export\s+|-\s+)?)([\w.-]+)(\s*[:=]\s*)(\S.*)$`)
	embedded   = regexp.MustCompile(`(://[^/\s:@]*:)[^/\s@]+@`)
	tokens     = regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+|(?:gh[pousr]_|github_pat_|glpat-|xox[baprs]-|AKIA|sk-)[A-Za-z0-9_-]{10,}`)
	bearer     = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:bearer|basic)\s+)[^\s"']+`)
	settingExt = []string{".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".properties", ".example", ".sample", ".template", ".dist"}
)

const hidden = "[redacted]"

// redactor hides likely credentials in displayed lines. It is best effort.
type redactor struct {
	settings bool // unquoted values are data in configuration files
	inKey    bool // inside a private key block
}

func newRedactor(name string) *redactor {
	return &redactor{settings: slices.Contains(settingExt, strings.ToLower(path.Ext(name)))}
}

func (r *redactor) line(text string) string {
	if strings.Contains(text, "-----BEGIN ") && strings.Contains(text, "PRIVATE KEY") {
		r.inKey = true
		return text
	}
	if strings.Contains(text, "-----END ") {
		r.inKey = false
		return text
	}
	if r.inKey {
		return hidden
	}
	text = tokens.ReplaceAllString(text, hidden)
	text = embedded.ReplaceAllString(text, "${1}"+hidden+"@")
	text = bearer.ReplaceAllString(text, "${1}"+hidden)
	text = assignment.ReplaceAllStringFunc(text, func(found string) string {
		m := assignment.FindStringSubmatch(found)
		if environment.LooksSensitive(m[1], m[4]) {
			return m[1] + m[2] + m[3] + hidden + m[5]
		}
		return found
	})
	if m := plain.FindStringSubmatch(text); r.settings && m != nil && !strings.Contains(m[4], hidden) && environment.LooksSensitive(m[2], m[4]) {
		return m[1] + m[2] + m[3] + hidden
	}
	return text
}
