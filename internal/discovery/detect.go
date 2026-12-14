package discovery

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"stackpilot/internal/filesystem"
)

type Result struct {
	Name        string   `json:"name"`
	Directory   string   `json:"working_directory"`
	ProjectType string   `json:"project_type"`
	Types       []string `json:"project_types"`
	Category    string   `json:"category"`
	Manager     string   `json:"package_manager"`
	Module      string   `json:"module"`
	Files       []string `json:"files"`
	Commands    []string `json:"commands"`
	Targets     []string `json:"make_targets"`
	Scripts     []string `json:"scripts"`
	Environment []string `json:"environment_files"`
	Ports       []int    `json:"ports"`
	Warnings    []string `json:"warnings"`
}

type scan struct {
	*Result
	ctx       context.Context
	root      *os.Root
	remaining int
}

func (s *scan) warn(message string) {
	if !slices.Contains(s.Warnings, message) {
		s.Warnings = append(s.Warnings, message)
	}
}
func (s *scan) kind(name string) {
	if !slices.Contains(s.Types, name) {
		s.Types = append(s.Types, name)
	}
}
func (s *scan) suggest(value string) {
	if !slices.Contains(s.Commands, value) {
		s.Commands = append(s.Commands, value)
	}
}

func (s *scan) names(dir string, limit int) []string {
	f, err := s.root.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, err := f.ReadDir(limit + 1)
	if err != nil && err != io.EOF {
		s.warn("Some project entries could not be inspected.")
	}
	if len(entries) > limit {
		s.warn("Directory scan limit reached. Some entries were skipped.")
		entries = entries[:limit]
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && !e.Type().IsRegular() {
			continue
		}
		if e.IsDir() && dir != "cmd" {
			continue
		}
		if dir == "cmd" && (!e.IsDir() || strings.HasPrefix(e.Name(), ".") || slices.Contains([]string{"node_modules", "vendor", "dist", "build", "target"}, e.Name())) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// Read only known regular metadata files. Environment files never reach this path.
func (s *scan) read(path string) []byte {
	const limit = 256 << 10
	if s.ctx.Err() != nil {
		return nil
	}
	f, err := s.root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		s.warn("Cannot open project metadata.")
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > limit || info.Size() > int64(s.remaining) {
		s.warn("Skipped unsafe or oversized project metadata.")
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	s.remaining -= len(data)
	if err != nil || len(data) > limit || s.remaining < 0 {
		s.warn("Project metadata read limit reached.")
		return nil
	}
	return data
}

func (s *scan) mainPackage(dir string, names []string) bool {
	for _, name := range names {
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source := s.read(filepath.Join(dir, name))
		if len(source) == 0 {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.PackageClauseOnly)
		if err == nil && file.Name.Name == "main" {
			return true
		}
	}
	return false
}

var simple = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.:-]*$`)
var portPattern = regexp.MustCompile(`(?:^|\s)(?:--port[= ]+|-p +|PORT=|EXPOSE +)([0-9]{1,5})(?:\s|/tcp|/udp|$)`)
var modulePattern = regexp.MustCompile(`(?m)^\s*module\s+"?([^\s"]+)`)

func (s *scan) ports(line string) {
	for _, match := range portPattern.FindAllStringSubmatch(line, 16) {
		p, _ := strconv.Atoi(match[1])
		if p > 0 && p <= 65535 && !slices.Contains(s.Ports, p) {
			s.Ports = append(s.Ports, p)
		}
	}
}

func devRank(target string) int {
	switch target {
	case "dev", "run", "run-dev", "run-local", "start", "development", "serve", "api", "worker":
		return 0
	default:
		return 1
	}
}
func (s *scan) makefile(name string) {
	for line := range strings.SplitSeq(string(s.read(name)), "\n") {
		if strings.HasPrefix(line, "\t") {
			continue
		}
		lhs, rhs, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(rhs, "=") || strings.ContainsAny(lhs, "#$=%") {
			continue
		}
		for _, target := range strings.Fields(lhs) {
			if simple.MatchString(target) && !slices.Contains(s.Targets, target) {
				s.Targets = append(s.Targets, target)
			}
			if len(s.Targets) >= 128 {
				s.warn("Make target limit reached.")
				break
			}
		}
		if len(s.Targets) >= 128 {
			break
		}
	}
	if len(s.Targets) == 0 {
		s.warn("No simple Make targets found. Enter a command manually.")
	}
	slices.SortStableFunc(s.Targets, func(a, b string) int { return devRank(a) - devRank(b) })
	for _, target := range s.Targets {
		if devRank(target) == 0 {
			s.suggest("make " + target)
		}
	}
}

func (s *scan) node() {
	var meta struct {
		Name                          string
		PackageManager                string
		Dependencies, DevDependencies map[string]json.RawMessage
		Scripts                       map[string]string
	}
	if err := json.Unmarshal(s.read("package.json"), &meta); err != nil {
		s.warn("Invalid package.json. Enter settings manually.")
	}
	if meta.Name != "" {
		s.Name = meta.Name
	}
	pm, _, _ := strings.Cut(meta.PackageManager, "@")
	if slices.Contains([]string{"npm", "pnpm", "yarn", "bun"}, pm) {
		s.Manager = pm
	}
	if s.Manager == "" {
		s.Manager = "npm"
	}
	for _, framework := range []string{"next", "nuxt", "react", "vue"} {
		if meta.Dependencies[framework] != nil || meta.DevDependencies[framework] != nil {
			s.kind(framework)
		}
	}
	if len(s.Types) == 0 || !slices.Contains([]string{"next", "nuxt", "react", "vue"}, s.Types[len(s.Types)-1]) {
		s.kind("node")
	}
	for name := range meta.Scripts {
		if simple.MatchString(name) {
			s.Scripts = append(s.Scripts, name)
		}
	}
	sort.Strings(s.Scripts)
	slices.SortStableFunc(s.Scripts, func(a, b string) int { return devRank(a) - devRank(b) })
	if len(s.Scripts) > 128 {
		s.Scripts = s.Scripts[:128]
		s.warn("Package script limit reached.")
	}
	for _, name := range s.Scripts {
		if devRank(name) != 0 {
			continue
		}
		prefix := s.Manager + " "
		if s.Manager == "npm" && name != "start" || s.Manager == "bun" {
			prefix += "run "
		}
		s.suggest(prefix + name)
		s.ports(meta.Scripts[name])
	}
}

func Detect(ctx context.Context, roots filesystem.Roots, path string) (Result, error) {
	root, dir, err := roots.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer root.Close()
	result := Result{Name: filepath.Base(dir), Directory: dir, Category: "custom", Types: []string{}, Files: []string{}, Commands: []string{}, Targets: []string{}, Scripts: []string{}, Environment: []string{}, Ports: []int{}, Warnings: []string{}}
	s := scan{&result, ctx, root, 4 << 20}
	files := s.names(".", 2048)
	has := func(name string) bool { return slices.Contains(files, name) }
	for _, name := range files {
		switch name {
		case "pnpm-lock.yaml":
			s.Manager = "pnpm"
		case "yarn.lock":
			s.Manager = "yarn"
		case "package-lock.json":
			s.Manager = "npm"
		case "bun.lockb", "bun.lock":
			s.Manager = "bun"
		case ".env", ".env.example", ".env.dev", ".env.development", ".env.local", ".env.test":
			if filesystem.Exists(root, name) {
				s.Environment = append(s.Environment, name)
			}
		case "go.mod", "go.work", "main.go", "Makefile", "GNUmakefile", "package.json", "Dockerfile", "compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml", "requirements.txt", "pyproject.toml", "pom.xml", "build.gradle", "build.gradle.kts", "Cargo.toml":
		default:
			if !slices.Contains([]string{".csproj", ".sln", ".sh"}, filepath.Ext(name)) {
				continue
			}
		}
		s.Files = append(s.Files, name)
	}
	if has("GNUmakefile") {
		s.makefile("GNUmakefile")
	} else if has("Makefile") {
		s.makefile("Makefile")
	}
	if has("go.mod") {
		match := modulePattern.FindSubmatch(s.read("go.mod"))
		if len(match) > 1 {
			s.Module = string(match[1])
		} else {
			s.warn("Unable to read the Go module name.")
		}
	}
	if has("go.mod") || has("go.work") || has("main.go") {
		s.kind("go")
		if s.mainPackage(".", files) {
			s.suggest("go run .")
		}
		for _, name := range s.names("cmd", 48) {
			if !simple.MatchString(name) || strings.Contains(strings.ToLower(name), "migrat") {
				continue
			}
			dir := "cmd/" + name
			if s.mainPackage(dir, s.names(dir, 64)) {
				s.suggest("go run ./" + dir)
			}
		}
	}
	if has("package.json") {
		s.node()
	}
	if has("pyproject.toml") || has("requirements.txt") {
		s.kind("python")
		if has("main.py") {
			s.suggest("python main.py")
		}
	}
	if has("pom.xml") || has("build.gradle") || has("build.gradle.kts") {
		s.kind("java")
	}
	if has("Cargo.toml") {
		s.kind("rust")
		s.suggest("cargo run")
	}
	for _, name := range files {
		if ext := filepath.Ext(name); ext == ".csproj" || ext == ".sln" {
			s.kind("dotnet")
			s.suggest("dotnet run")
		}
	}
	if has("docker-compose.yml") || has("docker-compose.yaml") || has("compose.yaml") || has("compose.yml") {
		s.kind("compose")
	}
	if has("Dockerfile") {
		s.kind("docker")
		for line := range strings.SplitSeq(string(s.read("Dockerfile")), "\n") {
			if strings.HasPrefix(line, "EXPOSE ") {
				s.ports(line)
			}
		}
	}
	for _, name := range files {
		if strings.HasSuffix(name, ".sh") {
			s.kind("shell")
			if name == "start.sh" {
				s.suggest("./start.sh")
			}
		}
	}
	if len(s.Types) == 0 {
		s.kind("custom")
		s.warn("Project type unknown. Choose a type or use Custom.")
	}
	s.ProjectType = s.Types[0]
	switch s.ProjectType {
	case "next", "nuxt", "vue", "react":
		s.Category = "frontend"
	case "go", "node", "java", "python", "dotnet", "rust":
		s.Category = "backend"
	case "docker", "compose":
		s.Category = "infrastructure"
	}
	if len(s.Types) > 1 {
		s.warn("Multiple project types found. Check the selected type.")
	}
	return result, ctx.Err()
}
